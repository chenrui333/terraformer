// SPDX-License-Identifier: Apache-2.0

package review

import (
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

type step struct {
	name, id, uses, condition, script string
	env, with                         map[string]string
}

type workflowJob struct {
	name, condition, environment, needs string
	outputs, env                        map[string]string
	steps                               []step
}

type workflow struct {
	text string
	jobs []workflowJob
}

var expression = regexp.MustCompile(`\$\{\{ ([\w.]+) \}\}`)

// workflows reads the fixed layout of the examples in docs/assurance.md.
func workflows(t *testing.T) map[string]workflow {
	t.Helper()
	found := map[string]workflow{}
	for _, block := range regexp.MustCompile("(?ms)^```yaml\n(.*?)^```$").FindAllStringSubmatch(readAssuranceDoc(t), -1) {
		w := workflow{text: block[1]}
		name, _, _ := strings.Cut(strings.TrimPrefix(w.text, "name: "), "\n")
		_, list, _ := strings.Cut(w.text, "\njobs:\n")
		var section map[string]string
		script := false
		for line := range strings.Lines(list) {
			indent := len(line) - len(strings.TrimLeft(line, " "))
			key, value, _ := strings.Cut(strings.TrimSpace(line), ": ")
			key = strings.TrimSuffix(key, ":")
			if indent == 2 {
				w.jobs = append(w.jobs, workflowJob{name: key})
				continue
			}
			j := &w.jobs[len(w.jobs)-1]
			var s *step
			if len(j.steps) > 0 {
				s = &j.steps[len(j.steps)-1]
			}
			if script && indent >= 10 {
				s.script += line[10:]
				continue
			}
			script = false
			if strings.HasPrefix(key, "#") {
				continue
			}
			if item, ok := strings.CutPrefix(line, "      - "); ok {
				j.steps = append(j.steps, step{})
				s = &j.steps[len(j.steps)-1]
				indent = 8
				key, value, _ = strings.Cut(strings.TrimSpace(item), ": ")
			}
			fatal := func() { t.Fatalf("%s: not modelled by this test: %s", name, line) }
			switch indent {
			case 4:
				switch key {
				case "if":
					j.condition = value
				case "environment":
					j.environment = value
				case "needs":
					j.needs = value
				case "outputs":
					j.outputs = map[string]string{}
					section = j.outputs
				case "env":
					j.env = map[string]string{}
					section = j.env
				case "runs-on", "timeout-minutes", "steps":
				default:
					fatal()
				}
			case 8:
				switch key {
				case "name":
					s.name = value
				case "id":
					s.id = value
				case "uses":
					s.uses = value
				case "if":
					s.condition = value
				case "env":
					s.env = map[string]string{}
					section = s.env
				case "with":
					s.with = map[string]string{}
					section = s.with
				case "run":
					if script = value == "|"; !script {
						s.script = value
					}
				default:
					fatal()
				}
			case 6, 10:
				section[key] = value
			default:
				fatal()
			}
		}
		found[name] = w
	}
	return found
}

const (
	pushed    = "Migration review"
	onDemand  = "Migration assessment"
	scheduled = "Scheduled migration assessment"
	baseline  = "Migration baseline"
	cutover   = "Migration cutover"
	proposed  = "Migration pull request"
)

var documented = []string{pushed, onDemand, scheduled, baseline, cutover, proposed}

func TestDocumentedWorkflowsLimitTrust(t *testing.T) {
	found := workflows(t)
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
	if len(found) != len(documented) {
		t.Fatalf("%d workflows, want %d", len(found), len(documented))
	}
	for _, name := range documented {
		w := found[name]
		if !strings.Contains(w.text, "\npermissions:\n  contents: read\n") || strings.Count(w.text, "permissions:") != 1 {
			t.Errorf("%s: needs only read access", name)
		}
		if strings.Contains(w.text, "\n  pull_request_target:") != (name == proposed) {
			t.Errorf("%s: unexpected trigger", name)
		}
		// A fixed path outside the runner's own directory can belong to another job.
		for _, forbidden := range []string{"artifact", "actions/cache", "github-script", "GITHUB_TOKEN", "github.token", "set -x", "allow-unsafe-pr-checkout", "\n  pull_request:", "/tmp/"} {
			if strings.Contains(w.text, forbidden) {
				t.Errorf("%s: contains %s", name, forbidden)
			}
		}
		for _, j := range w.jobs {
			// Credentials for pull requests must not depend on the settings of
			// the environment that unattended jobs share.
			want := map[bool]string{false: "migration-review", true: "migration-pull-request"}[name == proposed]
			if j.name != "assess" {
				want = "production"
			}
			if j.environment != want {
				t.Errorf("%s: job %s uses environment %q, want %q", name, j.name, j.environment, want)
			}
			// GitHub reports a skipped job as successful.
			if j.condition != "" {
				t.Errorf("%s: job %s can be skipped", name, j.name)
			}
			for _, s := range j.steps {
				// An action that the repository itself pins gets the same updates.
				if s.uses != "" && (!regexp.MustCompile(`^[\w/-]+@[0-9a-f]{40} # v\S+$`).MatchString(s.uses) || !strings.Contains(used.String(), s.uses)) {
					t.Errorf("%s: %s is not pinned like the repository's own workflows", name, s.uses)
				}
				if strings.Contains(s.uses, "checkout") && s.with["persist-credentials"] != "false" {
					t.Errorf("%s: a checkout keeps its token", name)
				}
				// An expression would paste untrusted text into the shell.
				if strings.Contains(s.script, "${{") {
					t.Errorf("%s: step %q expands an expression in its script", name, s.name)
				}
			}
		}
	}
}

// ci runs every script of an example with stubs for Go and private storage.
type ci struct {
	t                         *testing.T
	dir, storage, repo, tools string
	tool                      string            // replaces the compiled review tool
	secrets                   map[string]string // by name
	fork, public              bool
	edit                      func(string) string             // changes a script as the guide tells the reader to
	between                   func(outputs map[string]string) // runs before a dependent job
}

func newCI(t *testing.T) *ci {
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
	c := &ci{t: t, dir: t.TempDir(), storage: t.TempDir(), repo: t.TempDir(), tools: t.TempDir()}
	// The real command, in the process that TestAssessChild starts.
	c.tool = "#!/usr/bin/env bash\nASSESS_CHILD=$(printf '%s\\n' \"$@\") exec '" + self + "' -test.run='^TestAssessChild$'\n"
	return c
}

func (c *ci) script(dir, name, content string) {
	// A process that another test starts now would inherit the open file, and
	// Linux does not run a file that is open for writing.
	syscall.ForkLock.RLock()
	defer syscall.ForkLock.RUnlock()
	evidence{c.t, dir}.write(name, content)
	if err := os.Chmod(filepath.Join(dir, name), 0o700); err != nil {
		c.t.Fatal(err)
	}
}

// expand resolves expressions. GitHub replaces an unset secret or output by an
// empty string.
func (c *ci) expand(text string, context map[string]string) string {
	return expression.ReplaceAllStringFunc(text, func(match string) string {
		name := expression.FindStringSubmatch(match)[1]
		value, ok := context[name]
		if !ok && !strings.HasPrefix(name, "secrets.") && !strings.Contains(name, ".outputs.") {
			c.t.Fatalf("expression not modelled by this test: %s", match)
		}
		return value
	})
}

// run returns the first step that failed, or "" for a run that GitHub reports
// as successful, with the log and the job summary.
func (c *ci) run(name string) (failed, log, summary string) {
	t := c.t
	t.Helper()
	w, ok := workflows(t)[name]
	if !ok {
		t.Fatalf("no workflow %q", name)
	}
	context := map[string]string{"github.event.pull_request.head.sha": "head"}
	for key, value := range c.secrets {
		context["secrets."+key] = value
	}
	c.script(c.tools, "tool", c.tool)
	c.script(c.tools, "go", "#!/usr/bin/env bash\n[[ \"$1 $2 $4\" == 'build -o ./cmd/review' ]] && cp '"+c.tools+"/tool' \"$3\"\n")
	// Real storage commands print paths and identities.
	const noise = "echo canary-storage; echo canary-storage >&2\n"
	c.script(c.dir, "your-private-download", "#!/usr/bin/env bash\n"+noise+"cp -R '"+c.storage+"'/* \"$1\"\n")
	c.script(c.dir, "your-private-upload", "#!/usr/bin/env bash\n"+noise+"cp \"$1\" '"+c.storage+"/stored.json'\n")
	for _, j := range w.jobs {
		switch j.condition {
		case "":
		case "github.event.pull_request.head.repo.full_name == github.repository":
			if c.fork {
				continue // skipped, which counts as success
			}
		default:
			t.Fatalf("condition not modelled by this test: %s", j.condition)
		}
		if j.needs != "" {
			if failed != "" {
				continue
			}
			outputs := map[string]string{}
			for key, value := range context {
				if output, ok := strings.CutPrefix(key, "needs."+j.needs+".outputs."); ok {
					outputs[output] = value
				}
			}
			if c.between != nil {
				c.between(outputs)
			}
			for key, value := range outputs {
				context["needs."+j.needs+".outputs."+key] = value
			}
		}
		jobFailed, jobLog, jobSummary := c.runJob(name, j, context)
		failed, log, summary = jobFailed, log+jobLog, summary+jobSummary
	}
	return failed, log, summary
}

func (c *ci) runJob(name string, j workflowJob, context map[string]string) (failed, log, summary string) {
	t := c.t
	t.Helper()
	temp, files := t.TempDir(), t.TempDir()
	// What another job left on a shared runner must survive.
	foreign := filepath.Join(temp, "migration-evidence")
	if err := os.Mkdir(foreign, 0o700); err != nil {
		t.Fatal(err)
	}
	evidence{t, foreign}.write("other-job", "")
	environment := maps.Clone(j.env)
	if environment == nil {
		environment = map[string]string{}
	}
	private := append(slices.Clone(canaries), c.storage, c.dir, temp)
	for _, s := range j.steps {
		run := failed == ""
		switch s.condition {
		case "":
		case "always()":
			run = true
		case "${{ always() && env.EVIDENCE != '' }}":
			run = environment["EVIDENCE"] != ""
		case "${{ !cancelled() && steps.assess.outputs.complete == 'true' }}":
			run = context["steps.assess.outputs.complete"] == "true"
		case "${{ !github.event.repository.private || github.event.pull_request.head.repo.full_name != github.repository }}":
			run = run && (c.public || c.fork)
		default:
			t.Fatalf("condition not modelled by this test: %s", s.condition)
		}
		if !run {
			continue
		}
		if path := s.with["path"]; path != "" {
			if ref := c.expand(s.with["ref"], context); (ref == "head") != (name == proposed) {
				t.Errorf("%s: checks out %q", name, ref)
			}
			if out, err := exec.Command("cp", "-R", c.repo, filepath.Join(c.dir, path)).CombinedOutput(); err != nil { //nolint:gosec // G204: test directories
				t.Fatalf("%v: %s", err, out)
			}
		}
		if s.script == "" {
			continue
		}
		if c.edit != nil {
			s.script = c.edit(s.script)
		}
		// The runner's default shell.
		cmd := exec.Command("bash", "-e", "-c", s.script) //nolint:gosec // G204: runs the documented workflow
		cmd.Dir = c.dir
		cmd.Env = []string{"PATH=" + c.tools + ":" + os.Getenv("PATH"), "RUNNER_TEMP=" + temp, "GITHUB_STEP_SUMMARY=" + filepath.Join(files, "summary"),
			"GITHUB_OUTPUT=" + filepath.Join(files, "output"), "GITHUB_ENV=" + filepath.Join(files, "env")}
		for _, list := range []map[string]string{environment, s.env} {
			for key, value := range list {
				cmd.Env = append(cmd.Env, key+"="+c.expand(value, context))
			}
		}
		out, err := cmd.CombinedOutput()
		log += string(out)
		if err != nil && failed == "" {
			failed = s.name
		}
		record := func(file, prefix string, more map[string]string) {
			data, _ := os.ReadFile(filepath.Join(files, file))
			for line := range strings.Lines(string(data)) {
				key, value, _ := strings.Cut(strings.TrimSpace(line), "=")
				context[prefix+key] = value
				if more != nil {
					more[key] = value
				}
			}
		}
		record("output", "steps."+s.id+".outputs.", nil)
		_ = os.Remove(filepath.Join(files, "output"))
		record("env", "env.", environment)
	}
	for key, value := range j.outputs {
		context["needs."+j.name+".outputs."+key] = c.expand(value, context)
	}
	data, _ := os.ReadFile(filepath.Join(files, "summary"))
	summary = string(data)
	for _, text := range private {
		if strings.Contains(log+summary, text) {
			t.Errorf("%s disclosed %q:\n%s\n%s", name, text, log, summary)
		}
	}
	left, err := os.ReadDir(temp)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range left {
		if entry.Name() != "migration-evidence" && entry.Name() != "terraformer-review" {
			t.Errorf("%s left %s behind", name, entry.Name())
		}
	}
	if _, err := os.Stat(filepath.Join(foreign, "other-job")); err != nil {
		t.Errorf("%s removed the evidence of another job", name)
	}
	return failed, log, summary
}

// store fills the private storage with evidence of the given age.
func (c *ci) store(age time.Duration, edit func(*world), more func(object)) {
	c.t.Helper()
	w := newWorld(c.t, "2027-03-10")
	w.rules = []object{rule(leftVPC, "dual_running", "aws", "9999-12-31")}
	for _, s := range []object{w.left, w.right} {
		completed := time.Now().Add(-age).UTC()
		s["provenance"].(object)["started_at"] = completed.Add(-time.Minute).Format(time.RFC3339)
		s["provenance"].(object)["completed_at"] = completed.Format(time.RFC3339)
	}
	if edit != nil {
		edit(w)
	}
	path := w.manifest("")
	if err := os.CopyFS(c.storage, os.DirFS(filepath.Dir(path))); err != nil {
		c.t.Fatal(err)
	}
	manifest := rewrite(c.t, path, func(m object) {
		if more != nil {
			more(m)
		}
	})
	if err := os.Rename(manifest, filepath.Join(c.storage, "review.json")); err != nil {
		c.t.Fatal(err)
	}
}

// baseline stores the private review of an earlier world as name.
func (c *ci) baseline(name string, edit func(*world)) {
	c.t.Helper()
	old := &ci{t: c.t, storage: c.t.TempDir()}
	old.store(2*time.Hour, edit, nil)
	path := filepath.Join(c.storage, name)
	if err := os.RemoveAll(path); err != nil {
		c.t.Fatal(err)
	}
	run(c.t, 0, "assess", "--manifest", filepath.Join(old.storage, "review.json"), "--private-report", path)
}

// approve does what the guide asks of the person who accepts a baseline.
func (c *ci) approve() {
	c.t.Helper()
	for from, to := range map[string]string{"canary-pairs.json": "pairs.json", "canary-policy.json": "decisions.json"} {
		data, err := os.ReadFile(filepath.Join(c.storage, from))
		if err != nil {
			c.t.Fatal(err)
		}
		evidence{c.t, c.storage}.write(to, string(data))
	}
	command := regexp.MustCompile("(?m)^sha256sum .*$").FindString(readAssuranceDoc(c.t))
	if c.edit != nil {
		command = c.edit(command)
	}
	cmd := exec.Command("bash", "-c", command)
	cmd.Dir = c.storage
	sum, err := cmd.Output()
	digest, _, ok := strings.Cut(string(sum), " ")
	if err != nil || !ok {
		c.t.Fatalf("%q: %v %s", command, err, sum)
	}
	c.secrets = map[string]string{"MIGRATION_APPROVED_SHA256": digest}
}

// content is the repository whose commit a workflow checks out.
func (c *ci) content(files map[string]any) {
	c.t.Helper()
	if err := os.MkdirAll(filepath.Join(c.repo, "migration"), 0o700); err != nil {
		c.t.Fatal(err)
	}
	for name, value := range files {
		evidence{c.t, filepath.Join(c.repo, "migration")}.write(name, value)
	}
}

func disown(w *world) { w.rightStates = []object{state("right", rightIDs[1])} }

func duplicate(w *world) { w.leftStates = append(w.leftStates, state("second", leftIDs[0])) }

func drift(w *world) { resources(w.right)[0]["config"].(object)["cidr"] = "10.99.0.0/20" }

func TestDocumentedWorkflows(t *testing.T) {
	expect := func(t *testing.T, c *ci, name, failed string, texts ...string) {
		t.Helper()
		got, log, summary := c.run(name)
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
	scenario := func(workflow, name string, test func(*testing.T, *ci)) {
		covered[workflow] = true
		t.Run(workflow+"/"+name, func(t *testing.T) {
			t.Parallel()
			test(t, newCI(t))
		})
	}
	compared := func(m object) { m["previous"] = "previous.json" }

	for _, workflow := range documented {
		scenario(workflow, "no evidence", func(t *testing.T, c *ci) {
			c.content(nil)
			expect(t, c, workflow, "Fetch private evidence")
		})
		// The shell would run a tool that a later write through a link replaced.
		scenario(workflow, "stored link", func(t *testing.T, c *ci) {
			c.content(nil)
			c.store(time.Hour, nil, nil)
			if err := os.Symlink("../terraformer-review", filepath.Join(c.storage, "checked.json")); err != nil {
				t.Fatal(err)
			}
			expect(t, c, workflow, "Fetch private evidence", "must be regular files")
		})
	}

	scenario(onDemand, "blocked is still reported", func(t *testing.T, c *ci) {
		c.store(time.Hour, duplicate, nil)
		expect(t, c, onDemand, "", "Readiness: blocked", "duplicate_ownership")
	})
	scenario(onDemand, "unreadable evidence", func(t *testing.T, c *ci) {
		c.store(time.Hour, nil, func(m object) { m["mapping"] = "canary-gone.json" })
		expect(t, c, onDemand, "Assess", "manifest mapping: file not found")
	})

	mapping := pairs(leftIDs[0], rightIDs[0], leftIDs[1], rightIDs[1])
	policy := func(key string) object {
		return object{"version": 1, "declarations": []object{rule(key, "dual_running", "aws", time.Now().Add(48*time.Hour).UTC().Format(time.DateOnly))}}
	}
	for _, workflow := range []string{pushed, proposed} {
		const take = "Take the two files as data"
		scenario(workflow, "valid decision", func(t *testing.T, c *ci) {
			c.store(time.Hour, nil, nil)
			// Nothing from the checkout may run or replace the manifest.
			c.content(map[string]any{"pairs.json": mapping, "decisions.json": policy(leftVPC), "review.json": "canary"})
			c.script(c.repo, "your-private-download", "#!/bin/sh\necho canary\n")
			expect(t, c, workflow, "", "dual_running, active, expires within 14 days")
		})
		scenario(workflow, "decision for nothing", func(t *testing.T, c *ci) {
			c.store(time.Hour, nil, nil)
			c.content(map[string]any{"pairs.json": mapping, "decisions.json": policy(leftVPC + "0")})
			expect(t, c, workflow, "Assess", "policy_unmatched")
		})
		// The stored manifest names other files. The committed ones still count.
		scenario(workflow, "garbage", func(t *testing.T, c *ci) {
			c.store(time.Hour, nil, func(m object) { delete(m, "policy") })
			c.content(map[string]any{"pairs.json": mapping, "decisions.json": "::set-env name=canary::\n$(echo canary)"})
			expect(t, c, workflow, "Assess", "manifest policy: ")
		})
		scenario(workflow, "no decisions yet", func(t *testing.T, c *ci) {
			c.edit = withoutDecisions
			c.store(time.Hour, nil, nil)
			c.content(map[string]any{"pairs.json": mapping})
			expect(t, c, workflow, "", "Not supplied: ", "policy")
		})
		for _, linked := range []string{"migration", "migration/pairs.json"} {
			scenario(workflow, "link at "+linked, func(t *testing.T, c *ci) {
				c.store(time.Hour, nil, nil)
				c.content(map[string]any{"pairs.json": mapping, "decisions.json": policy(leftVPC)})
				path, elsewhere := filepath.Join(c.repo, linked), filepath.Join(c.dir, "elsewhere")
				if err := os.Rename(path, elsewhere); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(elsewhere, path); err != nil {
					t.Fatal(err)
				}
				expect(t, c, workflow, take, "must be a regular file")
			})
		}
	}
	for name, edit := range map[string]func(*ci){
		"fork":              func(c *ci) { c.fork = true },
		"public repository": func(c *ci) { c.public = true },
	} {
		scenario(proposed, name, func(t *testing.T, c *ci) {
			c.store(time.Hour, nil, nil)
			c.content(map[string]any{"pairs.json": mapping, "decisions.json": policy(leftVPC)})
			edit(c)
			expect(t, c, proposed, "Reject forks and public repositories")
		})
	}

	stored := func(t *testing.T, c *ci, want bool) {
		t.Helper()
		if _, err := os.Stat(filepath.Join(c.storage, "stored.json")); (err == nil) != want {
			t.Errorf("stored %v, want %v", err == nil, want)
		}
	}
	scenario(scheduled, "unchanged", func(t *testing.T, c *ci) {
		c.store(time.Hour, disown, compared)
		c.baseline("previous.json", disown)
		expect(t, c, scheduled, "", "Readiness: blocked", "| new-blockers | pass | 0 |")
		stored(t, c, true)
	})
	scenario(scheduled, "new blocker", func(t *testing.T, c *ci) {
		c.store(time.Hour, disown, compared)
		c.baseline("previous.json", nil)
		expect(t, c, scheduled, "Assess", "| new-blockers | fail | 1 |")
		stored(t, c, true)
	})
	scenario(scheduled, "old evidence", func(t *testing.T, c *ci) {
		c.store(30*time.Hour, nil, compared)
		c.baseline("previous.json", nil)
		expect(t, c, scheduled, "Assess", "| stale-evidence | fail | 2 |", "Scan this side again")
	})
	scenario(scheduled, "error beside an old review", func(t *testing.T, c *ci) {
		c.store(time.Hour, nil, compared)
		evidence{t, c.storage}.write("current-review.json", "canary")
		expect(t, c, scheduled, "Assess")
		stored(t, c, false)
	})
	scenario(scheduled, "killed after writing", func(t *testing.T, c *ci) {
		c.store(time.Hour, nil, nil)
		c.tool = "#!/usr/bin/env bash\nwhile (( $# )); do [[ $1 != --private-report ]] || echo partial > \"$2\"; shift; done\nexit 137\n"
		expect(t, c, scheduled, "Assess")
		stored(t, c, false)
	})

	const check, rejected = "Check the approved files", "are not the approved ones"
	for _, workflow := range []string{baseline, cutover} {
		scenario(workflow, "same as approved", func(t *testing.T, c *ci) {
			c.store(time.Hour, disown, nil)
			c.baseline("baseline.json", disown)
			c.approve()
			expect(t, c, workflow, "", "previous review: none.")
		})
		scenario(workflow, "no decisions yet", func(t *testing.T, c *ci) {
			c.edit = withoutDecisions
			c.store(time.Hour, nil, nil)
			old := &ci{t: t, storage: t.TempDir()}
			old.store(2*time.Hour, nil, func(m object) { delete(m, "policy") })
			run(t, 0, "assess", "--manifest", filepath.Join(old.storage, "review.json"), "--private-report", filepath.Join(c.storage, "baseline.json"))
			c.approve()
			expect(t, c, workflow, "", "previous review: none.")
		})
		// Someone who can write only to storage must not change what is approved.
		for name, tamper := range map[string]func(*ci){
			"baseline": func(c *ci) { c.baseline("baseline.json", drift) },
			"mapping": func(c *ci) {
				rules := pairs(leftIDs[0], rightIDs[0], leftIDs[1], rightIDs[1])
				rules["pairs"].([]object)[0]["expected"] = []object{{"field": "cidr", "left": "10.99.0.0/16", "right": "10.99.0.0/20"}}
				evidence{c.t, c.storage}.write("pairs.json", rules)
			},
			"decisions": func(c *ci) {
				evidence{c.t, c.storage}.write("decisions.json", policy(leftIDs[1]))
			},
			"missing decisions": func(c *ci) {
				if err := os.Remove(filepath.Join(c.storage, "decisions.json")); err != nil {
					c.t.Fatal(err)
				}
			},
			"no approval": func(c *ci) { c.secrets = nil },
		} {
			scenario(workflow, "tampered "+name, func(t *testing.T, c *ci) {
				c.store(time.Hour, drift, nil)
				c.baseline("baseline.json", nil)
				c.approve()
				tamper(c)
				expect(t, c, workflow, check, rejected)
			})
		}
		// The stored manifest cannot select files that nobody approved.
		scenario(workflow, "manifest names other files", func(t *testing.T, c *ci) {
			c.store(time.Hour, drift, func(m object) { m["previous"], m["mapping"], m["policy"] = "previous.json", "loose.json", "loose.json" })
			c.baseline("baseline.json", nil)
			c.baseline("previous.json", drift)
			c.approve()
			expect(t, c, workflow, "Assess", "previous review: changed.")
		})
	}
	scenario(baseline, "any difference", func(t *testing.T, c *ci) {
		c.store(time.Hour, nil, nil)
		c.baseline("baseline.json", disown)
		c.approve()
		expect(t, c, baseline, "Assess", "| unreviewed-changes | fail |")
	})
	scenario(cutover, "fixed blocker", func(t *testing.T, c *ci) {
		c.store(time.Hour, nil, nil)
		c.baseline("baseline.json", disown)
		c.approve()
		expect(t, c, cutover, "", "| new-blockers | pass | 0 |", "| ownership-conflicts | pass | 0 |", "Replace this step")
	})
	scenario(cutover, "recurring conflict", func(t *testing.T, c *ci) {
		c.store(time.Hour, duplicate, nil)
		c.baseline("baseline.json", duplicate)
		c.approve()
		expect(t, c, cutover, "Assess", "| new-blockers | pass | 0 |", "| ownership-conflicts | fail | 1 |", "A gate did not pass")
	})
	scenario(cutover, "error", func(t *testing.T, c *ci) {
		c.store(time.Hour, nil, func(m object) { m["source"].(object)["inventory"] = "canary-gone.json" })
		c.baseline("baseline.json", nil)
		c.approve()
		expect(t, c, cutover, "Assess", "The assessment did not complete")
	})
	// An approval can take 30 days, and a rerun reuses the outputs of old jobs.
	ago := func(age time.Duration) func(map[string]string) {
		return func(outputs map[string]string) {
			outputs["checked"] = strconv.FormatInt(time.Now().Add(-age).Unix(), 10)
		}
	}
	for _, tc := range []struct {
		name, failed string
		between      func(map[string]string)
	}{
		{"approved in time", "", ago(50 * time.Minute)},
		{"approved too late", "Check the age of the assessment", ago(61 * time.Minute)},
		{"no time", "Check the age of the assessment", func(outputs map[string]string) { clear(outputs); outputs["checked"] = "" }},
		{"not a time", "Check the age of the assessment", func(outputs map[string]string) { outputs["checked"] = "now" }},
	} {
		scenario(cutover, tc.name, func(t *testing.T, c *ci) {
			c.store(time.Hour, nil, nil)
			c.baseline("baseline.json", nil)
			c.approve()
			c.between = tc.between
			expect(t, c, cutover, tc.failed)
		})
	}
	for _, name := range documented {
		if !covered[name] {
			t.Errorf("no scenario runs %s", name)
		}
	}
}

// withoutDecisions makes the edits that the guide describes for a migration
// that has no recorded decisions.
func withoutDecisions(script string) string {
	return strings.NewReplacer(" decisions.json", "", `.policy = "decisions.json"`, "del(.policy)").Replace(script)
}

// Every other command in the guide must also work as printed.
func TestDocumentedCommands(t *testing.T) {
	c := newCI(t)
	c.store(time.Hour, disown, nil)
	c.script(c.tools, "terraformer", c.tool)
	doc, _, _ := strings.Cut(readAssuranceDoc(t), "\n## Run it in GitHub Actions\n")
	ran := 0
	for _, block := range regexp.MustCompile("(?ms)^```sh\n(.*?)^```$").FindAllStringSubmatch(doc, -1) {
		if strings.Contains(block[1], "terraformer inventory") {
			continue // needs AWS
		}
		cmd := exec.Command("bash", "-e", "-c", block[1]) //nolint:gosec // G204: runs the documented commands
		cmd.Dir = c.storage
		cmd.Env = []string{"PATH=" + c.tools + ":" + os.Getenv("PATH")}
		out, err := cmd.CombinedOutput()
		if redirected := strings.Contains(block[1], " > "); err != nil || (len(out) == 0) != redirected {
			t.Errorf("%s: %v %s", block[1], err, out)
		}
		ran++
	}
	if ran == 0 {
		t.Fatal("no commands")
	}
}
