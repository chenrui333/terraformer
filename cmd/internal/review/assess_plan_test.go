// SPDX-License-Identifier: Apache-2.0

package review

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/internal/assurance"
	"github.com/chenrui333/terraformer/internal/migration"
)

// newMove describes a move in which one of two resources has a new owner.
// An address outside the inventories depends on each side.
func newMove(t *testing.T, day string) evidence {
	e := newEvidence(t, day)
	e.write("canary-left.json", snapshot(leftAccount, day, leftVPC, "vpc-33333333"))
	e.write("canary-left.tfstate", state("left", leftVPC, "vpc-33333333"))
	return e
}

func plan(t *testing.T, args ...string) planned {
	t.Helper()
	return decodeReport(t, run(t, 0, append([]string{"assess", "--resources", "--as-of", asOf, "--manifest"}, args...)...))
}

func TestFinishedGroupsAreCounted(t *testing.T) {
	path := newMove(t, "2027-03-10").manifest(nil)
	args := []string{"assess", "--as-of", asOf, "--manifest", path}
	if p := decodeReport(t, run(t, 0, args...)).Plan; len(p.Groups) != 1 || p.Groups[0].Remaining != 1 || p.Finished != 1 {
		t.Errorf("%+v, %d finished", p.Groups, p.Finished)
	}
	if p := decodeReport(t, run(t, 0, append(args, "--resources")...)).Plan; len(p.Groups) != 2 || p.Finished != 1 {
		t.Errorf("--resources: %+v, %d finished", p.Groups, p.Finished)
	}
	if text := run(t, 0, append(args, "--format", "markdown")...); !strings.Contains(text, "2 groups, of which 1 still have something to move.") {
		t.Error(text)
	}
}

func TestResourceRowsAreOptional(t *testing.T) {
	path := newMove(t, "2027-03-10").manifest(nil)
	args := []string{"assess", "--as-of", asOf, "--manifest", path}
	if out := run(t, 0, args...); strings.Contains(out, `"resources":[`) || !strings.Contains(out, `"plan":{`) {
		t.Errorf("rows by default: %s", out)
	}
	if out := run(t, 0, append(args, "--resources")...); !strings.Contains(out, `"resources":[{"node":1,`) {
		t.Errorf("no rows: %s", out)
	}
	for _, format := range []string{"markdown", "html"} {
		if out := run(t, 1, append(args, "--resources", "--format", format)...); !strings.Contains(out, "--resources requires --format json") {
			t.Error(out)
		}
	}
}

func TestPlanAnswersTheReviewer(t *testing.T) {
	old, now := newMove(t, "2027-03-09"), newMove(t, "2027-03-10")
	old.write("canary-right.tfstate", state("right"))
	private := filepath.Join(now.dir, "canary-previous.json")
	before := plan(t, old.manifest(nil), "--private-report", private)
	if before.Plan.Before != nil || before.Plan.Ownership != nil {
		t.Errorf("compared with nothing: %+v", before.Plan)
	}
	d := decision("aws/" + leftAccount + "/us-east-1/aws_vpc/vpc-33333333")
	d["expires"] = "2027-03-20"
	now.write("canary-policy.json", object{"version": 1, "declarations": []object{d}})
	path := now.manifest(func(m, a, b object) {
		previous(m, a, b)
		m["policy"] = "canary-policy.json"
	})
	r := plan(t, path)
	p := &r.Plan
	if p.Before.DestinationOwned != 0 || p.Before.Remaining != 2 || p.Now.DestinationOwned != 1 || p.Now.SourceManaged != 2 || p.Now.Resources != 2 {
		t.Errorf("before %+v, now %+v", p.Before, p.Now)
	}
	if len(*p.Ownership) != 1 || (*p.Ownership)[0].Before != "none" || (*p.Ownership)[0].After != "destination" {
		t.Errorf("%+v", *p.Ownership)
	}
	text := run(t, 0, "assess", "--as-of", asOf, "--manifest", path, "--format", "markdown")
	for _, line := range []string{
		"| What does the source still manage? | 2 of 2 resources |",
		"| What already has a destination owner? | 1 of 2 resources |",
		"| Which decisions expire soon? | 1 within 14 days; 0 already expired |",
		"; 1 ownership change |",
		"| With a destination owner | 0 | 1 | +1 |",
		"## Ownership changes\n\n- destination node 1 aws_vpc: none to destination\n",
	} {
		if !strings.Contains(text, line) {
			t.Errorf("no %q in\n%s", line, text)
		}
	}
}

