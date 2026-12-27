// SPDX-License-Identifier: Apache-2.0

package review

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/chenrui333/terraformer/internal/assurance"
	"github.com/chenrui333/terraformer/internal/migration"
	"github.com/spf13/cobra"
)

const (
	leftAccount  = "111111111111"
	rightAccount = "222222222222"
	leftVPC      = "vpc-11111111"
	rightVPC     = "vpc-22222222"
	asOf         = "2027-03-10T12:00:00Z"
	leftKey      = "aws/" + leftAccount + "/us-east-1/aws_vpc/" + leftVPC
)

// Any of these in output would disclose evidence. Fixtures use them in every
// field that an operator could fill with something private.
var canaries = []string{
	leftAccount, rightAccount, "vpc-", "arn:", "us-east-1", "10.99.", "canary", "lineage-", "registry.terraform.io",
}

type evidence struct {
	t   *testing.T
	dir string
}

type object = map[string]any

func (e evidence) write(name string, value any) string {
	e.t.Helper()
	data, ok := value.(string)
	if !ok {
		encoded, err := json.Marshal(value)
		if err != nil {
			e.t.Fatal(err)
		}
		data = string(encoded)
	}
	root, err := os.OpenRoot(e.dir)
	if err != nil {
		e.t.Fatal(err)
	}
	defer root.Close()
	if err := root.WriteFile(name, []byte(data), 0o600); err != nil {
		e.t.Fatal(err)
	}
	return filepath.Join(e.dir, name)
}

func snapshot(account, day string, ids ...string) object {
	rows := []object{}
	for _, id := range ids {
		rows = append(rows, object{"id": id, "name": "canary-name", "ownership": "account", "evidence": []string{"caller-account"},
			"config": object{"cidr": "10.99.0.0/16", "tenancy": "default", "secondary_cidrs": "(not set)"}})
	}
	return object{"version": 2, "provider": "aws", "account": account, "region": "us-east-1",
		"provenance": object{"partition": "aws", "endpoint_region": "us-east-1", "terraformer_version": "0.20.0",
			"started_at": day + "T10:00:00Z", "completed_at": day + "T10:05:00Z",
			"selected_types": []string{"aws_vpc"}, "read_permissions": object{"aws_vpc": "ec2:DescribeVpcs"}},
		"collections": []object{{"type": "aws_vpc", "status": "complete", "permission": "ec2:DescribeVpcs", "resources": rows}}}
}

func state(lineage string, ids ...string) object {
	resources := []object{}
	for _, id := range ids {
		resources = append(resources, object{"mode": "managed", "type": "aws_vpc", "name": "canary_address_" + strings.ReplaceAll(id, "-", "_"),
			"provider":  `provider["registry.terraform.io/hashicorp/aws"]`,
			"instances": []object{{"attributes": object{"id": id}}}})
	}
	return object{"version": 4, "serial": 1, "lineage": "lineage-" + lineage, "resources": resources}
}

func pairs(ids ...string) object {
	list := []object{}
	for pair := range slices.Chunk(ids, 2) {
		list = append(list, object{"logical_id": "canary-" + pair[0], "type": "aws_vpc", "left": pair[0], "right": pair[1]})
	}
	return object{"left": object{"account": leftAccount, "region": "us-east-1"},
		"right": object{"account": rightAccount, "region": "us-east-1"}, "pairs": list}
}

// newEvidence describes an aligned move collected on the given day.
func newEvidence(t *testing.T, day string) evidence {
	e := evidence{t, t.TempDir()}
	e.write("canary-left.json", snapshot(leftAccount, day, leftVPC))
	e.write("canary-right.json", snapshot(rightAccount, day, rightVPC))
	e.write("canary-left.tfstate", state("left", leftVPC))
	e.write("canary-right.tfstate", state("right", rightVPC))
	e.write("canary-pairs.json", pairs(leftVPC, rightVPC))
	return e
}

func (e evidence) manifest(edit func(m, source, destination object)) string {
	e.t.Helper()
	source := object{"inventory": "canary-left.json", "states": []string{"canary-left.tfstate"},
		"bindings": []string{"1:aws:" + leftAccount + ":us-east-1"}}
	destination := object{"inventory": "canary-right.json", "states": []string{"canary-right.tfstate"},
		"bindings": []string{"1:aws:" + rightAccount + ":us-east-1"}}
	m := object{"version": 1, "source": source, "destination": destination, "mapping": "canary-pairs.json"}
	if edit != nil {
		edit(m, source, destination)
	}
	return e.write("canary-manifest.json", m)
}

func previous(m, _, _ object) { m["previous"] = "canary-previous.json" }

func execute(out io.Writer, args ...string) (int, string) {
	// SetErr catches anything Cobra might print beside the returned error.
	var diagnostics bytes.Buffer
	root := &cobra.Command{Use: "terraformer-review", SilenceUsage: true, SilenceErrors: true}
	AddCommands(root, nil)
	root.SetOut(out)
	root.SetErr(&diagnostics)
	root.SetArgs(args)
	code, err := ExitStatus(root.Execute())
	if err != nil {
		diagnostics.WriteString(err.Error())
	}
	return code, diagnostics.String()
}

func run(t *testing.T, want int, args ...string) string {
	t.Helper()
	var out bytes.Buffer
	code, diagnostic := execute(&out, args...)
	if code != want || (code == 1) != (diagnostic != "") || code == 1 && out.Len() != 0 {
		t.Fatalf("%v: exit %d, want %d: %s\n%s", args, code, want, diagnostic, out.String())
	}
	if args[0] == "assess" && strings.HasPrefix(out.String(), "{") {
		checkReport(t, out.String())
	}
	for _, canary := range canaries {
		if strings.Contains(out.String()+diagnostic, canary) {
			t.Errorf("%v disclosed %q:\n%s%s", args, canary, out.String(), diagnostic)
		}
	}
	return out.String() + diagnostic
}

type verdict struct {
	Readiness, Change string
	New               *struct{ Count int } `json:"new_blockers"`
	Recurring         *struct {
		Count int
		Items []struct {
			Side, Type string
			Node       int
			Reasons    []string
		}
	} `json:"recurring_blockers"`
	Resolved    *struct{ Count int } `json:"resolved_blockers"`
	Unconfirmed *struct{ Count int } `json:"unconfirmed_resolutions"`
	Conflicts   struct{ Count int }  `json:"ownership_conflicts"`
	Decisions   []struct{ Side, Classification, Status string }
	Evidence    struct {
		Freshness []struct {
			Side, Role, Status string
			Count              int
		}
	}
	Blockers struct {
		Items []struct {
			Side    string
			Node    int
			Reasons []string
		}
	}
	Counts []struct {
		Side, Reason string
		Count        int
	}
	Limits      []struct{ Side, Kind string } `json:"limits"`
	NotSupplied []string                      `json:"not_supplied"`
	Gates       []struct {
		Name, Result string
		Count        int
	}
}

func assess(t *testing.T, want int, args ...string) verdict {
	t.Helper()
	var v verdict
	out := run(t, want, append([]string{"assess", "--as-of", asOf, "--manifest"}, args...)...)
	if err := json.Unmarshal([]byte(out), &v); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	return v
}

