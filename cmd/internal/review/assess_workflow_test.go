// SPDX-License-Identifier: Apache-2.0

package review

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

type step struct{ name, uses, condition, script string }

// workflows reads the fixed layout of the examples in docs/assurance.md. It
// returns the steps of the first job and the text of each workflow, by name.
func workflows(t *testing.T) (map[string][]step, map[string]string) {
	t.Helper()
	steps, texts := map[string][]step{}, map[string]string{}
	for _, block := range regexp.MustCompile("(?ms)^```yaml\n(.*?)^```$").FindAllStringSubmatch(readDoc(t, "assurance.md"), -1) {
		text := block[1]
		name, _, _ := strings.Cut(strings.TrimPrefix(text, "name: "), "\n")
		texts[name] = text
		_, list, _ := strings.Cut(text, "\n    steps:\n")
		var s *step
		script := false
		for line := range strings.Lines(list) {
			if strings.TrimSpace(line) != "" && !strings.HasPrefix(line, "      ") {
				break // the next job
			}
			if script && strings.HasPrefix(line, "          ") {
				s.script += line[10:]
				continue
			}
			script = false
			if item, ok := strings.CutPrefix(line, "      - "); ok {
				steps[name] = append(steps[name], step{})
				s = &steps[name][len(steps[name])-1]
				line = "        " + item
			}
			key, value, _ := strings.Cut(strings.TrimSpace(line), ": ")
			if !strings.HasPrefix(line, "        ") || strings.HasPrefix(line, "         ") {
				continue // below a key of the step
			}
			switch key {
			case "name":
				s.name = value
			case "uses":
				s.uses = value
			case "if":
				s.condition = value
			case "run":
				if script = value == "|"; !script {
					s.script = value
				}
			case "id", "with:", "env:":
			default:
				t.Fatalf("%s: step key %q is not modelled by this test", name, key)
			}
		}
	}
	return steps, texts
}

var documented = []string{"Migration assessment", "Migration baseline", "Migration cutover", "Migration pull request", "Scheduled migration assessment"}

func TestDocumentedWorkflowsLimitTrust(t *testing.T) {
	steps, texts := workflows(t)
	files, err := filepath.Glob(filepath.Join(repository, ".github", "workflows", "*"))
	if err != nil {
		t.Fatal(err)
	}
	var used strings.Builder
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		used.Write(data)
	}
	if len(texts) != len(documented) {
		t.Fatalf("%d workflows, want %d", len(texts), len(documented))
	}
	for _, name := range documented {
		text := texts[name]
		if !strings.Contains(text, "\npermissions:\n  contents: read\n") || strings.Count(text, "permissions:") != 1 {
			t.Errorf("%s: needs only read access", name)
		}
		if strings.Count(text, "actions/checkout@") != strings.Count(text, "persist-credentials: false") {
			t.Errorf("%s: a checkout keeps its token", name)
		}
		for _, forbidden := range []string{"artifact", "actions/cache", "github-script", "GITHUB_TOKEN", "github.token", "set -x", "allow-unsafe-pr-checkout", "\n  pull_request:"} {
			if strings.Contains(text, forbidden) {
				t.Errorf("%s: contains %s", name, forbidden)
			}
		}
		for i, s := range steps[name] {
			// An action that the repository itself pins gets the same updates.
			if s.uses != "" && (!regexp.MustCompile(`^[\w/-]+@[0-9a-f]{40} # v\S+$`).MatchString(s.uses) || !strings.Contains(used.String(), s.uses)) {
				t.Errorf("%s: %s is not pinned like the repository's own workflows", name, s.uses)
			}
			// An expression would paste untrusted text into the shell.
			if strings.Contains(s.script, "${{") {
				t.Errorf("%s: step %q expands an expression in its script", name, s.name)
			}
			if last := i == len(steps[name])-1; last && (s.condition != "always()" || s.script != `rm -rf "$EVIDENCE"`) {
				t.Errorf("%s: does not end by removing the evidence", name)
			}
		}
	}
	if !strings.Contains(texts["Migration pull request"], "if: github.event.pull_request.head.repo.full_name == github.repository\n") {
		t.Error("a fork can reach the evidence")
	}
}