// A decision on the other side of an incomplete scan must not look conclusive.
func TestPlanAdmitsMissingEvidence(t *testing.T) {
	e := newMove(t, "2027-03-10")
	s := snapshot(rightAccount, "2027-03-10")
	s["collections"].([]object)[0]["status"] = "denied"
	e.write("canary-right.json", s)
	p := plan(t, e.manifest(nil)).Plan
	if p.EvidenceComplete {
		t.Error("claims complete evidence")
	}
	for _, r := range p.Resources {
		if r.Status != "remaining" || !slices.Contains(r.Coordination, "replacement_not_observed") || slices.Contains(r.Retirement, "no_replacement") {
			t.Errorf("an unread destination looks empty: %+v", r)
		}
	}
}

func TestPageIsSelfContained(t *testing.T) {
	old, now := newMove(t, "2027-03-09"), newMove(t, "2027-03-10")
	private := filepath.Join(now.dir, "canary-previous.json")
	plan(t, old.manifest(nil), "--private-report", private)
	path := now.manifest(previous)
	page := run(t, 0, "assess", "--as-of", asOf, "--manifest", path, "--format", "html")
	if !strings.HasPrefix(page, "<!doctype html>\n<html lang=\"en\">") || !strings.HasSuffix(page, "</html>\n") || strings.Contains(page, "<!--") {
		t.Error("incomplete page")
	}
	between := func(open, end string) string {
		_, rest, found := strings.Cut(page, open)
		text, _, closed := strings.Cut(rest, end)
		if !found || !closed {
			t.Fatalf("no %s", open)
		}
		return text
	}
	// Printing shows one long page, so page numbers would be wrong.
	if rules := between("@media print {", "\n}\n"); !strings.Contains(rules, ".pages") {
		t.Error("prints the number of screen pages")
	}
	policy := between(`<meta http-equiv="Content-Security-Policy" content="`, `"`)
	if !strings.HasPrefix(policy, "default-src 'none'; ") || strings.Contains(policy, "unsafe") {
		t.Error(policy)
	}
	for name, text := range map[string]string{"style": between("<style>", "</style>"), "script": between("<script>", "</script>")} {
		sum := sha256.Sum256([]byte(text))
		if want := name + "-src 'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"; !strings.Contains(policy, want) {
			t.Errorf("%s would not run: %s", name, policy)
		}
	}
	for _, pattern := range []string{`(?i)https?:`, `(?i)\ssrc=`, `(?i)url\(`, `(?i)@import`, `(?i)\bfetch\(`, `XMLHttpRequest`, `WebSocket`, `sendBeacon`, `innerHTML`, `href="[^#]`} {
		if found := regexp.MustCompile(pattern).FindString(page); found != "" {
			t.Errorf("page contains %q", found)
		}
	}
	data := between(`<script type="application/json" id="data">`, "</script>")
	var table struct {
		Sides []struct{ Rows, Verified, Inferred []int }
		Words struct {
			Types    []string
			Compared bool
		}
	}
	if err := json.Unmarshal([]byte(data), &table); err != nil {
		t.Fatal(err)
	}
	const width = 15
	if len(table.Sides) != 2 || len(table.Sides[0].Rows) != 2*width || len(table.Sides[1].Rows) != width || !slices.Equal(table.Words.Types, []string{"aws_vpc"}) || !table.Words.Compared {
		t.Errorf("%s", data)
	}
}