func TestAssessAligned(t *testing.T) {
	e := newEvidence(t, "2027-03-10")
	path := e.manifest(nil)
	v := assess(t, 0, path)
	if v.Readiness != "review" || v.Change != "not_compared" || v.New != nil {
		t.Fatalf("%+v", v)
	}
	for _, key := range []string{"previous", "policy", "source.context", "destination.workspaces"} {
		if !slices.Contains(v.NotSupplied, key) {
			t.Errorf("silent about missing %s: %v", key, v.NotSupplied)
		}
	}
	for _, format := range []string{"json", "markdown"} {
		out := strings.ToLower(run(t, 0, "assess", "--manifest", path, "--format", format))
		for _, claim := range []string{"safe", "ready to", "approved", "202"} {
			if strings.Contains(out, claim) {
				t.Errorf("%s output claims %q: %s", format, claim, out)
			}
		}
	}
}

func TestAssessUnchangedBlocker(t *testing.T) {
	old, now := newEvidence(t, "2027-03-09"), newEvidence(t, "2027-03-10")
	for _, e := range []evidence{old, now} {
		e.write("canary-right.tfstate", state("right"))
	}
	private := filepath.Join(now.dir, "canary-previous.json")
	run(t, 0, "assess", "--manifest", old.manifest(nil), "--private-report", private)
	path := now.manifest(previous)
	v := assess(t, 0, path)
	if v.Change != "none" || v.Readiness != "blocked" || v.New.Count != 0 || v.Resolved.Count != 0 || v.Recurring.Count == 0 {
		t.Fatalf("lost recurring blocker: %+v", v)
	}
	item := v.Recurring.Items[len(v.Recurring.Items)-1]
	if item.Side != "destination" || item.Type != "aws_vpc" || item.Node != 1 || !slices.Contains(item.Reasons, "review_ownership") {
		t.Fatalf("recurring blocker not described: %+v", item)
	}
	text := run(t, 0, "assess", "--as-of", asOf, "--manifest", path, "--format", "markdown")
	if !strings.Contains(text, "**Readiness: blocked. Change since the previous review: none.**") ||
		!strings.Contains(text, "## Recurring blockers\n\n- destination node 1 aws_vpc: review_ownership\n") {
		t.Fatal(text)
	}
	if v = assess(t, 7, path, "--fail-on", "new-blockers,unreviewed-changes,blockers"); v.Gates[0].Result != "pass" || v.Gates[1].Result != "fail" || v.Gates[2].Result != "pass" {
		t.Fatalf("%+v", v.Gates)
	}
}

func TestAssessManifest(t *testing.T) {
	e := newEvidence(t, "2027-03-10")
	path := e.manifest(nil)
	want := run(t, 0, "assess", "--as-of", asOf, "--manifest", path)
	t.Run("relative paths ignore the working directory", func(t *testing.T) {
		t.Chdir(t.TempDir())
		if got := run(t, 0, "assess", "--as-of", asOf, "--manifest", path); got != want {
			t.Fatal(got)
		}
		t.Chdir(filepath.Dir(e.dir))
		if got := run(t, 0, "assess", "--as-of", asOf, "--manifest", filepath.Join(filepath.Base(e.dir), "canary-manifest.json")); got != want {
			t.Fatal(got)
		}
	})
	t.Run("missing files", func(t *testing.T) {
		missing := func(key string) func(m, source, destination object) {
			return func(m, source, destination object) {
				side, name, nested := strings.Cut(key, ".")
				target := m
				if nested {
					target = map[string]object{"source": source, "destination": destination}[side]
				} else {
					name = key
				}
				switch name {
				case "states", "context":
					target[name] = []string{"canary-absent.json"}
				case "workspaces":
					delete(target, "bindings")
					fallthrough
				default:
					target[name] = "canary-absent.json"
				}
			}
		}
		for key, named := range map[string]string{
			"source.inventory": "source.inventory", "source.states": "source.states", "source.workspaces": "source.workspaces", "source.context": "source.context",
			"destination.inventory": "destination.inventory", "destination.states": "destination.states", "destination.workspaces": "destination.workspaces", "destination.context": "destination.context",
			"mapping": "mapping", "policy": "policy", "previous": "previous",
		} {
			out := run(t, 1, "assess", "--manifest", e.manifest(missing(key)))
			if !strings.Contains(out, named) || strings.Contains(out, "--mapping") || strings.Contains(out, "--state") {
				t.Errorf("%s: unclear diagnostic %q", key, out)
			}
		}
		run(t, 1, "assess", "--manifest", filepath.Join(e.dir, "canary-nowhere.json"))
	})
	t.Run("strict", func(t *testing.T) {
		const sides = `"source":{"inventory":"canary-left.json"},"destination":{"inventory":"canary-right.json"}`
		run(t, 0, "assess", "--manifest", e.write("m.json", `{"version":1,`+sides+`}`))
		for _, invalid := range []string{
			`{` + sides + `}`,
			`{"version":2,` + sides + `}`,
			`{"version":1,"version":1,` + sides + `}`,
			`{"version":1,"canary":true,` + sides + `}`,
			`{"version":1,"Mapping":"canary",` + sides + `}`,
			`{"version":1,"mapping":null,` + sides + `}`,
			`{"version":1,` + sides + `}{}`,
			`{"version":1,"source":{"inventory":"canary-left.json"}}`,
			`{"version":1,"source":{"inventory":"canary-left.json","inventory":"canary-left.json"},"destination":{"inventory":"canary-right.json"}}`,
			`{"version":1,"source":{"inventory":"canary-left.json","state":["canary"]},"destination":{"inventory":"canary-right.json"}}`,
			`{"version":1,"source":{"inventory":"canary-left.json","bindings":["1:aws:` + leftAccount + `:us-east-1"]},"destination":{"inventory":"canary-right.json"}}`,
			`{"version":1,"source":{"inventory":"canary-left.json","states":[""]},"destination":{"inventory":"canary-right.json"}}`,
			`canary`,
		} {
			run(t, 1, "assess", "--manifest", e.write("m.json", invalid))
		}
	})
}

