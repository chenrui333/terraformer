// SPDX-License-Identifier: Apache-2.0

package review

import (
	"encoding/json"
	"fmt"
	"maps"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/chenrui333/terraformer/internal/assurance"
)

// scan adds a complete collection to an inventory.
func scan(s object, kind, permission string, rows ...object) {
	s["collections"] = append(s["collections"].([]object), object{"type": kind, "status": "complete", "permission": permission, "resources": append([]object{}, rows...)})
	p := s["provenance"].(object)
	p["selected_types"] = append(slices.Clone(p["selected_types"].([]string)), kind)
	p["read_permissions"].(object)[kind] = permission
}

func row(id string, config object, links ...object) object {
	r := object{"id": id, "ownership": "account", "evidence": []string{"caller-account"}, "config": config}
	if len(links) > 0 {
		r["links"] = links
	}
	return r
}

// followed assesses a world after the given reviews.
func followed(t *testing.T, w *world, reviews ...string) planned {
	t.Helper()
	return decodeReport(t, run(t, 0, "assess", "--resources", "--as-of", asOf, "--manifest", listed(t, w, reviews...)))
}

// stateOf finds what became of a reason on a type.
func stateOf(r planned, side, kind, reason string) string {
	var states []string
	for _, f := range r.Progress.Findings {
		if f.Side == side && f.Type == kind && f.Reason == reason {
			states = append(states, f.State)
		}
	}
	return strings.Join(states, " ")
}

// events compares two private reports without a manifest.
func events(t *testing.T, before, after string) string {
	t.Helper()
	var p struct {
		Events []struct{ Side, Kind, Type string }
	}
	if err := json.Unmarshal([]byte(run(t, 0, "migration-diff", "--before", before, "--after", after)), &p); err != nil {
		t.Fatal(err)
	}
	var list []string
	for _, e := range p.Events {
		list = append(list, e.Side+":"+e.Type+":"+e.Kind)
	}
	return strings.Join(list, " ")
}

// Two states own a network. A review without any state must not make the one
// that is still missing afterwards irrelevant.
func TestMissingStateSurvivesReviewWithoutStates(t *testing.T) {
	first := newWorld(t, "2027-03-07")
	first.leftStates = append(first.leftStates, state("second", leftIDs[0]))
	drift(first)
	second := newWorld(t, "2027-03-08")
	second.leftStates = nil
	if got := stateOf(followed(t, second, first.private()), "source", "aws_vpc", "configuration_drift"); got != "unverified" {
		t.Errorf("solved while no state is listed: %s", got)
	}
	now := newWorld(t, "2027-03-10")
	path := listed(t, now, first.private(), second.private())
	r := decodeReport(t, run(t, 0, "assess", "--as-of", asOf, "--manifest", path))
	if got := stateOf(r, "source", "aws_vpc", "duplicate_ownership"); got != "unverified" || r.Readiness != "incomplete" ||
		!slices.ContainsFunc(r.Limits, func(c assurance.Change) bool { return c.Kind == "state_no_longer_supplied" }) {
		t.Errorf("%s, readiness %s, %+v", got, r.Readiness, r.Limits)
	}
	for _, gate := range assess(t, 7, path, "--fail-on", "blockers,ownership-conflicts").Gates {
		if gate.Result != "not_evaluable" {
			t.Errorf("%+v", gate)
		}
	}
}

// The state goes missing with the scan that would show its network, or after it.
func TestMissingStateSurvivesDeniedScan(t *testing.T) {
	for _, still := range []bool{false, true} {
		for _, named := range []bool{true, false} {
			other := func() object {
				s := state("second", leftIDs[0])
				if !named {
					delete(s, "lineage")
				}
				return s
			}
			first := newWorld(t, "2027-03-07")
			first.leftStates = append(first.leftStates, other())
			second, now := newWorld(t, "2027-03-08"), newWorld(t, "2027-03-10")
			c := second.left["collections"].([]object)[0]
			c["status"], c["resources"] = "denied", []object{}
			if still {
				second.leftStates = append(second.leftStates, other())
			}
			r := followed(t, now, first.private(), second.private())
			if got := stateOf(r, "source", "aws_vpc", "duplicate_ownership"); got != "unverified" || r.Readiness != "incomplete" || r.Plan.Resources[0].Owner != "unknown" {
				t.Errorf("still listed %v, named %v: %s, readiness %s, %+v", still, named, got, r.Readiness, r.Plan.Resources[0])
			}
		}
	}
}

// Nothing tells two states without a lineage apart, but there were two.
func TestNewStatesDoNotReplaceNamelessOnes(t *testing.T) {
	for replacements, want := range map[int]string{1: "unverified", 2: "recurring"} {
		first, now := newWorld(t, "2027-03-08"), newWorld(t, "2027-03-10")
		first.leftStates = []object{state("a", leftIDs...), state("b", leftIDs[0])}
		for _, s := range first.leftStates {
			delete(s, "lineage")
		}
		now.leftStates = []object{state("new", leftIDs...), state("other", leftIDs[0])}[:replacements]
		r := followed(t, now, first.private())
		if got := stateOf(r, "source", "aws_vpc", "duplicate_ownership"); got != want || r.Readiness != "incomplete" {
			t.Errorf("%d new states: %s, readiness %s, limits %+v", replacements, got, r.Readiness, r.Limits)
		}
	}
}