// Whatever the evidence shows, the words must not read as permission.
func TestReportsNeverPermitAnything(t *testing.T) {
	e := newEvidence(t, "2027-03-10")
	path := e.manifest(nil)
	// Nothing at all is held back here, the strongest temptation to say so.
	if p := plan(t, path).Plan; p.Now.RetirementBlocked != 0 || !p.EvidenceComplete {
		t.Fatalf("%+v", p.Now)
	}
	policy := regexp.MustCompile(`content="default-src[^"]*"`)
	for _, format := range []string{"json", "markdown", "html"} {
		out := strings.ToLower(policy.ReplaceAllString(run(t, 0, "assess", "--as-of", asOf, "--manifest", path, "--format", format), ""))
		for _, claim := range []string{"safe", "ready to", "approved", "can be deleted", "can be retired", "can be applied", "no blockers", "go ahead"} {
			if strings.Contains(out, claim) {
				t.Errorf("%s output claims %q", format, claim)
			}
		}
		if format != "json" && !strings.Contains(out, "does not authorize a migration, deletion or state change") {
			t.Errorf("%s output lacks the notice", format)
		}
		if format != "json" && !strings.Contains(out, "retire consumers before what they need. a resource that is not held back still needs a person") {
			t.Errorf("%s output does not say what is left to check", format)
		}
	}
}

// evidenceRules reads a table of docs/assurance.md, so that the documented rules
// and the tested ones cannot differ.
func evidenceRules(t *testing.T, header string) [][]string {
	t.Helper()
	_, rest, found := strings.Cut(readAssuranceDoc(t), "\n"+header+"\n")
	if !found {
		t.Fatalf("no table %s", header)
	}
	var rows [][]string
	for line := range strings.Lines(rest) {
		if !strings.HasPrefix(line, "| ") && !strings.HasPrefix(line, "|-") {
			break
		}
		if !strings.HasPrefix(line, "|-") {
			rows = append(rows, strings.Split(strings.Trim(line, "| \n"), " | "))
		}
	}
	return rows
}

// checkEvidence holds an assessment to one of the documented meanings.
func checkEvidence(t *testing.T, old, now *world, meaning, code string) {
	t.Helper()
	// Nothing about these contexts changes. Each shows a network of another account.
	for _, w := range []*world{old, now} {
		w.leftContext = append(w.leftContext, w.shared("ap-south-1", "vpc-77777777"))
		w.rightContext = append(w.rightContext, w.shared("ap-south-1", "vpc-77777777"))
	}
	path := now.manifest(old.private())
	r := plan(t, path)
	meaning, incomplete := strings.CutSuffix(meaning, ", but incomplete")
	complete := (meaning == "compared" || meaning == "new") && !incomplete
	if r.Plan.Comparable != (meaning == "compared") || r.Plan.EvidenceComplete != complete || !complete && r.Readiness != "incomplete" {
		t.Errorf("want %s: comparable %v, evidence complete %v, readiness %s, limits %+v, explanations %+v", meaning, r.Plan.Comparable, r.Plan.EvidenceComplete, r.Readiness, r.Limits, r.Explanations)
	}
	var lost []string
	for _, e := range r.Explanations {
		if strings.HasSuffix(e.Code, "_no_longer_supplied") {
			lost = append(lost, e.Code)
		}
	}
	if (meaning == "lost") != (len(lost) > 0) || len(lost) > 0 && !slices.Equal(lost, []string{code}) {
		t.Errorf("want %s: %v", meaning, lost)
	}
	_, table, _ := strings.Cut(run(t, 0, "assess", "--as-of", asOf, "--manifest", path, "--format", "markdown"), "## Before and now\n")
	table, _, _ = strings.Cut(table, "\n## ")
	if count := strings.Count(table, "| not comparable |"); meaning == "compared" && count != 0 || meaning != "compared" && (count != 9 || !strings.Contains(table, "do not show progress")) {
		t.Errorf("want %s: %s", meaning, table)
	}
	if meaning != "lost" {
		return
	}
	if r.Resolved.Count != 0 {
		t.Errorf("resolved without evidence: %+v", r.Resolved)
	}
	for _, change := range *r.Plan.Ownership {
		if code == "state_no_longer_supplied" && change.After != "unknown" {
			t.Errorf("knows the owner without its state: %+v", change)
		}
	}
	for _, gate := range assess(t, 7, path, "--max-age", "24h", "--fail-on", strings.ReplaceAll(assurance.GateList(), " ", "")).Gates {
		if gate.Result == "pass" {
			t.Errorf("%s passes", gate.Name)
		}
	}
}