// A newcomer has only the message: it must name the key, the problem and the fix.
func TestManifestDiagnostics(t *testing.T) {
	e := newEvidence(t, "2027-03-10")
	const files = `"source": {"inventory": "canary-left.json"}, "destination": {"inventory": "canary-right.json"}`
	for _, tc := range []struct{ manifest, want string }{
		{"", "file is empty"},
		{"\xef\xbb\xbf{}", "UTF-8 without a byte order mark"},
		{"\xff\xfe{\x00}\x00", "UTF-8 without a byte order mark"},
		{"{\n\"version\": 1,\n" + files + ",\n}", "line 3: invalid JSON; look for a missing or extra comma"},
		{`{"version": 1, "mapping": "C:\canary", ` + files + `}`, "line 1: invalid JSON"},
		{`{` + files + `}`, `manifest version: this command reads version 1; set "version": 1`},
		{`{"version": "1", ` + files + `}`, "manifest version: line 1: wrong type; expected the number 1 without quotes"},
		{"{\"version\": 1,\n\"canary\": 1, " + files + `}`, "manifest: line 2: unknown key; the allowed keys, in lower case, are version, source"},
		{`{"version": 1, "source": {"canary": 1}}`, "manifest source: line 1: unknown key; the allowed keys, in lower case, are inventory, states"},
		{`{"version": 1, "source": {"states": ["canary", {"canary": 1, "canary": 2}]}}`, "manifest source.states, entry 2: line 1: "},
		{`{"version": 1, "source": {"states": "canary.tfstate"}}`, `manifest source.states: line 1: wrong type; expected a list of file names, such as ["FILE"]`},
		{`{"version": 1, "source": "canary.json"}`, `manifest source: line 1: wrong type; expected an object in braces, such as {"inventory": "FILE"}`},
		{`{"version": 1, "mapping": null}`, "manifest mapping: line 1: null is not a value here; remove the key"},
		{"{\"version\": 1, " + files + ",\n\"policy\": \"canary\",\n\"policy\": \"canary\"}", "manifest policy: line 3: repeated key; keep one"},
		{`{"version": 1, "source": {"inventory": "canary-left.json"}}`, `manifest destination.inventory: required; name the file that "terraformer inventory aws" wrote`},
		{`{"version": 1, "source": {"inventory": "~/canary.json", "states": ["canary-left.tfstate", "canary-gone"]}, "destination": {"inventory": "."}}`,
			"manifest source.inventory: file not found; source.states, entry 2: file not found; destination.inventory: is a directory, not a file; paths are relative to the directory that contains the manifest, and ~"},
	} {
		if out := run(t, 1, "assess", "--manifest", e.write("m.json", tc.manifest)); !strings.Contains(out, tc.want) || strings.Contains(out, "\n") {
			t.Errorf("%s\n got %s\nwant %s", tc.manifest, out, tc.want)
		}
	}
	workspaces := object{"version": 1, "workspaces": []object{{"state": 1, "workspace": "canary", "lineage": "lineage-canary",
		"providers": []object{{"provider": awsProvider, "account": leftAccount, "region": "us-east-1"}}}}}
	e.write("canary-workspaces.json", workspaces)
	for _, tc := range []struct {
		edit func(m, source, destination object)
		want string
	}{
		{func(_, source, _ object) { source["inventory"] = "canary-left.tfstate" }, `manifest source.inventory: invalid inventory JSON; use a file written by "terraformer inventory aws", not a state`},
		{func(_, source, _ object) { source["states"] = []string{"canary-left.json"} }, `manifest source.states: state 1: expected raw version 4 state with resources; use the output of "terraform state pull"`},
		{func(_, source, _ object) { delete(source, "bindings") }, "manifest source.states: state 1: "},
		{func(_, _, destination object) { destination["bindings"] = []string{"aws:" + rightAccount} }, `manifest destination.bindings: expected unique destination.bindings NUMBER:aws:ACCOUNT:REGION matching inventory; add "N:aws:ACCOUNT:REGION" for each state`},
		{func(_, source, _ object) { source["workspaces"] = "canary-pairs.json" }, "manifest source.bindings: cannot be combined with workspaces; remove one"},
		{func(_, source, _ object) {
			delete(source, "bindings")
			source["workspaces"] = "canary-pairs.json"
		}, "manifest source.workspaces: expected version 1 source.workspaces with one workspace per state; docs/adoption.md"},
		{func(_, source, _ object) {
			delete(source, "bindings")
			source["workspaces"] = "canary-workspaces.json"
		}, "manifest source.states: state 1: state lineage does not match reviewed workspace; find out why the state was replaced"},
		{func(_, source, _ object) { source["context"] = []string{"canary-left.json"} }, "manifest context: overlapping inventory collections; no two files"},
		{func(_, _, destination object) {
			destination["context"] = []string{"canary-left.json", "canary-pairs.json"}
		}, `manifest destination.context, entry 2: invalid inventory JSON; use a file written by "terraformer inventory aws"`},
		{func(m, _, _ object) { m["mapping"] = "canary-left.json" }, `manifest mapping: invalid mapping JSON: expected a non-empty pairs list; "left" is the source`},
		{func(m, _, _ object) { m["policy"] = "canary-pairs.json" }, "manifest policy: expected version 1 policy with declarations; docs/migration-review.md"},
		{func(m, _, _ object) { m["previous"] = "canary-left.json" }, "; use a file that assess wrote with --private-report"},
	} {
		if out := run(t, 1, "assess", "--manifest", e.manifest(tc.edit)); !strings.Contains(out, tc.want) || strings.Contains(out, "destination: ") {
			t.Errorf(" got %s\nwant %s", out, tc.want)
		}
	}
	if out := run(t, 1, "assess", "--manifest", filepath.Join(e.dir, "canary-gone.json")); out != "cannot open --manifest: file not found" {
		t.Error(out)
	}
	if out := run(t, 1, "assess", "--manifest", e.manifest(nil), "--max-age", "1d"); !strings.Contains(out, "such as 24h") {
		t.Error(out)
	}
}