// ownership returns the result of the gate, and what became of two owners.
func ownership(t *testing.T, w *world, reviews ...string) (gate, finding string) {
	t.Helper()
	var out strings.Builder
	if code, diagnostic := execute(&out, "assess", "--as-of", asOf, "--manifest", listed(t, w, reviews...), "--fail-on", "ownership-conflicts"); code != 0 && code != 7 {
		t.Fatal(diagnostic)
	}
	r := decodeReport(t, out.String())
	return r.Gates[0].Result, stateOf(r, "source", "aws_vpc", "duplicate_ownership")
}

// B goes missing while a state without a lineage claims its network, and that
// one makes room for another without a lineage.
func TestNamelessStatesHideNoOwner(t *testing.T) {
	for _, tc := range []struct {
		b    bool // still listed, without any claim
		want []string
	}{
		{false, []string{"not_evaluable unverified", "not_evaluable unverified", "not_evaluable unverified", "not_evaluable unverified"}},
		{true, []string{"not_evaluable unverified", "not_evaluable unverified", "not_evaluable unverified", "pass solved"}},
	} {
		empty, network := []string{}, leftIDs[:1]
		var reviews []string
		for i, claims := range [][]([]string){{network, network, nil}, {empty, nil, network}, {network, nil, empty}, {network, nil, nil}, {network, nil, nil}} {
			w := newWorld(t, fmt.Sprintf("2027-03-%02d", 6+i))
			w.leftStates = []object{state("a", claims[0]...)}
			if claims[1] != nil || tc.b {
				w.leftStates = append(w.leftStates, state("b", claims[1]...))
			}
			if claims[2] != nil {
				anonymous := state("", claims[2]...)
				delete(anonymous, "lineage")
				w.leftStates = append(w.leftStates, anonymous)
			}
			if i > 0 {
				if gate, finding := ownership(t, w, reviews...); gate+" "+finding != tc.want[i-1] {
					t.Errorf("b listed %v, review %d: %s, %s", tc.b, i+1, gate, finding)
				}
			}
			reviews = append(reviews, w.private())
		}
	}
	// Without any conflict, it does not matter who the only owner is.
	lone := func(day string) *world {
		w := newWorld(t, day)
		w.noLineage = true
		return w
	}
	if gate, _ := ownership(t, lone("2027-03-10"), lone("2027-03-08").private()); gate != "pass" {
		t.Errorf("one owner without a lineage: %s", gate)
	}
}

// In a handover, only the opposite side shows the new owner.
func TestHandoverToNamelessStateIsUnverified(t *testing.T) {
	for _, named := range []bool{true, false} {
		private := filepath.Join(t.TempDir(), "canary-private.json")
		dated := func(day string) func(object) {
			return func(s object) {
				p := s["provenance"].(object)
				p["started_at"], p["completed_at"] = day+"T10:00:00Z", day+"T10:05:00Z"
			}
		}
		run(t, 0, "assess", "--as-of", asOf, "--private-report", private, "--manifest",
			handover(t, []object{state("old")}, []object{state("new")}, dated("2027-03-08"), dated("2027-03-08")))
		owner := state("new", leftIDs...)
		if !named {
			delete(owner, "lineage")
		}
		path := handover(t, []object{state("old")}, []object{owner})
		var m object
		data, err := os.ReadFile(path)
		if err == nil {
			err = json.Unmarshal(data, &m)
		}
		if err != nil {
			t.Fatal(err)
		}
		m["previous"] = private
		r := decodeReport(t, run(t, 0, "assess", "--as-of", asOf, "--manifest", evidence{t, filepath.Dir(path)}.write("canary-manifest.json", m)))
		want := map[bool]string{true: "solved solved", false: "unverified unverified"}[named]
		for _, side := range []string{"source", "destination"} {
			if got := stateOf(r, side, "aws_vpc", "review_ownership"); got != want {
				t.Errorf("named %v: %s is %s", named, side, got)
			}
		}
	}
}

// The account that owns a shared network still shows it.
func TestUnsharedResourceIsNotGone(t *testing.T) {
	const owner, id = "333333333333", "vpc-55555555"
	for _, seen := range []bool{true, false} {
		first, now := newWorld(t, "2027-03-08"), newWorld(t, "2027-03-10")
		first.left["collections"].([]object)[0]["resources"] = append(resources(first.left), resources(first.shared("us-east-1", id))...)
		if seen {
			first.leftContext, now.leftContext = []object{snapshot(owner, "2027-03-08", id)}, []object{snapshot(owner, "2027-03-10", id)}
		}
		a, b := first.private(), now.private()
		r := followed(t, now, a)
		if got := stateOf(r, "source", "aws_vpc", "external"); got != "unverified" || len(r.Progress.Disappeared) != 1 || r.Progress.Disappeared[0].Proven {
			t.Errorf("owner scanned %v: %s, %+v", seen, got, r.Progress.Disappeared)
		}
		if got := events(t, a, b); strings.Contains(got, "missing_from_complete_scan") {
			t.Error(got)
		}
	}
}