// shared is a scan that shows only resources of a third account.
func (w *world) shared(region string, ids ...string) object {
	s := w.region(region, ids...)
	for _, r := range resources(s) {
		r["ownership"], r["owner_account"], r["evidence"] = "external", "333333333333", []string{"foreign-account"}
	}
	return s
}

func TestLostScans(t *testing.T) {
	// scan adds one more type or context in the given condition.
	scan := func(w *world, where, condition string) {
		if condition == "not listed" {
			return
		}
		set := func(s object) object {
			c := s["collections"].([]object)[len(s["collections"].([]object))-1]
			if condition != "read" {
				c["resources"] = []object{}
			}
			if condition == "denied" {
				c["status"] = "denied"
			}
			return s
		}
		switch where {
		case "main":
			w.scanQueues()
			w.queues = false // unmapped
			states := w.rightStates[0]
			states["resources"] = states["resources"].([]object)[:len(rightIDs)]
			set(w.left)
			set(w.right)
		case "source context":
			w.leftContext = []object{set(w.region("eu-west-1", "vpc-44444444"))}
		case "destination context":
			w.rightContext = []object{set(w.region("eu-west-1", "vpc-44444444"))}
		case "shared source context":
			w.leftContext = []object{set(w.shared("eu-west-1", "vpc-44444444"))}
		case "shared destination context":
			w.rightContext = []object{set(w.shared("eu-west-1", "vpc-44444444"))}
		}
	}
	rows := evidenceRules(t, "| Previous review | This review | Main inventories | Context | Context, only shared resources |")
	covered := make(map[string]bool)
	for _, row := range rows {
		covered[row[0]+" to "+row[1]] = true
		for i, where := range []string{"main", "source context", "destination context", "shared source context", "shared destination context"} {
			t.Run(where+"/"+row[0]+" to "+row[1], func(t *testing.T) {
				old, now := newWorld(t, "2027-03-09"), newWorld(t, "2027-03-10")
				scan(old, where, row[0])
				scan(now, where, row[1])
				checkEvidence(t, old, now, row[2+(i+1)/2], "scan_no_longer_supplied")
			})
		}
	}
	for _, before := range []string{"read", "empty", "denied", "not listed"} {
		for _, now := range []string{"read", "empty", "denied", "not listed"} {
			if !covered[before+" to "+now] {
				t.Errorf("no rule for %s to %s", before, now)
			}
		}
	}
	// A type can move into the main inventory, but not out of the review.
	context := func(w *world, resources bool) {
		s := w.region("us-east-1", leftIDs...)
		donor := newWorld(t, w.day)
		donor.scanQueues()
		queues := donor.left["collections"].([]object)[1]
		if !resources {
			queues["resources"] = []object{}
		}
		s["collections"] = []object{queues}
		s["provenance"].(object)["selected_types"] = []string{"aws_sqs_queue"}
		s["provenance"].(object)["read_permissions"] = object{"aws_sqs_queue": "sqs:ListQueues"}
		w.leftContext = []object{s}
	}
	old, now := newWorld(t, "2027-03-09"), newWorld(t, "2027-03-10")
	context(old, true)
	scan(now, "main", "read")
	checkEvidence(t, old, now, "new", "")
	old, now = newWorld(t, "2027-03-09"), newWorld(t, "2027-03-10")
	scan(old, "main", "read")
	context(now, true)
	checkEvidence(t, old, now, "lost", "scan_no_longer_supplied")
}