// A pipe can be read only once, so explaining an error must not reopen it.
func TestDiagnosticsNeverReopenAPipe(t *testing.T) {
	mkfifo, err := exec.LookPath("mkfifo")
	if err != nil {
		t.Skip("needs mkfifo")
	}
	e := newEvidence(t, "2027-03-10")
	other := snapshot(leftAccount, "2027-03-10")
	other["region"] = "us-west-2"
	other["provenance"].(object)["endpoint_region"] = "us-west-2"
	data, err := json.Marshal(other)
	if err != nil {
		t.Fatal(err)
	}
	pipe := filepath.Join(e.dir, "canary-pipe")
	if out, err := exec.Command(mkfifo, pipe).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	go func() { _ = os.WriteFile(pipe, data, 0o600) }()
	path := e.manifest(func(_, source, _ object) { source["context"] = []string{"canary-pipe", "canary-pairs.json"} })
	done := make(chan string, 1)
	go func() {
		_, out := execute(io.Discard, "assess", "--manifest", path)
		done <- out
	}()
	select {
	case out := <-done:
		if !strings.HasPrefix(out, "manifest source.context, entry 2: invalid inventory JSON; ") {
			t.Error(out)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("waits for a second reader of the pipe")
	}
}

func TestAssessRejectsInvocationFirst(t *testing.T) {
	// No evidence exists, so a diagnostic about it would mean it was opened.
	e := evidence{t, t.TempDir()}
	path := e.manifest(nil)
	for _, args := range [][]string{
		{"--fail-on", "new-blockers"},
		{"--fail-on", "blockers,unreviewed-changes"},
		{"--fail-on", "stale-evidence"},
		{"--fail-on", "canary"},
		{"--fail-on", "blockers,"},
		{"--fail-on", "blockers,blockers"},
		{"--fail-on", ""},
		{"--max-age", "0s"},
		{"--max-age", "-1h"},
		{"--as-of", "2027-03-10"},
		{"--as-of", ""},
		{"--format", "html"},
		{"--private-report", ""},
		{"canary.json"},
	} {
		if out := run(t, 1, append([]string{"assess", "--manifest", path}, args...)...); strings.Contains(out, "manifest source") {
			t.Errorf("%v read evidence before rejecting: %s", args, out)
		}
	}
	run(t, 1, "assess")
}

func TestAssessGates(t *testing.T) {
	legacy := func(account string, id string) object {
		s := snapshot(account, "2027-03-10", id)
		s["version"] = 1
		delete(s, "provenance")
		return s
	}
	rule := func(classification string) object {
		return object{"version": 1, "declarations": []object{{"side": "source", "partition": "aws", "key": leftKey,
			"classification": classification, "owner": "canary-owner", "reason": "canary-reason", "expires": "2027-03-10", "reference": "canary-ticket"}}}
	}
	withPolicy := func(m, _, _ object) { m["policy"] = "canary-policy.json" }
	noStates := func(_, source, _ object) { delete(source, "states"); delete(source, "bindings") }
	denied := func(e evidence) {
		s := snapshot(rightAccount, "2027-03-10")
		s["collections"].([]object)[0]["status"] = "denied"
		e.write("canary-right.json", s)
	}
	drift := func(e evidence) {
		s := snapshot(rightAccount, "2027-03-10", rightVPC)
		s["collections"].([]object)[0]["resources"].([]object)[0]["config"] = object{"cidr": "10.99.1.0/24", "tenancy": "default", "secondary_cidrs": "(not set)"}
		e.write("canary-right.json", s)
	}
	unowned := func(e evidence) { e.write("canary-right.tfstate", state("right")) }
	for _, tc := range []struct {
		gate, name string
		change     func(evidence)
		edit       func(m, source, destination object)
		result     string
	}{
		{"blockers", "aligned", nil, nil, "pass"},
		{"blockers", "no state", nil, noStates, "fail"},
		{"blockers", "decision", func(e evidence) { e.write("canary-policy.json", rule("retained")) }, withPolicy, "pass"},
		{"new-blockers", "new decision", func(e evidence) { e.write("canary-policy.json", rule("retained")) }, func(m, source, destination object) {
			withPolicy(m, source, destination)
			previous(m, source, destination)
		}, "pass"},
		{"blockers", "empty scans", func(e evidence) {
			e.write("canary-left.json", snapshot(leftAccount, "2027-03-10"))
			e.write("canary-right.json", snapshot(rightAccount, "2027-03-10"))
			e.write("canary-left.tfstate", state("left"))
			unowned(e)
		}, func(m, _, _ object) { delete(m, "mapping") }, "not_evaluable"},
		{"ownership-conflicts", "aligned", nil, nil, "pass"},
		{"ownership-conflicts", "two owners", func(e evidence) { e.write("canary-second.tfstate", state("second", leftVPC)) }, func(_, source, _ object) {
			source["states"] = []string{"canary-left.tfstate", "canary-second.tfstate"}
			source["bindings"] = []string{"1:aws:" + leftAccount + ":us-east-1", "2:aws:" + leftAccount + ":us-east-1"}
		}, "fail"},
		{"ownership-conflicts", "state only", func(e evidence) { e.write("canary-left.tfstate", state("left", leftVPC, "vpc-33333333")) }, nil, "fail"},
		{"ownership-conflicts", "no state", nil, noStates, "not_evaluable"},
		{"incomplete-evidence", "aligned", nil, nil, "pass"},
		{"incomplete-evidence", "drift only", drift, nil, "pass"},
		{"incomplete-evidence", "denied", denied, nil, "fail"},
		{"drift", "aligned", nil, nil, "pass"},
		{"drift", "changed", drift, nil, "fail"},
		{"drift", "denied", denied, nil, "not_evaluable"},
		{"stale-evidence", "recent", nil, nil, "pass"},
		{"stale-evidence", "old", func(e evidence) { e.write("canary-left.json", snapshot(leftAccount, "2027-03-08", leftVPC)) }, nil, "fail"},
		{"stale-evidence", "future", func(e evidence) { e.write("canary-left.json", snapshot(leftAccount, "2027-03-11", leftVPC)) }, nil, "fail"},
		{"stale-evidence", "version 1", func(e evidence) { e.write("canary-left.json", legacy(leftAccount, leftVPC)) }, nil, "not_evaluable"},
		{"new-blockers", "unchanged", nil, previous, "pass"},
		{"new-blockers", "lost owner", unowned, previous, "fail"},
		{"new-blockers", "same scan", func(e evidence) { e.write("canary-left.json", snapshot(leftAccount, "2027-03-09", leftVPC)) }, previous, "not_evaluable"},
		{"unreviewed-changes", "unchanged", nil, previous, "pass"},
		{"unreviewed-changes", "drift", drift, previous, "fail"},
		{"unreviewed-changes", "same scan", func(e evidence) { e.write("canary-left.json", snapshot(leftAccount, "2027-03-09", leftVPC)) }, previous, "not_evaluable"},
	} {
		t.Run(tc.gate+" "+tc.name, func(t *testing.T) {
			e := newEvidence(t, "2027-03-10")
			run(t, 0, "assess", "--manifest", newEvidence(t, "2027-03-09").manifest(nil), "--private-report", filepath.Join(e.dir, "canary-previous.json"))
			if tc.change != nil {
				tc.change(e)
			}
			want := 7
			if tc.result == "pass" {
				want = 0
			}
			v := assess(t, want, e.manifest(tc.edit), "--max-age", "24h", "--fail-on", tc.gate)
			if len(v.Gates) != 1 || v.Gates[0].Result != tc.result || (v.Gates[0].Count > 0) != (tc.result == "fail") {
				t.Fatalf("got %+v, want %s", v, tc.result)
			}
		})
	}
	t.Run("repeated flag keeps every gate", func(t *testing.T) {
		v := assess(t, 7, newEvidence(t, "2027-03-10").manifest(noStates), "--fail-on", "blockers", "--fail-on", "drift")
		if len(v.Gates) != 2 || v.Gates[0].Name != "blockers" || v.Gates[1].Result != "pass" {
			t.Fatalf("%+v", v.Gates)
		}
	})
	t.Run("decision expiry follows as-of", func(t *testing.T) {
		e := newEvidence(t, "2027-03-10")
		e.write("canary-policy.json", rule("deferred"))
		path := e.manifest(withPolicy)
		if v := assess(t, 0, path); v.Decisions[0].Classification != "deferred" || v.Decisions[0].Status != "active" {
			t.Fatalf("%+v", v.Decisions)
		}
		if v := assess(t, 0, path, "--as-of", "2027-03-11T00:00:00Z"); v.Decisions[0].Status != "expired" {
			t.Fatalf("%+v", v.Decisions)
		}
	})
}

func decision(key string) object {
	return object{"side": "source", "partition": "aws", "key": key, "classification": "retained",
		"owner": "canary-owner", "reason": "canary-reason", "expires": "2027-03-10"}
}

func resources(s object) []object {
	return s["collections"].([]object)[0]["resources"].([]object)
}

func (v verdict) blocked(side string, node int, reason string) bool {
	return slices.ContainsFunc(v.Blockers.Items, func(i struct {
		Side    string
		Node    int
		Reasons []string
	}) bool {
		return i.Side == side && i.Node == node && slices.Contains(i.Reasons, reason)
	})
}

// Decisions never hide a finding, and only an active one needs no more work.
func TestAssessDecisions(t *testing.T) {
	changed := func(rules ...object) func(evidence) {
		return func(e evidence) { e.write("canary-policy.json", object{"version": 1, "declarations": rules}) }
	}
	edited := func(key, value string) object {
		d := decision(leftKey)
		d[key] = value
		return d
	}
	statuses := []struct {
		name, readiness string
		write           func(evidence)
	}{
		{"active", "review", changed(decision(leftKey))},
		{"expired", "blocked", changed(edited("expires", "2027-03-09"))},
		{"ambiguous", "blocked", changed(decision(leftKey), edited("classification", "excluded"))},
		{"unmatched", "incomplete", changed(edited("key", strings.Replace(leftKey, leftVPC, "vpc-99999999", 1)))},
		{"unverified", "incomplete", changed(edited("partition", "aws-cn"))},
	}
	second := func(_, source, _ object) {
		source["states"] = []string{"canary-left.tfstate", "canary-second.tfstate"}
		source["bindings"] = []string{"1:aws:" + leftAccount + ":us-east-1", "2:aws:" + leftAccount + ":us-east-1"}
	}
	classes := []struct {
		name, readiness string
		side            string
		node            int
		reason          string
		change          func(evidence)
		edit            func(m, source, destination object)
	}{
		{name: "nothing else", readiness: "review"},
		{"ownership conflict", "blocked", "source", 1, "duplicate_ownership", func(e evidence) { e.write("canary-second.tfstate", state("second", leftVPC)) }, second},
		{"no owner", "blocked", "source", 1, "review_ownership", func(e evidence) { e.write("canary-left.tfstate", state("left")) }, nil},
		{"taint", "blocked", "source", 1, "manual_migration", func(e evidence) {
			s := state("left", leftVPC)
			s["resources"].([]object)[0]["instances"].([]object)[0]["status"] = "tainted"
			e.write("canary-left.tfstate", s)
		}, nil},
		{"drift", "blocked", "source", 1, "configuration_drift", func(e evidence) {
			s := snapshot(leftAccount, "2027-03-10", leftVPC)
			resources(s)[0]["config"] = object{"cidr": "10.99.1.0/24", "tenancy": "default", "secondary_cidrs": "(not set)"}
			e.write("canary-left.json", s)
		}, nil},
		{"state only", "blocked", "source", 0, "state_only", func(e evidence) { e.write("canary-left.tfstate", state("left", leftVPC, "vpc-33333333")) }, nil},
		{"problem elsewhere", "blocked", "destination", 1, "review_ownership", func(e evidence) { e.write("canary-right.tfstate", state("right")) }, nil},
		{"missing dependency", "incomplete", "source", 1, "missing_dependency", func(e evidence) {
			s := snapshot(leftAccount, "2027-03-10", leftVPC)
			resources(s)[0]["links"] = []object{{"type": "aws_vpc", "id": "vpc-88888888", "relation": "peer"}}
			e.write("canary-left.json", s)
		}, nil},
		{"state not supplied", "incomplete", "destination", 1, "state_not_supplied", nil, func(_, _, destination object) {
			delete(destination, "states")
			delete(destination, "bindings")
		}},
	}
	rank := map[string]int{"review": 0, "blocked": 1, "incomplete": 2}
	for _, status := range statuses {
		for _, class := range classes {
			t.Run(status.name+" with "+class.name, func(t *testing.T) {
				e := newEvidence(t, "2027-03-10")
				status.write(e)
				if class.change != nil {
					class.change(e)
				}
				path := e.manifest(func(m, source, destination object) {
					m["policy"] = "canary-policy.json"
					if class.edit != nil {
						class.edit(m, source, destination)
					}
				})
				want := status.readiness
				if rank[class.readiness] > rank[want] {
					want = class.readiness
				}
				code := 7
				if want == "review" {
					code = 0
				}
				v := assess(t, code, path, "--fail-on", "blockers")
				if v.Readiness != want || len(v.Decisions) == 0 || v.Decisions[0].Status != status.name {
					t.Fatalf("want %s: %+v", want, v)
				}
				if class.reason != "" && !v.blocked(class.side, class.node, class.reason) {
					t.Errorf("hid %s: %+v", class.reason, v.Blockers)
				}
				if got := v.blocked("source", 1, "policy_"+status.name); got != (status.name == "expired" || status.name == "ambiguous" || status.name == "unverified") {
					t.Errorf("decision listed as blocker: %v", got)
				}
				counted := false
				for _, c := range v.Counts {
					counted = counted || c.Side == "source" && c.Reason == "policy_"+status.name
				}
				if counted != (status.name != "unmatched") {
					t.Errorf("decision counted: %v", counted)
				}
			})
		}
	}
}

func TestAssessDecisionDependents(t *testing.T) {
	const leftUser, rightUser = "vpc-33333333", "vpc-44444444"
	for _, tc := range []struct {
		name      string
		states    []string
		readiness string
	}{
		{"decided prerequisite", []string{"canary-left.tfstate"}, "review"},
		{"blocked prerequisite", []string{"canary-left.tfstate", "canary-second.tfstate"}, "blocked"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newEvidence(t, "2027-03-10")
			for _, side := range []struct{ name, account, vpc, user string }{
				{"left", leftAccount, leftVPC, leftUser}, {"right", rightAccount, rightVPC, rightUser},
			} {
				s := snapshot(side.account, "2027-03-10", side.vpc, side.user)
				resources(s)[1]["links"] = []object{{"type": "aws_vpc", "id": side.vpc, "relation": "peer"}}
				e.write("canary-"+side.name+".json", s)
				e.write("canary-"+side.name+".tfstate", state(side.name, side.vpc, side.user))
			}
			e.write("canary-second.tfstate", state("second", leftVPC))
			e.write("canary-pairs.json", pairs(leftVPC, rightVPC, leftUser, rightUser))
			e.write("canary-policy.json", object{"version": 1, "declarations": []object{decision(leftKey)}})
			v := assess(t, 0, e.manifest(func(m, source, _ object) {
				m["policy"] = "canary-policy.json"
				source["states"] = tc.states
				source["bindings"] = []string{"1:aws:" + leftAccount + ":us-east-1", "2:aws:" + leftAccount + ":us-east-1"}[:len(tc.states)]
			}))
			blocked := tc.readiness == "blocked"
			if v.Readiness != tc.readiness || v.blocked("source", 1, "duplicate_ownership") != blocked || v.blocked("source", 2, "blocked_dependency") != blocked || !blocked && len(v.Blockers.Items) != 0 {
				t.Fatalf("%+v", v)
			}
		})
	}
}