func TestUndatedReviewDoesNotHideTheOrder(t *testing.T) {
	undated := newWorld(t, "2027-03-09")
	for _, s := range []object{undated.left, undated.right} {
		delete(s, "provenance")
		s["version"] = 1
	}
	reviews := []string{newWorld(t, "2027-03-07").private(), newWorld(t, "2027-03-09").private(), undated.private()}
	if out := run(t, 1, "assess", "--as-of", asOf, "--manifest", listed(t, newWorld(t, "2027-03-08"), reviews...)); !strings.Contains(out, "review 4 has an older scan than review 2") {
		t.Error(out)
	}
	followed(t, newWorld(t, "2027-03-10"), reviews...)
}

func TestRenewedDecisionResolvesTheExpiredOne(t *testing.T) {
	first, now := newWorld(t, "2027-03-08"), newWorld(t, "2027-03-10")
	first.rules = []object{rule(leftIDs[0], "retained", "aws", "2027-03-08")}
	now.rules = []object{rule(leftIDs[0], "retained", "aws", "2027-03-20")}
	r := followed(t, now, first.private())
	if got := stateOf(r, "source", "aws_vpc", "policy_expired"); got != "solved" || r.Resolved.Count != 1 || r.Unconfirmed.Count != 0 {
		t.Errorf("%s, resolved %+v, unconfirmed %+v", got, r.Resolved, r.Unconfirmed)
	}
}

// Two scans of one account show networks that move from an old workspace to
// new ones. The drift gate passes only if somebody compared all of them.
func TestRandomHandoversNeedConfiguration(t *testing.T) {
	passed := 0
	for seed := range uint64(150) {
		random := rand.New(rand.NewPCG(29, seed)) //nolint:gosec // Reproducible input.
		claims := make([][]string, 3)             // of the old workspace and of two new ones
		config := make([]string, len(leftIDs))
		for i, id := range leftIDs {
			for j, percent := range []int{10, 95, 10} {
				if random.IntN(100) < percent {
					claims[j] = append(claims[j], id)
				}
			}
			config[i] = []string{"same", "same", "same", "same", "same", "differs", "not on the left", "not on the right", "nowhere"}[random.IntN(9)]
		}
		change := func(right bool) func(s object) {
			return func(s object) {
				for i, r := range resources(s) {
					c := r["config"].(object)
					switch {
					case config[i] == "differs" && right:
						c["cidr"] = "10.99.0.0/20"
					case config[i] == "nowhere", config[i] == "not on the left" && !right, config[i] == "not on the right" && right:
						delete(c, "cidr")
					}
				}
			}
		}
		path := handover(t, []object{state("old", claims[0]...)}, []object{state("one", claims[1]...), state("two", claims[2]...)}, change(true), change(false))
		clean := true
		for i, id := range leftIDs {
			moved := !slices.Contains(claims[0], id) && slices.Contains(claims[1], id) != slices.Contains(claims[2], id)
			clean = clean && moved && config[i] == "same"
		}
		var out strings.Builder
		if code, _ := execute(&out, "assess", "--as-of", asOf, "--manifest", path, "--fail-on", "drift"); (code == 0) != clean {
			t.Errorf("seed %d: exit %d with claims %v and fields %v", seed, code, claims, config)
		}
		if clean {
			passed++
		}
	}
	if passed < 20 {
		t.Errorf("only %d moves are clean", passed)
	}
}

func TestOlderCurrentReviewIsRejected(t *testing.T) {
	first := newWorld(t, "2027-03-07")
	drift(first)
	reviews := []string{first.private(), newWorld(t, "2027-03-09").private()}
	now := newWorld(t, "2027-03-08")
	if out := run(t, 1, "assess", "--as-of", asOf, "--manifest", listed(t, now, reviews...)); !strings.Contains(out, "current review: review 3 has an older scan than review 2") {
		t.Error(out)
	}
	// Two reviews alone still say that their age proves nothing.
	if r := decodeReport(t, run(t, 0, "assess", "--as-of", asOf, "--manifest", now.manifest(reviews[1]))); r.Plan.Comparable {
		t.Error("compares an older review")
	}
}