// job runs every script of an example with stubs for Go and private storage.
type job struct {
	t               *testing.T
	dir, storage    string
	evidence, tools string
	tool            string // replaces the compiled review tool
	secrets         []string
}

func newJob(t *testing.T) *job {
	if runtime.GOOS == "windows" {
		t.Skip("needs a Unix shell")
	}
	for _, name := range []string{"bash", "jq", "sha256sum"} {
		if _, err := exec.LookPath(name); err != nil {
			if os.Getenv("CI") != "" {
				t.Fatal(err)
			}
			t.Skip("needs " + name)
		}
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	j := &job{t: t, dir: t.TempDir(), storage: t.TempDir(), tools: t.TempDir()}
	j.evidence = filepath.Join(t.TempDir(), "evidence")
	// The real command, in the process that TestAssessChild starts.
	j.tool = "#!/usr/bin/env bash\nASSESS_CHILD=$(printf '%s\\n' \"$@\") exec '" + self + "' -test.run='^TestAssessChild$'\n"
	return j
}

func (j *job) script(dir, name, content string) {
	evidence{j.t, dir}.write(name, content)
	if err := os.Chmod(filepath.Join(dir, name), 0o700); err != nil {
		j.t.Fatal(err)
	}
}

// run returns the step that failed, or "", with the log and the job summary.
func (j *job) run(name string) (failed, log, summary string) {
	t := j.t
	t.Helper()
	steps, _ := workflows(t)
	if len(steps[name]) == 0 {
		t.Fatalf("no workflow %q", name)
	}
	temp := t.TempDir()
	j.script(j.tools, "tool", j.tool)
	j.script(j.tools, "go", "#!/usr/bin/env bash\n[[ \"$1 $2 $4\" == 'build -o ./cmd/review' ]] && cp '"+j.tools+"/tool' \"$3\"\n")
	// Real storage commands print paths and identities.
	const noise = "echo canary-storage; echo canary-storage >&2\n"
	j.script(j.dir, "your-private-download", "#!/usr/bin/env bash\n"+noise+"cp '"+j.storage+"'/* \"$1\"\n")
	j.script(j.dir, "your-private-upload", "#!/usr/bin/env bash\n"+noise+"cp \"$1\" '"+j.storage+"/stored.json'\n")
	complete := false
	for _, s := range steps[name] {
		if s.script == "" {
			continue
		}
		switch s.condition {
		case "":
			if failed != "" {
				continue
			}
		case "always()":
		case "${{ !cancelled() && steps.assess.outputs.complete == 'true' }}":
			if !complete {
				continue
			}
		default:
			t.Fatalf("condition not modelled by this test: %s", s.condition)
		}
		// The runner's default shell.
		cmd := exec.Command("bash", "-e", "-c", s.script)
		cmd.Dir = j.dir
		cmd.Env = append([]string{"PATH=" + j.tools + ":" + os.Getenv("PATH"), "RUNNER_TEMP=" + temp, "EVIDENCE=" + j.evidence,
			"GITHUB_STEP_SUMMARY=" + filepath.Join(temp, "summary"), "GITHUB_OUTPUT=" + filepath.Join(temp, "output")}, j.secrets...)
		out, err := cmd.CombinedOutput()
		log += string(out)
		if err != nil && failed == "" {
			failed = s.name
		}
		output, _ := os.ReadFile(filepath.Join(temp, "output"))
		complete = string(output) == "complete=true\n"
	}
	data, _ := os.ReadFile(filepath.Join(temp, "summary"))
	summary = string(data)
	for _, private := range append(slices.Clone(canaries), j.evidence, j.storage, j.dir) {
		if strings.Contains(log+summary, private) {
			t.Errorf("%s disclosed %q:\n%s\n%s", name, private, log, summary)
		}
	}
	if _, err := os.Lstat(j.evidence); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("%s left the evidence behind", name)
	}
	return failed, log, summary
}