func TestAssessFreshness(t *testing.T) {
	e := newEvidence(t, "2027-03-10")
	context := snapshot(leftAccount, "2027-03-11")
	context["region"] = "us-west-2"
	context["provenance"].(object)["endpoint_region"] = "us-west-2"
	e.write("canary-context.json", context)
	legacy := snapshot(rightAccount, "2027-03-10", rightVPC)
	legacy["version"] = 1
	delete(legacy, "provenance")
	e.write("canary-right.json", legacy)
	path := e.manifest(func(_, source, _ object) { source["context"] = []string{"canary-context.json"} })
	// Without --max-age, only the future context counts against readiness.
	if v := assess(t, 0, path); len(v.Evidence.Freshness) != 0 || v.Readiness != "incomplete" {
		t.Fatalf("%+v", v)
	}
	if v := assess(t, 0, path, "--as-of", "2027-04-01T00:00:00Z"); len(v.Evidence.Freshness) != 0 || v.Readiness != "review" || len(v.Limits) != 0 {
		t.Fatalf("evaluated age without --max-age: %+v", v)
	}
	// However generous the limit, neither missing nor future times are fresh.
	v := assess(t, 0, path, "--max-age", "1000000h")
	got := map[string]string{}
	for _, f := range v.Evidence.Freshness {
		got[f.Side+" "+f.Role] = f.Status
	}
	if got["source inventory"] != "fresh" || got["source context"] != "contradictory" || got["destination inventory"] != "unverified" || v.Readiness != "incomplete" {
		t.Fatalf("%+v", v)
	}
	// The limit itself is inclusive: collection completed at 10:05.
	path = newEvidence(t, "2027-03-10").manifest(nil)
	for age, status := range map[string]string{"1h55m": "fresh", "1h54m59s": "stale"} {
		if v := assess(t, 0, path, "--max-age", age); v.Evidence.Freshness[0].Status != status {
			t.Errorf("%s: %+v", age, v.Evidence.Freshness)
		}
	}
}