// These lists can miss a resource that exists, even if the scan is complete.
func TestPositiveOnlyScanProvesNoAbsence(t *testing.T) {
	alias := row("arn:aws:lambda:us-east-1:"+leftAccount+":function:canary:live", object{"function_version": "1", "additional_version_weights": "(not set)"})
	subscription := row("arn:aws:sns:us-east-1:"+leftAccount+":canary:11111111-1111-1111-1111-111111111111", object{"protocol": "sqs"})
	for _, tc := range []struct {
		kind, permission string
		row              object
		proven           bool
	}{
		{"aws_lambda_alias", "lambda:ListAliases", alias, false},
		{"aws_sns_topic_subscription", "sns:ListSubscriptions", subscription, false},
		{"aws_subnet", "ec2:DescribeSubnets", row("subnet-11111111", object{"cidr": "10.99.1.0/24"}, link(leftIDs[1])...), true},
	} {
		first, now := newWorld(t, "2027-03-08"), newWorld(t, "2027-03-10")
		scan(first.left, tc.kind, tc.permission, tc.row)
		scan(now.left, tc.kind, tc.permission)
		for _, w := range []*world{first, now} {
			scan(w.right, tc.kind, tc.permission)
		}
		a, b := first.private(), now.private()
		r := followed(t, now, a)
		want, event := "unverified", "observation_unavailable"
		if tc.proven {
			want, event = "resource_gone", "missing_from_complete_scan"
		}
		if got := stateOf(r, "source", tc.kind, "unresolved_identity"); got != want || len(r.Progress.Disappeared) != 1 || r.Progress.Disappeared[0].Proven != tc.proven {
			t.Errorf("%s: %s, %+v", tc.kind, got, r.Progress.Disappeared)
		}
		if got := events(t, a, b); !strings.Contains(got, "source:"+tc.kind+":"+event) {
			t.Errorf("%s: %s", tc.kind, got)
		}
	}
}

// A subnet still refers to the network, which leaves a node with the same key.
func TestReferenceIsNoObservation(t *testing.T) {
	first, now := newWorld(t, "2027-03-08"), newWorld(t, "2027-03-10")
	drift(first)
	for _, w := range []*world{first, now} {
		scan(w.left, "aws_subnet", "ec2:DescribeSubnets", row("subnet-11111111", object{"cidr": "10.99.1.0/24"},
			object{"type": "aws_vpc", "id": leftIDs[0], "relation": "vpc"}))
		scan(w.right, "aws_subnet", "ec2:DescribeSubnets")
	}
	now.left["collections"].([]object)[0]["resources"] = resources(now.left)[1:]
	r := followed(t, now, first.private())
	if got := stateOf(r, "source", "aws_vpc", "configuration_drift"); got != "resource_gone" {
		t.Error(got)
	}
	now.left["collections"].([]object)[0]["status"] = "incomplete"
	r = followed(t, now, first.private())
	if got := stateOf(r, "source", "aws_vpc", "configuration_drift"); got != "unverified" {
		t.Errorf("without a complete scan: %s", got)
	}
}

// The new workspace owns the network, but the two scans disagree about it.
func TestHandoverKeepsContradictions(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(config object)
		reason string
		both   bool
	}{
		{"same", func(object) {}, "", false},
		{"another range", func(c object) { c["cidr"] = "10.99.0.0/20" }, "configuration_drift", false},
		{"not observed", func(c object) { delete(c, "cidr") }, "insufficient_discovery", false},
		{"observed by neither", func(c object) { delete(c, "cidr") }, "insufficient_discovery", true},
	} {
		edit := func(s object) { tc.change(resources(s)[0]["config"].(object)) }
		edits := []func(object){edit}
		if tc.both {
			edits = append(edits, edit)
		}
		path := handover(t, []object{state("old")}, []object{state("new", leftIDs...)}, edits...)
		out := decodeReport(t, run(t, 0, "assess", "--resources", "--as-of", asOf, "--manifest", path))
		var found []string
		for _, c := range out.Counts {
			if c.Service == "vpc" && (c.Reason == "configuration_drift" || c.Reason == "insufficient_discovery") {
				found = append(found, c.Side+":"+c.Reason)
			}
		}
		slices.Sort(found)
		var want []string
		if tc.reason != "" {
			want = []string{"destination:" + tc.reason, "source:" + tc.reason}
		}
		if !slices.Equal(found, want) || out.Plan.Resources[0].Owner != "destination" {
			t.Errorf("%s: %v, %+v", tc.name, found, out.Plan.Resources[0])
		}
		exit := 0
		if tc.reason != "" {
			exit = 7
		}
		assess(t, exit, path, "--fail-on", "drift")
	}
}

// A state without a lineage could be any state, so it settles no ownership.
func TestOwnerWithoutLineageIsUnverified(t *testing.T) {
	first, now := newWorld(t, "2027-03-08"), newWorld(t, "2027-03-10")
	disown(first)
	first.rightStates = []object{state("right")}
	delete(now.rightStates[0], "lineage")
	r := followed(t, now, first.private())
	if got := stateOf(r, "destination", "aws_vpc", "review_ownership"); got != "unverified unverified" || r.Resolved.Count != 0 {
		t.Errorf("%s, resolved %+v", got, r.Resolved)
	}
	if r = followed(t, newWorld(t, "2027-03-10"), first.private()); stateOf(r, "destination", "aws_vpc", "review_ownership") != "solved solved" || r.Resolved.Count != 2 {
		t.Errorf("%+v, resolved %+v", r.Progress.Findings, r.Resolved)
	}
}