// store fills the private storage with evidence of the given age.
func (j *job) store(age time.Duration, edit func(*world), more func(object)) {
	j.t.Helper()
	w := newWorld(j.t, "2027-03-10")
	for _, s := range []object{w.left, w.right} {
		completed := time.Now().Add(-age).UTC()
		s["provenance"].(object)["started_at"] = completed.Add(-time.Minute).Format(time.RFC3339)
		s["provenance"].(object)["completed_at"] = completed.Format(time.RFC3339)
	}
	if edit != nil {
		edit(w)
	}
	path := w.manifest("")
	if err := os.CopyFS(j.storage, os.DirFS(filepath.Dir(path))); err != nil {
		j.t.Fatal(err)
	}
	manifest := rewrite(j.t, path, func(m object) {
		if more != nil {
			more(m)
		}
	})
	if err := os.Rename(manifest, filepath.Join(j.storage, "review.json")); err != nil {
		j.t.Fatal(err)
	}
}

// baseline stores the private review of an earlier world as name.
func (j *job) baseline(name string, edit func(*world)) {
	j.t.Helper()
	old := &job{t: j.t, storage: j.t.TempDir()}
	old.store(2*time.Hour, edit, nil)
	run(j.t, 0, "assess", "--manifest", filepath.Join(old.storage, "review.json"), "--private-report", filepath.Join(j.storage, name))
}

func disown(w *world) { w.rightStates = []object{state("right", rightIDs[1])} }

func duplicate(w *world) { w.leftStates = append(w.leftStates, state("second", leftIDs[0])) }