// An explanation must appear exactly when its cause does.
func TestAssessExplanations(t *testing.T) {
	declare := func(edit func(object)) func(evidence) {
		return func(e evidence) {
			d := decision(leftKey)
			edit(d)
			e.write("canary-policy.json", object{"version": 1, "declarations": []object{d}})
		}
	}
	expires := func(day string) func(evidence) { return declare(func(d object) { d["expires"] = day }) }
	policy := func(m, _, _ object) { m["policy"] = "canary-policy.json" }
	for _, tc := range []struct {
		name  string
		edit  func(m, source, destination object)
		write func(evidence)
		args  []string
		want  string
	}{
		{"nothing to explain", nil, nil, []string{"--max-age", "24h"}, ""},
		{"no age limit", nil, nil, nil, "age_not_checked[]"},
		{"no state", func(_, source, _ object) { delete(source, "states"); delete(source, "bindings") }, nil, []string{"--max-age", "24h"}, "state_not_supplied[source]"},
		{"no mapping", func(m, _, _ object) { delete(m, "mapping") }, nil, []string{"--max-age", "24h"}, "mapping_not_supplied[]"},
		{"old scans", nil, nil, []string{"--max-age", "1h"}, "stale[source destination]"},
		{"future scan", nil, func(e evidence) { e.write("canary-right.json", snapshot(rightAccount, "2027-03-11", rightVPC)) }, nil, "contradictory[destination] age_not_checked[]"},
		{"partial scan", nil, func(e evidence) {
			s := snapshot(leftAccount, "2027-03-10", leftVPC)
			s["collections"].([]object)[0]["status"] = "incomplete"
			e.write("canary-left.json", s)
		}, []string{"--max-age", "24h"}, "insufficient_discovery[source destination]"},
		{"no expiry", policy, declare(func(d object) { delete(d, "expires") }), []string{"--max-age", "24h"}, ""},
		{"lapses later", policy, expires("2027-03-24"), []string{"--max-age", "24h"}, ""},
		{"lapses soon", policy, expires("2027-03-23"), []string{"--max-age", "24h"}, "policy_expires_soon[source]"},
		{"lapses tonight", policy, expires("2027-03-10"), []string{"--max-age", "24h"}, "policy_expires_soon[source]"},
		{"lapsed", policy, expires("2027-03-09"), []string{"--max-age", "24h"}, "policy_expired[source]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newEvidence(t, "2027-03-10")
			if tc.write != nil {
				tc.write(e)
			}
			args := append([]string{"assess", "--as-of", asOf, "--manifest", e.manifest(tc.edit)}, tc.args...)
			var r assurance.Report
			if err := json.Unmarshal([]byte(run(t, 0, args...)), &r); err != nil {
				t.Fatal(err)
			}
			text := run(t, 0, append(args, "--format", "markdown")...)
			var got []string
			for _, x := range r.Explanations {
				got = append(got, fmt.Sprint(x.Code, x.Sides))
				if !strings.Contains(text, x.Code+". "+x.Meaning+" "+x.Action+"\n") {
					t.Errorf("Markdown does not explain %s: %s", x.Code, text)
				}
			}
			if strings.Join(got, " ") != tc.want {
				t.Errorf("got %v, want %s", got, tc.want)
			}
			soon := strings.HasPrefix(tc.want, "policy_expires_soon")
			if strings.Contains(text, "expires within 14 days\n") != soon || strings.Contains(tc.name, "laps") && r.Decisions[0].ExpiresSoon != soon {
				t.Errorf("%+v\n%s", r.Decisions, text)
			}
			// The notice changes no outcome.
			if soon && r.Readiness != "review" {
				t.Errorf("readiness %s", r.Readiness)
			}
		})
	}
}

// An expiry date steers the notice, but no encoded review may carry it.
func TestDecisionExpiryIsNotEncoded(t *testing.T) {
	const expires = "2027-03-20"
	e := newEvidence(t, "2027-03-10")
	d := decision(leftKey)
	d["expires"] = expires
	e.write("canary-policy.json", object{"version": 1, "declarations": []object{d}})
	manifest, _, err := readManifest(e.manifest(func(m, _, _ object) { m["policy"] = "canary-policy.json" }))
	if err != nil {
		t.Fatal(err)
	}
	now, err := time.Parse(time.RFC3339, asOf)
	if err != nil {
		t.Fatal(err)
	}
	in, err := manifest.review(now, false)
	if err != nil {
		t.Fatal(err)
	}
	encode := func(format string) string {
		var out bytes.Buffer
		if err := in.Current.Render(&out, format); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	with := []string{encode("json"), encode("markdown")}
	if in.Current.Decisions[0].Expires != expires {
		t.Fatalf("%+v", in.Current.Decisions)
	}
	in.Current.Decisions[0].Expires = ""
	for i, format := range []string{"json", "markdown"} {
		if encode(format) != with[i] || strings.Contains(with[i], expires) {
			t.Errorf("%s review depends on the expiry: %s", format, with[i])
		}
	}
	// The private file has the same fields as in v0.20.0.
	var review struct{ Decisions []map[string]any }
	if err := json.Unmarshal([]byte(with[0]), &review); err != nil {
		t.Fatal(err)
	}
	if got := slices.Sorted(maps.Keys(review.Decisions[0])); !slices.Equal(got, []string{"classification", "fingerprint", "node", "side", "status"}) {
		t.Errorf("fields %v", got)
	}
}

type brokenOutput struct{}

func (brokenOutput) Write([]byte) (int, error) {
	return 0, errors.New("canary: closed output")
}

func TestAssessPrivateDiagnostics(t *testing.T) {
	e := newEvidence(t, "2027-03-10")
	private := filepath.Join(e.dir, "canary-private.json")
	path := e.manifest(previous)
	for _, tc := range []struct{ input, want string }{
		{`{"version":2,"nodes":[`, "truncated"},
		{`{"canary":1}`, "--show-identities"},
		{`{"version":!}`, "invalid JSON"},
	} {
		e.write("canary-previous.json", tc.input)
		out := run(t, 1, "assess", "--manifest", path, "--private-report", private)
		if !strings.Contains(out, "manifest previous") || !strings.Contains(out, tc.want) || strings.Contains(out, "--snapshot-version") {
			t.Errorf("previous %q: %s", tc.input, out)
		}
	}
	for _, format := range []string{"json", "markdown"} {
		code, diagnostic := execute(brokenOutput{}, "assess", "--manifest", e.manifest(nil), "--format", format, "--private-report", private)
		if code != 1 || !strings.Contains(diagnostic, "verdict") || strings.Contains(diagnostic, "canary") {
			t.Errorf("failed stdout: exit %d, %s", code, diagnostic)
		}
	}
	if _, err := os.Lstat(private); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("failed assessment left a private file")
	}
}