// The mapping can name another source by now, which nobody has ever seen.
func TestGoneSourceExplainsOnlyItsOwnPair(t *testing.T) {
	for _, tc := range []struct {
		source string
		gone   bool
	}{{leftIDs[0], true}, {ghosts[0], false}} {
		now := newWorld(t, "2027-03-10")
		now.left["collections"].([]object)[0]["resources"] = resources(now.left)[1:]
		now.pairs[0] = tc.source
		r := followed(t, now, newWorld(t, "2027-03-08").private())
		found := false
		for _, f := range r.Progress.Findings {
			if f.Side == "destination" && f.Reason == "unexpected_destination" {
				found = true
				if f.SourceGone != tc.gone {
					t.Errorf("%s: %+v", tc.source, f)
				}
			}
		}
		if !found {
			t.Errorf("%+v", r.Progress.Findings)
		}
	}
}

func TestMissingOwnerStaysUnclear(t *testing.T) {
	first := newWorld(t, "2027-03-07")
	first.leftStates = append(first.leftStates, state("second", leftIDs[0]))
	reviews := []string{first.private()}
	for _, day := range []string{"2027-03-08", "2027-03-09", "2027-03-10"} {
		w := newWorld(t, day)
		r := followed(t, w, reviews...)
		if vpc := r.Plan.Resources[0]; vpc.Owner != "unknown" || !slices.Contains(vpc.Retirement, "unclear_owner") || slices.Contains(r.Plan.Resources[1].Retirement, "unclear_owner") {
			t.Errorf("%s: %+v", day, r.Plan.Resources)
		}
		reviews = append(reviews, w.private())
	}
	// A state that is new since then can take over.
	w := newWorld(t, "2027-03-10")
	w.leftStates = []object{state("left", leftIDs[1]), state("third", leftIDs[0])}
	if vpc := followed(t, w, reviews...).Plan.Resources[0]; vpc.Owner != "source" || slices.Contains(vpc.Retirement, "unclear_owner") {
		t.Errorf("%+v", vpc)
	}
}

func TestSeriesNoticesNewCoverage(t *testing.T) {
	reviews := []string{newWorld(t, "2027-03-07").private()}
	for _, day := range []string{"2027-03-08", "2027-03-10"} {
		w := newWorld(t, day)
		w.scanQueues()
		if day != "2027-03-10" {
			reviews = append(reviews, w.private())
			continue
		}
		r := followed(t, w, reviews...)
		if p := r.Progress.Reviews; p[1].Comparable || !p[2].Comparable {
			t.Errorf("%+v", p)
		}
	}
}

// moment is what really exists at the time of a review, and what the review was
// given of it.
type moment struct {
	hour    int
	undated [2]bool // scans without a time
	drift   [2]bool
	bare    [2]bool // neither scan has one of the fields
	exists  [2]bool
	alias   bool
	claims  map[string][]string // every state, by its name
	listed  []string
	unnamed map[string]bool // states without a lineage
	kept    string          // status of a decision about the first network
	shared  bool            // the source sees a network of another account
	owner   bool            // that account was scanned as well
	vpcs    string          // status of the scans
	right   string
	aliases string // or empty if that type was not scanned
	mapped  [2]bool
}