func TestLostStates(t *testing.T) {
	role := func(w *world, s object) { add(s, w.resource("aws_iam_role", "canary_role", "canary")) }
	rows := evidenceRules(t, "| This review | sole owner | one of two owners | unseen resource | outside the scan | nothing |")
	if len(rows) != 6 {
		t.Fatal(rows)
	}
	for _, row := range rows {
		for i, held := range []string{"sole owner", "one of two owners", "unseen resource", "outside the scan", "nothing"} {
			t.Run(row[0]+"/"+held, func(t *testing.T) {
				world := func(day string) (*world, func(s object)) {
					w := newWorld(t, day)
					if held == "sole owner" {
						w.leftStates = []object{state("left", leftIDs[0])}
					}
					return w, func(s object) {
						switch held {
						case "sole owner", "one of two owners":
							add(s, w.resource("aws_vpc", "canary_b", leftIDs[1]))
						case "unseen resource":
							add(s, w.resource("aws_vpc", "canary_b", ghosts[0]))
						case "outside the scan":
							role(w, s)
						}
					}
				}
				old, claim := world("2027-03-09")
				b := state("b")
				claim(b)
				old.leftStates = append(old.leftStates, b)
				now, claim := world("2027-03-10")
				next := state("b")
				switch row[0] {
				case "listed, unchanged":
					claim(next)
				case "listed, claim removed":
				case "not listed":
					next = nil
				case "not listed, a known state has the claim":
					next = nil
					if held != "one of two owners" { // it already has
						claim(now.leftStates[0])
					}
				case "not listed, a new state has the claim":
					next = state("new")
					claim(next)
				case "not listed, resource gone from a complete scan":
					next = nil
					if i < 2 {
						now.left = snapshot(leftAccount, now.day, leftIDs[0])
					}
				default:
					t.Fatalf("no test for %q", row[0])
				}
				if next != nil {
					now.leftStates = append(now.leftStates, next)
				}
				checkEvidence(t, old, now, row[1+i], "state_no_longer_supplied")
			})
		}
	}
	t.Run("no states before", func(t *testing.T) {
		old, now := newWorld(t, "2027-03-09"), newWorld(t, "2027-03-10")
		old.leftStates = nil
		checkEvidence(t, old, now, "new", "")
	})
	t.Run("no states now", func(t *testing.T) {
		old, now := newWorld(t, "2027-03-09"), newWorld(t, "2027-03-10")
		now.leftStates = nil
		checkEvidence(t, old, now, "incomplete", "")
	})
	t.Run("two claims on one unseen resource", func(t *testing.T) {
		old, now := newWorld(t, "2027-03-09"), newWorld(t, "2027-03-10")
		for _, w := range []*world{old, now} {
			add(w.leftStates[0], w.resource("aws_vpc", "canary_a", ghosts[0]))
		}
		old.leftStates = append(old.leftStates, state("b", ghosts[0]))
		checkEvidence(t, old, now, "lost", "state_no_longer_supplied")
	})
	// The replaced state of a single workspace.
	t.Run("replaced lineage", func(t *testing.T) {
		old, now := newWorld(t, "2027-03-09"), newWorld(t, "2027-03-10")
		now.leftStates = []object{state("other", leftIDs...)}
		checkEvidence(t, old, now, "compared", "")
	})
}

// Nobody can retire a resource that another party manages, so it is neither
// held back nor free.
func TestExternalResourcesAreNotFree(t *testing.T) {
	w := newWorld(t, "2027-03-10")
	r := resources(w.left)[1]
	r["ownership"], r["evidence"] = "external", []string{"provider-managed"}
	path := w.manifest("")
	if p := plan(t, path).Plan; p.Now.External != 1 || p.Now.RetirementBlocked != 0 {
		t.Fatalf("%+v", p.Now)
	}
	if text := run(t, 0, "assess", "--as-of", asOf, "--manifest", path, "--format", "markdown"); !strings.Contains(text, "| 0 of 1 resource held back. Another party manages 1 more") {
		t.Error(text)
	}
}