func TestPrivateReviewSerialization(t *testing.T) {
	// A timestamp outside RFC 3339 fails while encoding, before valid JSON exists.
	report := migration.Report{Observation: &migration.Observation{Account: leftAccount, Completed: time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC)}}
	if _, err := prepare(report, true); err == nil || !strings.Contains(err.Error(), "serialize") || strings.Contains(err.Error(), leftAccount) {
		t.Fatalf("serialization failure: %v", err)
	}
}

func TestPrivateReviewEarlyRejection(t *testing.T) {
	// The decoder rejects a third level while the encoder still has work.
	// Cancellation must neither block the writer nor mask the original error.
	r := migration.Report{
		Destination: &migration.Report{Destination: &migration.Report{}},
		Reasons:     []string{strings.Repeat("canary", 16384)},
	}
	if _, err := prepare(r, true); err == nil || !strings.Contains(err.Error(), "two-sided") || strings.Contains(err.Error(), "canary") {
		t.Fatalf("early rejection: %v", err)
	}
}

func TestAssessPreviousReview(t *testing.T) {
	e := newEvidence(t, "2027-03-10")
	path := e.manifest(previous)
	for _, invalid := range []any{"canary", object{"version": 2}} {
		e.write("canary-previous.json", invalid)
		if out := run(t, 1, "assess", "--manifest", path); !strings.Contains(out, "manifest previous") {
			t.Error(out)
		}
	}
	// A review of other accounts is not a baseline for this one.
	other := newEvidence(t, "2027-03-09")
	other.write("canary-left.json", snapshot("333333333333", "2027-03-09", leftVPC))
	other.write("canary-pairs.json", strings.Replace(mustJSON(t, pairs(leftVPC, rightVPC)), leftAccount, "333333333333", 1))
	if err := os.Remove(filepath.Join(e.dir, "canary-previous.json")); err != nil {
		t.Fatal(err)
	}
	run(t, 0, "assess", "--private-report", filepath.Join(e.dir, "canary-previous.json"), "--manifest", other.manifest(func(_, source, _ object) {
		source["bindings"] = []string{"1:aws:333333333333:us-east-1"}
	}))
	if out := run(t, 1, "assess", "--manifest", path); !strings.Contains(out, "scopes changed") {
		t.Error(out)
	}
}

func mustJSON(t *testing.T, value any) string {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestAssessDeterministic(t *testing.T) {
	const second, third = "vpc-33333333", "vpc-44444444"
	render := func(reverse bool, format string) string {
		e := newEvidence(t, "2027-03-10")
		left, right := []string{leftVPC, second}, []string{rightVPC, third}
		order := []string{leftVPC, rightVPC, second, third}
		states := []string{"canary-left.tfstate", "canary-second.tfstate"}
		rules := []object{}
		for _, class := range []string{"retained", "excluded"} {
			rules = append(rules, object{"side": "source", "partition": "aws", "key": leftKey, "classification": class, "owner": "canary", "reason": "canary"})
		}
		if reverse {
			slices.Reverse(left)
			slices.Reverse(right)
			slices.Reverse(states)
			slices.Reverse(rules)
			order = []string{second, third, leftVPC, rightVPC}
		}
		e.write("canary-left.json", snapshot(leftAccount, "2027-03-10", left...))
		e.write("canary-right.json", snapshot(rightAccount, "2027-03-10", right...))
		e.write("canary-second.tfstate", state("second", leftVPC, second))
		e.write("canary-pairs.json", pairs(order...))
		e.write("canary-policy.json", object{"version": 1, "declarations": rules})
		return run(t, 0, "assess", "--as-of", asOf, "--max-age", "1h", "--format", format, "--manifest", e.manifest(func(m, source, _ object) {
			m["policy"] = "canary-policy.json"
			source["states"] = states
			source["bindings"] = []string{"1:aws:" + leftAccount + ":us-east-1", "2:aws:" + leftAccount + ":us-east-1"}
		}))
	}
	for _, format := range []string{"json", "markdown"} {
		if a, b := render(false, format), render(true, format); a != b {
			t.Errorf("output depends on input order:\n%s\n%s", a, b)
		}
	}
}

type shortWriter struct{}

func (shortWriter) Write(p []byte) (int, error) { return len(p) / 2, nil }

type closedWriter struct{}

func (closedWriter) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

func TestAssessPrivateReport(t *testing.T) {
	e := newEvidence(t, "2027-03-10")
	path := e.manifest(nil)
	private := filepath.Join(e.dir, "canary-private.json")
	args := []string{"assess", "--manifest", path, "--private-report", private}
	absent := func(t *testing.T) {
		t.Helper()
		if _, err := os.Lstat(private); !errors.Is(err, fs.ErrNotExist) {
			t.Fatal("private report left behind")
		}
	}
	t.Run("failed output", func(t *testing.T) {
		for _, format := range []string{"json", "markdown"} {
			for _, out := range []io.Writer{shortWriter{}, closedWriter{}} {
				if code, diagnostic := execute(out, append(args, "--format", format, "--fail-on", "blockers")...); code != 1 || diagnostic == "" {
					t.Fatalf("%T: exit %d %s", out, code, diagnostic)
				}
				absent(t)
			}
		}
	})
	t.Run("failed review", func(t *testing.T) {
		run(t, 1, "assess", "--private-report", private, "--manifest", e.manifest(func(m, _, _ object) { m["policy"] = "canary-absent.json" }))
		absent(t)
		e.manifest(nil)
	})
	t.Run("closed pipe", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("no SIGPIPE")
		}
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		r.Close()
		child := exec.Command(os.Args[0], "-test.run=^TestAssessChild$") //nolint:gosec // reruns this test binary
		child.Env = append(os.Environ(), "ASSESS_CHILD="+strings.Join(args, "\n"))
		child.Stdout = w
		err = child.Run()
		w.Close()
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 1 {
			t.Fatalf("closed pipe: %v", err)
		}
		absent(t)
	})
	t.Run("exclusive and restricted", func(t *testing.T) {
		// A failing gate still leaves evidence for the next run.
		e.write("canary-right.tfstate", state("right"))
		redacted := run(t, 7, append(args, "--fail-on", "blockers")...)
		info, err := os.Stat(private)
		if err != nil {
			t.Fatal(err)
		}
		if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
			t.Fatalf("mode %v", info.Mode())
		}
		data, err := os.ReadFile(private)
		if err != nil || !bytes.Contains(data, []byte(leftKey)) || strings.Contains(redacted, string(data)) {
			t.Fatalf("%v %s", err, data)
		}
		run(t, 1, args...)
		if again, err := os.ReadFile(private); err != nil || !bytes.Equal(again, data) {
			t.Fatal("existing private report changed")
		}
		var reviewed bytes.Buffer
		if code, diagnostic := execute(&reviewed, "migration-review", "--source", filepath.Join(e.dir, "canary-left.json"), "--destination", filepath.Join(e.dir, "canary-right.json"),
			"--mapping", filepath.Join(e.dir, "canary-pairs.json"), "--state", filepath.Join(e.dir, "canary-left.tfstate"), "--bind", "1:aws:"+leftAccount+":us-east-1",
			"--destination-state", filepath.Join(e.dir, "canary-right.tfstate"), "--destination-bind", "1:aws:"+rightAccount+":us-east-1", "--show-identities"); code != 0 || !bytes.Equal(reviewed.Bytes(), data) {
			t.Fatalf("differs from migration-review: %d %s", code, diagnostic)
		}
		if code, diagnostic := execute(io.Discard, "migration-diff", "--before", private, "--after", private, "--detailed-exitcode"); code != 3 || diagnostic != "" {
			t.Fatalf("migration-diff: exit %d %s", code, diagnostic)
		}
	})
	t.Run("dangling link", func(t *testing.T) {
		link := filepath.Join(e.dir, "canary-link.json")
		target := filepath.Join(e.dir, "canary-target.json")
		if err := os.Symlink(target, link); err != nil {
			t.Skip(err)
		}
		run(t, 1, "assess", "--manifest", path, "--private-report", link)
		if _, err := os.Lstat(target); err == nil {
			t.Fatal("wrote through a link")
		}
		if _, err := os.Lstat(link); err != nil {
			t.Fatal("removed a file it did not create")
		}
	})
}