func (m *moment) world(t *testing.T) *world {
	w := newWorld(t, "2027-03-09")
	collection := func(s object, status string, keep func(int) bool) {
		c := s["collections"].([]object)[0]
		var rows []object
		for i, r := range resources(s) {
			if keep(i) && status != "denied" {
				rows = append(rows, r)
			}
		}
		if status == "incomplete" && len(rows) > 0 {
			rows = rows[1:]
		}
		c["status"], c["resources"] = status, append([]object{}, rows...)
	}
	for i, drifted := range m.drift {
		if drifted {
			resources(w.right)[i]["config"].(object)["cidr"] = "10.99.7.0/24"
		}
	}
	for i, bare := range m.bare {
		if bare {
			delete(resources(w.left)[i]["config"].(object), "tenancy")
			delete(resources(w.right)[i]["config"].(object), "tenancy")
		}
	}
	const owner, network = "333333333333", "vpc-55555555"
	if m.shared {
		add := resources(snapshot(leftAccount, w.day, network))[0]
		add["ownership"], add["owner_account"], add["evidence"] = "external", owner, []string{"foreign-account"}
		c := w.left["collections"].([]object)[0]
		c["resources"] = append(resources(w.left), add)
	}
	if m.owner {
		w.leftContext = []object{snapshot(owner, w.day, network)}
	}
	if m.kept != "" {
		w.rules = []object{rule(leftIDs[0], "retained", "aws", map[string]string{"active": "2027-03-20", "expired": "2027-03-08"}[m.kept])}
	}
	collection(w.left, m.vpcs, func(i int) bool { return i >= len(m.exists) || m.exists[i] })
	collection(w.right, m.right, func(int) bool { return true })
	if m.aliases != "" {
		var rows []object
		if m.alias {
			rows = append(rows, row("arn:aws:lambda:us-east-1:"+leftAccount+":function:canary:live", object{"function_version": "1", "additional_version_weights": "(not set)"}))
		}
		scan(w.left, "aws_lambda_alias", "lambda:ListAliases", rows...)
		scan(w.right, "aws_lambda_alias", "lambda:ListAliases")
	}
	for i, s := range []object{w.left, w.right} {
		p := s["provenance"].(object)
		p["started_at"], p["completed_at"] = fmt.Sprintf("2027-03-09T%02d:00:00Z", m.hour), fmt.Sprintf("2027-03-09T%02d:05:00Z", m.hour)
		if m.undated[i] {
			delete(s, "provenance")
			s["version"] = 1
		}
	}
	w.leftStates = nil
	for _, name := range m.listed {
		s := state(name, m.claims[name]...)
		if m.unnamed[name] {
			delete(s, "lineage")
		}
		w.leftStates = append(w.leftStates, s)
	}
	w.pairs = nil
	for i, mapped := range m.mapped {
		if mapped {
			w.pairs = append(w.pairs, leftIDs[i], rightIDs[i])
		}
	}
	if w.pairs == nil {
		w.pairs = ghosts // a mapping cannot be empty
	}
	return w
}

// next changes the world a little, and gives the review a part of the evidence.
func (m moment) next(random *rand.Rand) moment {
	chance := func(percent int) bool { return random.IntN(100) < percent }
	status := func() string {
		if chance(80) {
			return "complete"
		}
		return []string{"denied", "incomplete"}[random.IntN(2)]
	}
	m.hour += 2
	if chance(6) || m.undated[0] && chance(60) {
		m.hour = max(1, m.hour-2-random.IntN(5)) // the same scan again, or an older one
	}
	undated := chance(9)
	for i := range 2 {
		m.drift[i] = m.drift[i] != chance(35)
		m.exists[i] = m.exists[i] && !chance(12)
		m.bare[i], m.undated[i] = chance(8), undated || chance(4)
		m.mapped[i] = !chance(10)
	}
	m.alias = m.alias && !chance(20)
	m.claims = maps.Clone(m.claims)
	m.listed = nil
	newest := fmt.Sprint("new", m.hour)
	for _, name := range []string{"one", "two", "three", newest} {
		if chance(35) {
			m.claims[name] = nil
			for _, id := range leftIDs {
				if chance(50) {
					m.claims[name] = append(m.claims[name], id)
				}
			}
		}
		if chance(70) {
			m.listed = append(m.listed, name)
		}
	}
	if chance(12) { // one state takes over, and nobody lists the others
		m.claims[newest], m.listed = leftIDs, []string{newest}
	}
	m.unnamed = make(map[string]bool)
	all := chance(8)
	for _, name := range slices.Sorted(maps.Keys(m.claims)) {
		m.unnamed[name] = all || random.IntN(100) < 6
	}
	m.shared, m.owner = m.shared && !chance(25), !chance(20)
	m.kept = []string{"", "active", "expired"}[random.IntN(3)]
	m.vpcs, m.right, m.aliases = status(), status(), "complete"
	if chance(15) {
		m.aliases = ""
	}
	return m
}

// contested reports whether more than one state with a lineage can still own a
// network. One that is not listed keeps what it had, unless as many states that
// are new since then claim the network in its place.
func contested(series []moment, id string) bool {
	named := func(m moment, name string) bool { return slices.Contains(m.listed, name) && !m.unnamed[name] }
	owns := func(m moment, name string) bool { return named(m, name) && slices.Contains(m.claims[name], id) }
	first := make(map[string]int)
	missing := make(map[string]int) // the last review with each state
	for t, m := range series {
		for _, name := range m.listed {
			if named(m, name) {
				delete(missing, name)
				if _, seen := first[name]; !seen {
					first[name] = t
				}
			}
		}
		if t > 0 {
			for _, name := range series[t-1].listed {
				if owns(series[t-1], name) && !named(m, name) {
					missing[name] = t - 1
				}
			}
		}
		fresh, last := 0, -1
		for _, at := range missing {
			last = max(last, at)
		}
		for _, name := range m.listed {
			if owns(m, name) && first[name] > last {
				fresh++
			}
		}
		if fresh >= len(missing) {
			clear(missing)
		}
	}
	now, owners := series[len(series)-1], len(missing)
	for _, name := range now.listed {
		if owns(now, name) {
			owners++
		}
	}
	return owners > 1
}