func TestDocumentedWorkflows(t *testing.T) {
	expect := func(t *testing.T, j *job, name, failed string, texts ...string) {
		t.Helper()
		got, log, summary := j.run(name)
		if got != failed {
			t.Errorf("failed at %q, want %q: %s\n%s", got, failed, log, summary)
		}
		for _, text := range texts {
			if !strings.Contains(log+summary, text) {
				t.Errorf("no %q in\n%s\n%s", text, log, summary)
			}
		}
	}
	covered := map[string]bool{}
	scenario := func(workflow, name string, test func(*testing.T, *job)) {
		covered[workflow] = true
		t.Run(workflow+"/"+name, func(t *testing.T) {
			t.Parallel()
			test(t, newJob(t))
		})
	}

	scenario("Migration assessment", "blocked is still reported", func(t *testing.T, j *job) {
		j.store(time.Hour, duplicate, nil)
		expect(t, j, "Migration assessment", "", "Readiness: blocked", "duplicate_ownership")
	})
	scenario("Migration assessment", "unreadable evidence", func(t *testing.T, j *job) {
		j.store(time.Hour, nil, func(m object) { m["mapping"] = "canary-gone.json" })
		expect(t, j, "Migration assessment", "Assess", "manifest mapping: file not found")
	})
	scenario("Migration assessment", "no evidence", func(t *testing.T, j *job) {
		expect(t, j, "Migration assessment", "Fetch private evidence")
	})

	propose := func(t *testing.T, j *job, files map[string]any) {
		t.Helper()
		if err := os.MkdirAll(filepath.Join(j.dir, "proposed", "migration"), 0o700); err != nil {
			t.Fatal(err)
		}
		for name, value := range files {
			evidence{t, filepath.Join(j.dir, "proposed", "migration")}.write(name, value)
		}
	}
	own := func(m object) { m["mapping"], m["policy"] = "pairs.json", "decisions.json" }
	mapping := pairs(leftIDs[0], rightIDs[0], leftIDs[1], rightIDs[1])
	policy := func(key string) object {
		return object{"version": 1, "declarations": []object{rule(key, "dual_running", "aws", time.Now().Add(48*time.Hour).UTC().Format(time.DateOnly))}}
	}
	scenario("Migration pull request", "valid decision", func(t *testing.T, j *job) {
		j.store(time.Hour, nil, own)
		propose(t, j, map[string]any{"pairs.json": mapping, "decisions.json": policy(leftVPC)})
		// Nothing from the pull request may run or replace the manifest.
		propose(t, j, map[string]any{"review.json": "canary"})
		j.script(filepath.Join(j.dir, "proposed"), "your-private-download", "#!/bin/sh\necho canary\n")
		expect(t, j, "Migration pull request", "", "dual_running, active, expires within 14 days")
	})
	scenario("Migration pull request", "decision for nothing", func(t *testing.T, j *job) {
		j.store(time.Hour, nil, own)
		propose(t, j, map[string]any{"pairs.json": mapping, "decisions.json": policy(leftVPC + "0")})
		expect(t, j, "Migration pull request", "Assess", "policy_unmatched")
	})
	scenario("Migration pull request", "hostile text", func(t *testing.T, j *job) {
		j.store(time.Hour, nil, own)
		propose(t, j, map[string]any{"pairs.json": mapping, "decisions.json": "::set-env name=canary::\n$(echo canary)"})
		expect(t, j, "Migration pull request", "Assess", "manifest policy: ")
	})
	for _, linked := range []string{"proposed/migration", "proposed/migration/pairs.json"} {
		scenario("Migration pull request", "link at "+linked, func(t *testing.T, j *job) {
			j.store(time.Hour, nil, own)
			propose(t, j, map[string]any{"pairs.json": mapping, "decisions.json": policy(leftVPC)})
			path := filepath.Join(j.dir, linked)
			if err := os.Rename(path, filepath.Join(j.dir, "elsewhere")); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(filepath.Join(j.dir, "elsewhere"), path); err != nil {
				t.Fatal(err)
			}
			expect(t, j, "Migration pull request", "Take two proposed files as data", "must be a regular file")
		})
	}

	const scheduled = "Scheduled migration assessment"
	compared := func(m object) { m["previous"] = "previous.json" }
	stored := func(t *testing.T, j *job, want bool) {
		t.Helper()
		if _, err := os.Stat(filepath.Join(j.storage, "stored.json")); (err == nil) != want {
			t.Errorf("stored %v, want %v", err == nil, want)
		}
	}
	scenario(scheduled, "unchanged", func(t *testing.T, j *job) {
		j.store(time.Hour, disown, compared)
		j.baseline("previous.json", disown)
		expect(t, j, scheduled, "", "Readiness: blocked", "| new-blockers | pass | 0 |")
		stored(t, j, true)
	})
	scenario(scheduled, "new blocker", func(t *testing.T, j *job) {
		j.store(time.Hour, disown, compared)
		j.baseline("previous.json", nil)
		expect(t, j, scheduled, "Assess", "| new-blockers | fail | 1 |")
		stored(t, j, true)
	})
	scenario(scheduled, "old evidence", func(t *testing.T, j *job) {
		j.store(30*time.Hour, nil, compared)
		j.baseline("previous.json", nil)
		expect(t, j, scheduled, "Assess", "| stale-evidence | fail | 2 |", "Scan this side again")
	})
	scenario(scheduled, "error beside an old review", func(t *testing.T, j *job) {
		j.store(time.Hour, nil, compared)
		evidence{t, j.storage}.write("current-review.json", "canary")
		expect(t, j, scheduled, "Assess")
		stored(t, j, false)
	})
	scenario(scheduled, "killed after writing", func(t *testing.T, j *job) {
		j.store(time.Hour, nil, nil)
		j.tool = "#!/usr/bin/env bash\nwhile (( $# )); do [[ $1 != --private-report ]] || echo partial > \"$2\"; shift; done\nexit 137\n"
		expect(t, j, scheduled, "Assess")
		stored(t, j, false)
	})

	approve := func(t *testing.T, j *job) {
		t.Helper()
		sum, err := exec.Command("sh", "-c", `sha256sum < "$1"`, "sh", filepath.Join(j.storage, "baseline.json")).Output()
		if err != nil {
			t.Fatal(err)
		}
		j.secrets = []string{"BASELINE_SHA256=" + strings.TrimSuffix(string(sum), "  -\n")}
	}
	for _, workflow := range []string{"Migration baseline", "Migration cutover"} {
		scenario(workflow, "same as approved", func(t *testing.T, j *job) {
			j.store(time.Hour, disown, nil)
			j.baseline("baseline.json", disown)
			approve(t, j)
			expect(t, j, workflow, "", "previous review: none.")
		})
		scenario(workflow, "replaced baseline", func(t *testing.T, j *job) {
			j.store(time.Hour, disown, nil)
			j.baseline("baseline.json", nil)
			approve(t, j)
			if err := os.Remove(filepath.Join(j.storage, "baseline.json")); err != nil {
				t.Fatal(err)
			}
			j.baseline("baseline.json", disown)
			expect(t, j, workflow, "Check the baseline", "not the approved one")
		})
		scenario(workflow, "no approved digest", func(t *testing.T, j *job) {
			j.store(time.Hour, nil, nil)
			j.baseline("baseline.json", nil)
			expect(t, j, workflow, "Check the baseline", "not the approved one")
		})
		scenario(workflow, "manifest names another baseline", func(t *testing.T, j *job) {
			j.store(time.Hour, disown, compared)
			j.baseline("baseline.json", nil)
			j.baseline("previous.json", disown)
			approve(t, j)
			expect(t, j, workflow, "Assess", "previous review: changed.")
		})
	}
	scenario("Migration baseline", "any difference", func(t *testing.T, j *job) {
		j.store(time.Hour, nil, nil)
		j.baseline("baseline.json", disown)
		approve(t, j)
		expect(t, j, "Migration baseline", "Assess", "| unreviewed-changes | fail |")
	})
	scenario("Migration cutover", "fixed blocker", func(t *testing.T, j *job) {
		j.store(time.Hour, nil, nil)
		j.baseline("baseline.json", disown)
		approve(t, j)
		expect(t, j, "Migration cutover", "", "| new-blockers | pass | 0 |", "| ownership-conflicts | pass | 0 |")
	})
	scenario("Migration cutover", "recurring conflict", func(t *testing.T, j *job) {
		j.store(time.Hour, duplicate, nil)
		j.baseline("baseline.json", duplicate)
		approve(t, j)
		expect(t, j, "Migration cutover", "Assess", "| new-blockers | pass | 0 |", "| ownership-conflicts | fail | 1 |", "A gate did not pass")
	})
	scenario("Migration cutover", "error", func(t *testing.T, j *job) {
		j.store(time.Hour, nil, func(m object) { m["mapping"] = "canary-gone.json" })
		j.baseline("baseline.json", nil)
		approve(t, j)
		expect(t, j, "Migration cutover", "Assess", "The assessment did not complete")
	})
	for _, name := range documented {
		if !covered[name] {
			t.Errorf("no scenario runs %s", name)
		}
	}
}

// Every other command in the guide must also work as printed.
func TestDocumentedCommands(t *testing.T) {
	j := newJob(t)
	j.store(time.Hour, disown, nil)
	j.script(j.tools, "terraformer", j.tool)
	doc, _, _ := strings.Cut(readDoc(t, "assurance.md"), "\n## Run it in GitHub Actions\n")
	ran := 0
	for _, block := range regexp.MustCompile("(?ms)^```sh\n(.*?)^```$").FindAllStringSubmatch(doc, -1) {
		if strings.Contains(block[1], "terraformer inventory") {
			continue // needs AWS
		}
		cmd := exec.Command("bash", "-e", "-c", block[1])
		cmd.Dir = j.storage
		cmd.Env = []string{"PATH=" + j.tools + ":" + os.Getenv("PATH")}
		out, err := cmd.CombinedOutput()
		if err != nil || len(out) == 0 {
			t.Errorf("%s: %v %s", block[1], err, out)
		}
		ran++
	}
	if ran == 0 {
		t.Fatal("no commands")
	}
}