type failingFile struct {
	*os.File
	failure string
}

func (f failingFile) Write(p []byte) (int, error) {
	if f.failure == "write" {
		n, _ := f.File.Write(p[:len(p)/2])
		return n, errors.New("canary: disk full")
	}
	return f.File.Write(p)
}

func (f failingFile) Sync() error {
	if f.failure == "sync" {
		return errors.New("canary: not durable")
	}
	return f.File.Sync()
}

func (f failingFile) Close() error {
	err := f.File.Close()
	if f.failure == "close" {
		return errors.New("canary: close")
	}
	return err
}

func TestPrivateReportFailures(t *testing.T) {
	path := filepath.Join(t.TempDir(), "canary-private.json")
	save := func(w io.Writer) error {
		_, err := io.WriteString(w, "canary")
		return err
	}
	gone := func(t *testing.T) {
		t.Helper()
		if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
			t.Fatal("private report left behind")
		}
	}
	for _, failure := range []string{"write", "sync", "close"} {
		t.Run(failure, func(t *testing.T) {
			create := func(path string) (privateFile, error) {
				f, err := createPrivate(path)
				if err != nil {
					return nil, err
				}
				return failingFile{f.(*os.File), failure}, nil
			}
			err := withPrivate(t.Context(), path, save, create, func(context.Context) error {
				t.Error("printed a verdict without its private report")
				return nil
			})
			if err == nil || strings.Contains(err.Error(), "canary") {
				t.Fatalf("got %v", err)
			}
			gone(t)
		})
	}
	for _, sig := range []os.Signal{os.Interrupt, syscall.SIGTERM, syscall.SIGHUP} {
		t.Run(sig.String(), func(t *testing.T) {
			if runtime.GOOS == "windows" {
				t.Skip("cannot signal itself")
			}
			if signal.Ignored(sig) {
				t.Skip("ignored by the parent process")
			}
			err := withPrivate(t.Context(), path, save, createPrivate, func(ctx context.Context) error {
				if _, err := os.Lstat(path); err != nil {
					t.Error(err)
				}
				self, err := os.FindProcess(os.Getpid())
				if err != nil {
					return err
				}
				if err := self.Signal(sig); err != nil {
					return err
				}
				// Output still succeeds after the signal has been seen.
				<-ctx.Done()
				return nil
			})
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("got %v", err)
			}
			gone(t)
		})
	}
	t.Run("nohup", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("cannot signal itself")
		}
		if !signal.Ignored(syscall.SIGHUP) {
			signal.Ignore(syscall.SIGHUP)
			defer signal.Reset(syscall.SIGHUP)
		}
		err := withPrivate(t.Context(), path, save, createPrivate, func(ctx context.Context) error {
			self, err := os.FindProcess(os.Getpid())
			if err != nil {
				return err
			}
			if err := self.Signal(syscall.SIGHUP); err != nil {
				return err
			}
			select {
			case <-ctx.Done():
			case <-time.After(100 * time.Millisecond):
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := os.Lstat(path); err != nil {
			t.Fatal(err)
		}
	})
}

// TestAssessChild gives the closed pipe test a real standard output.
func TestAssessChild(_ *testing.T) {
	args := os.Getenv("ASSESS_CHILD")
	if args == "" {
		return
	}
	code, diagnostic := execute(os.Stdout, strings.Split(args, "\n")...)
	fmt.Fprint(os.Stderr, diagnostic)
	os.Exit(code)
}

func TestAssessGlobalWithoutPartition(t *testing.T) {
	e := newEvidence(t, "2027-03-10")
	role := func(account string) object {
		return object{"version": 1, "provider": "aws", "account": account, "region": "global",
			"collections": []object{{"type": "aws_iam_role", "status": "complete", "resources": []object{{"id": "canary-role", "ownership": "account"}}}}}
	}
	e.write("canary-left.json", role(leftAccount))
	e.write("canary-right.json", role(rightAccount))
	global := func(m, source, destination object) {
		delete(m, "mapping")
		for _, side := range []object{source, destination} {
			delete(side, "states")
			delete(side, "bindings")
		}
	}
	path := e.manifest(global)
	if v := assess(t, 0, path); v.Readiness != "incomplete" {
		t.Fatalf("%+v", v)
	}
	private := filepath.Join(e.dir, "canary-private.json")
	e.write("canary-previous.json", "{}")
	save := run(t, 1, "assess", "--manifest", path, "--private-report", private)
	compare := run(t, 1, "assess", "--manifest", e.manifest(func(m, source, destination object) {
		global(m, source, destination)
		previous(m, source, destination)
	}))
	for _, out := range []string{save, compare} {
		if !strings.Contains(out, "partition") || !strings.Contains(out, "--snapshot-version 2") {
			t.Errorf("missing rescan guidance: %s", out)
		}
	}
	if _, err := os.Lstat(private); err == nil {
		t.Fatal("kept a report that migration-diff rejects")
	}
}