// handover describes one account in which both scans show the same networks.
func handover(t *testing.T, source, destination []object, edits ...func(s object)) string {
	e := evidence{t, t.TempDir()}
	m := object{"version": 1}
	for name, states := range map[string][]object{"source": source, "destination": destination} {
		side := object{"inventory": "canary-" + name + ".json"}
		s := snapshot(leftAccount, "2027-03-10", leftIDs...)
		// First the edit of the destination, then that of the source.
		if at := slices.Index([]string{"destination", "source"}, name); at < len(edits) {
			edits[at](s)
		}
		e.write("canary-"+name+".json", s)
		var files, bindings []string
		for i, s := range states {
			files = append(files, filepath.Base(e.write(fmt.Sprintf("canary-%s-%d.tfstate", name, i), s)))
			bindings = append(bindings, fmt.Sprintf("%d:aws:%s:us-east-1", i+1, leftAccount))
		}
		if len(files) > 0 {
			side["states"], side["bindings"] = files, bindings
		}
		m[name] = side
	}
	return e.write("canary-manifest.json", m)
}

func TestStateHandoverWithinOneAccount(t *testing.T) {
	for _, tc := range []struct {
		name                string
		source, destination []object
		owner, status       string
		coordination        string
	}{
		{"finished", []object{state("old")}, []object{state("new", leftIDs...)}, "destination", "destination_owned", ""},
		{"not started", []object{state("old", leftIDs...)}, []object{state("new")}, "source", "remaining", ""},
		{"both claim it", []object{state("old", leftIDs...)}, []object{state("new", leftIDs...)}, "both", "remaining", "unclear_owner"},
		{"two new owners", []object{state("old")}, []object{state("new", leftIDs...), state("other", leftIDs...)}, "several", "remaining", "unclear_owner"},
		{"source state unknown", nil, []object{state("new", leftIDs...)}, "unknown", "remaining", "unclear_owner"},
		{"nobody", []object{state("old")}, []object{state("new")}, "none", "remaining", "unclear_owner"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := handover(t, tc.source, tc.destination)
			p := plan(t, path).Plan
			if len(p.Resources) != 2 {
				t.Fatalf("%+v", p.Resources)
			}
			owned := !slices.Contains([]string{"source", "none"}, tc.owner)
			for _, r := range p.Resources {
				if r.Owner != tc.owner || r.Status != tc.status || strings.Join(r.Coordination, " ") != tc.coordination ||
					slices.Contains(r.Retirement, "owned_by_destination") != owned || owned && slices.Contains(r.Retirement, "no_replacement") {
					t.Errorf("%+v", r)
				}
			}
			for _, format := range []string{"markdown", "html"} {
				out := run(t, 0, "assess", "--as-of", asOf, "--manifest", path, "--format", format)
				if format == "markdown" && owned && strings.Contains(out, "Create the replacement") {
					t.Error("advises to create what a state already owns")
				}
				if tc.owner == "destination" && format == "markdown" && (!strings.Contains(out, "| What already has a destination owner? | 2 of 2 resources |") || strings.Contains(out, "No supplied state owns")) {
					t.Error(out)
				}
			}
		})
	}
}