// doubtful reports whether a state without a lineage touched a conflict or a
// change of owner, and no two reviews in a row have shown one clear owner since.
func doubtful(series []moment, i int) bool {
	type sight struct{ shown, named, unnamed int }
	look := func(m moment) (s sight) {
		first := slices.Index(m.exists[:], true)
		if !m.exists[i] || m.vpcs == "denied" || m.vpcs == "incomplete" && i == first {
			return s
		}
		s.shown = 1
		for _, name := range m.listed {
			if slices.Contains(m.claims[name], leftIDs[i]) {
				if m.unnamed[name] {
					s.unnamed++
				} else {
					s.named++
				}
			}
		}
		return s
	}
	quiet := func(m moment) bool {
		return m.vpcs == "complete" && !m.undated[0] && !slices.ContainsFunc(m.listed, func(name string) bool { return m.unnamed[name] })
	}
	open, clear, last := false, sight{1, 1, 0}, sight{}
	for t, m := range series {
		now := look(m)
		if now.shown == 0 {
			continue
		}
		if now.unnamed > 0 && now.named+now.unnamed > 1 || last.unnamed > 0 && (last.named+last.unnamed > 1 || now != sight{1, 0, 1}) || now.unnamed > 0 && last.named > 0 {
			open = true
		}
		if t > 0 && now == clear && look(series[t-1]) == clear && quiet(m) && quiet(series[t-1]) && m.hour > series[t-1].hour {
			open = false
		}
		last = now
	}
	return open
}

// Whatever a random series lacks, only what is really solved or gone may look
// so. Two reviews compared as a pair must agree with the series that they end.
func TestRandomSeriesAgreeWithTheWorldAndWithPairs(t *testing.T) {
	var mutex sync.Mutex
	settled := map[string]int{}
	t.Cleanup(func() {
		for _, state := range []string{assurance.FindingSolved, assurance.FindingGone, assurance.FindingUnverified, assurance.FindingReturned} {
			if settled[state] < 10 {
				t.Errorf("only %d findings are %s", settled[state], state)
			}
		}
	})
	for seed := range uint64(150) {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			t.Parallel()
			randomSeries(t, seed, func(state string) {
				mutex.Lock()
				defer mutex.Unlock()
				settled[state]++
			})
		})
	}
}

func randomSeries(t *testing.T, seed uint64, count func(state string)) {
	random := rand.New(rand.NewPCG(23, seed)) //nolint:gosec // Reproducible input.
	m := moment{hour: 3, exists: [2]bool{true, true}, alias: true, claims: map[string][]string{"one": leftIDs, "two": {leftIDs[0]}, "three": nil},
		drift: [2]bool{true, false}, shared: true, owner: true, kept: "expired"}
	if seed%4 == 0 {
		m.unnamed = map[string]bool{"one": true, "two": true}
	}
	m.listed, m.vpcs, m.right, m.aliases, m.mapped = []string{"one", "two"}, "complete", "complete", "complete", [2]bool{true, true}
	series, files := []moment{m}, []string{m.world(t).private()}
	for step := range 2 + random.IntN(3) {
		m = m.next(random)
		w := m.world(t)
		series = append(series, m)
		name := fmt.Sprintf("seed %d, review %d", seed, len(series))
		var out strings.Builder
		code, diagnostic := execute(&out, "assess", "--resources", "--as-of", asOf, "--fail-on", "ownership-conflicts", "--manifest", listed(t, w, files...))
		older := false
		for side := range 2 {
			last := 0
			for _, m := range series {
				if !m.undated[side] {
					older, last = older || m.hour < last, max(last, m.hour)
				}
			}
		}
		if older && step > 0 {
			if code != 1 || !strings.Contains(diagnostic, "older scan") {
				t.Fatalf("%s: accepts an older review: %d %s", name, code, diagnostic)
			}
			break
		}
		if code != 0 && code != 7 {
			t.Fatalf("%s: %s", name, diagnostic)
		}
		r := decodeReport(t, out.String())
		node := func(side string, number int) string { // the identity behind a node
			if side == "source" && number > 0 {
				rows := resources(w.left)
				if m.aliases != "" {
					rows = append(slices.Clone(w.left["collections"].([]object)[1]["resources"].([]object)), rows...)
				}
				if number <= len(rows) {
					return rows[number-1]["id"].(string)
				}
			}
			return ""
		}
		for _, f := range r.Progress.Findings {
			count(f.State)
			index := slices.Index(leftIDs, node(f.Side, f.Node))
			proves := f.State == assurance.FindingSolved || f.State == assurance.FindingGone
			switch {
			case proves && (m.hour <= series[f.Last-1].hour || m.undated[0]),
				f.State == assurance.FindingSolved && (series[f.Last-1].undated[0] || m.undated[1] || series[f.Last-1].undated[1] || f.Reason == "configuration_drift" && index >= 0 && m.bare[index]),
				f.State == assurance.FindingSolved && (m.aliases == "" || f.Type == "aws_vpc" && (m.vpcs != "complete" || m.right != "complete")),
				f.State == assurance.FindingSolved && index >= 0 && slices.ContainsFunc(m.listed, func(name string) bool { return m.unnamed[name] && slices.Contains(m.claims[name], leftIDs[index]) }):
				t.Errorf("%s: no evidence for %+v, in %+v", name, f, series)
			case f.State == assurance.FindingGone:
				// A network that is gone has no node, so compare the numbers below.
				if f.Side == "destination" || f.Type != "aws_vpc" {
					t.Errorf("%s: %+v", name, f)
				}
			case f.State != assurance.FindingSolved || index < 0:
			case f.Reason == "configuration_drift" && m.drift[index],
				f.Reason == "duplicate_ownership" && (contested(series, leftIDs[index]) || doubtful(series, index)),
				f.Reason == "unresolved_identity" && !m.mapped[index]:
				t.Errorf("%s: %+v is not solved, in %+v", name, f, series)
			}
		}
		for _, p := range r.Plan.Resources {
			i := slices.Index(leftIDs, node("source", p.Node))
			if i < 0 {
				continue
			}
			unclear := slices.Contains(p.Retirement, "unclear_owner")
			// A claim that no scan ever showed is private, and has no node.
			if contested(series, leftIDs[i]) && !unclear && r.Readiness != "incomplete" ||
				doubtful(series, i) && (!unclear || r.Readiness != "incomplete" || r.Gates[0].Result == "pass") {
				t.Errorf("%s: %+v can have another owner, gate %+v, in %+v", name, p, r.Gates, series)
			}
		}
		for _, d := range r.Progress.Disappeared {
			gone := 0
			for i := range 2 {
				if !m.exists[i] {
					gone++
				}
			}
			if d.Proven && (d.Side == "destination" || d.Type != "aws_vpc" || d.Count > gone) {
				t.Errorf("%s: %+v, in %+v", name, d, series)
			}
		}
		if m.aliases == "" && !slices.ContainsFunc(r.Limits, func(c assurance.Change) bool { return c.Kind == "scan_no_longer_supplied" }) {
			t.Errorf("%s: forgot a scan: %+v", name, r.Limits)
		}
		compareWithPair(t, name, r, decodeReport(t, run(t, 0, "assess", "--resources", "--as-of", asOf, "--manifest", w.manifest(files[len(files)-1]))))
		files = append(files, w.private())
	}
}