// Role names ignore case, and a link may not use the case of the scan.
func TestConsumerWithAnotherSpelling(t *testing.T) {
	roles := func(account, id string) object {
		s := snapshot(account, "2027-03-10")
		s["region"] = "global"
		s["provenance"].(object)["selected_types"] = []string{"aws_iam_role"}
		s["provenance"].(object)["read_permissions"] = object{"aws_iam_role": "iam:ListRoles"}
		s["collections"] = []object{{"type": "aws_iam_role", "status": "complete", "permission": "iam:ListRoles", "resources": []object{
			{"id": id, "ownership": "account", "evidence": []string{"caller-account"}, "config": object{"path": "/", "max_session_seconds": "3600"}}}}}
		return s
	}
	for _, side := range []string{"source", "destination"} {
		e := evidence{t, t.TempDir()}
		context := snapshot(leftAccount, "2027-03-10", leftVPC)
		resources(context)[0]["links"] = []object{{"relation": "role", "type": "aws_iam_role", "id": "canary-app", "account": leftAccount, "region": "global"}}
		e.write("canary-left.json", roles(leftAccount, "canary-App"))
		e.write("canary-right.json", roles(rightAccount, "canary-New"))
		e.write("canary-context.json", context)
		m := object{"version": 1, "source": object{"inventory": "canary-left.json"}, "destination": object{"inventory": "canary-right.json"}}
		m[side].(object)["context"] = []string{"canary-context.json"}
		p := plan(t, e.write("canary-manifest.json", m)).Plan
		if len(p.Resources) != 1 || !slices.Contains(p.Resources[0].Retirement, "needed_outside") {
			t.Errorf("%s context: %+v", side, p.Resources)
		}
	}
}

func TestInferredDependenciesAreBounded(t *testing.T) {
	const extra = 5
	w := newWorld(t, "2027-03-10")
	ids := []string{leftVPC}
	for i := range migration.MaxInferences + extra {
		ids = append(ids, fmt.Sprintf("vpc-%017x", i))
	}
	w.left = snapshot(leftAccount, w.day, ids...)
	for _, r := range resources(w.left)[1:] {
		r["links"] = []object{{"relation": "peer", "type": "aws_vpc", "id": leftVPC, "inferred": true}}
	}
	w.right = snapshot(rightAccount, w.day, "vpc-55555555") // nothing has moved
	w.pairs = []string{leftVPC, "vpc-66666666"}
	w.leftStates, w.rightStates = nil, nil
	path := w.manifest("")
	p := decodeReport(t, run(t, 0, "assess", "--as-of", asOf, "--manifest", path)).Plan
	if len(p.Inferred) != migration.MaxInferences || p.Omitted != extra {
		t.Errorf("%d listed, %d left out", len(p.Inferred), p.Omitted)
	}
	text := run(t, 0, "assess", "--as-of", asOf, "--manifest", path, "--format", "markdown")
	if !strings.Contains(text, fmt.Sprintf("%d more would also change the order, but no report lists them.", extra)) {
		t.Error("does not say how many are left out")
	}
}

// A missing state may own the replacement that the scan does not show yet.
func TestNoReplacementAdviceWithLostEvidence(t *testing.T) {
	build := func(day string, late ...string) *world {
		w := newWorld(t, day)
		w.pairs = w.pairs[:2]
		w.rightStates = append(w.rightStates, state("late", late...))
		return w
	}
	const advice = "Create the replacement"
	for name, change := range map[string]func(old, now *world){
		"":             func(*world, *world) {},
		"owning state": func(_, now *world) { now.leftStates = nil },
		"empty state":  func(_, now *world) { now.rightStates = now.rightStates[:1] },
		"context":      func(old, _ *world) { old.leftContext = []object{old.region("eu-west-1", "vpc-44444444")} },
	} {
		t.Run(name, func(t *testing.T) {
			old, now := build("2027-03-09"), build("2027-03-10")
			change(old, now)
			path := now.manifest(old.private())
			for _, format := range []string{"json", "markdown", "html"} {
				out := run(t, 0, "assess", "--as-of", asOf, "--manifest", path, "--format", format)
				if !strings.Contains(out, "No mapped destination resource replaces it.") {
					t.Fatalf("%s: the case has no open replacement", format)
				}
				if strings.Contains(out, advice) != (name == "") {
					t.Errorf("%s: wrong advice", format)
				}
			}
		})
	}
}