// compareWithPair gets the end of a series and the same two reviews alone. The
// series can only know of more evidence that is missing.
func compareWithPair(t *testing.T, name string, series, pair planned) {
	t.Helper()
	n := len(series.Progress.Reviews)
	lost := func(r planned) bool {
		return slices.ContainsFunc(r.Limits, func(c assurance.Change) bool {
			return strings.HasSuffix(c.Kind, "_no_longer_supplied") || c.Kind == "owner_without_lineage"
		})
	}
	more := lost(series) && !lost(pair) || series.Progress.Reviews[n-1].EvidenceComplete != pair.Progress.Reviews[1].EvidenceComplete
	if c := series.Progress.Reviews[n-1].Comparable; c != series.Plan.Comparable || c && !pair.Plan.Comparable || c != pair.Plan.Comparable && !lost(series) {
		t.Errorf("%s: comparable %v, as a pair %v", name, c, pair.Plan.Comparable)
	}
	type finding struct {
		side, reason, kind string
		node               int
	}
	states := make(map[finding]string)
	for _, f := range series.Progress.Findings {
		if f.Last == n-1 && f.Node > 0 {
			states[finding{f.Side, f.Reason, f.Type, f.Node}] = f.State
		}
	}
	open := make(map[[2]any]bool)
	for _, f := range pair.Progress.Findings {
		if f.Last != 1 || f.Node == 0 {
			continue
		}
		got, want := states[finding{f.Side, f.Reason, f.Type, f.Node}], f.State
		if got != want && (got != assurance.FindingUnverified || !more && !lost(series)) {
			t.Errorf("%s: %+v is %q in the series", name, f, got)
		}
		open[[2]any{f.Side, f.Node}] = open[[2]any{f.Side, f.Node}] || f.State == assurance.FindingUnverified
	}
	// The older summary of a pair counts resources, from the same verdicts.
	for _, i := range pair.Resolved.Items {
		if i.Node > 0 && open[[2]any{i.Side, i.Node}] {
			t.Errorf("%s: %+v resolved, although a finding is unverified", name, i)
		}
	}
	for _, i := range pair.Unconfirmed.Items {
		if unverified, known := open[[2]any{i.Side, i.Node}]; i.Node > 0 && known && !unverified {
			t.Errorf("%s: %+v unconfirmed, although every finding is settled", name, i)
		}
	}
	if series.Resolved.Count > pair.Resolved.Count {
		t.Errorf("%s: resolved %+v, as a pair %+v", name, series.Resolved, pair.Resolved)
	}
}
