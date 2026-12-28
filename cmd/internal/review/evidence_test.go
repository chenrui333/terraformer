// SPDX-License-Identifier: Apache-2.0

package review

import (
	"encoding/json"
	"fmt"
	"maps"
	"math/rand/v2"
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

// The state goes missing together with the scan that would show its network.
func TestMissingStateSurvivesDeniedScan(t *testing.T) {
	first := newWorld(t, "2027-03-07")
	first.leftStates = append(first.leftStates, state("second", leftIDs[0]))
	second, now := newWorld(t, "2027-03-08"), newWorld(t, "2027-03-10")
	c := second.left["collections"].([]object)[0]
	c["status"], c["resources"] = "denied", []object{}
	r := followed(t, now, first.private(), second.private())
	if got := stateOf(r, "source", "aws_vpc", "duplicate_ownership"); got != "unverified" || r.Readiness != "incomplete" || r.Plan.Resources[0].Owner != "unknown" {
		t.Errorf("%s, readiness %s, %+v", got, r.Readiness, r.Plan.Resources[0])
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
	}{
		{"same", func(object) {}, ""},
		{"another range", func(c object) { c["cidr"] = "10.99.0.0/20" }, "configuration_drift"},
		{"not observed", func(c object) { delete(c, "cidr") }, "insufficient_discovery"},
	} {
		path := handover(t, []object{state("old")}, []object{state("new", leftIDs...)}, func(destination object) {
			tc.change(resources(destination)[0]["config"].(object))
		})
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
	hour     int
	drift    [2]bool
	exists   [2]bool
	alias    bool
	claims   map[string][]string // every state, by its name
	listed   []string
	nameless bool   // no lineage was recorded
	vpcs     string // status of the scans
	right    string
	aliases  string // or empty if that type was not scanned
	mapped   [2]bool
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
	collection(w.left, m.vpcs, func(i int) bool { return m.exists[i] })
	collection(w.right, m.right, func(int) bool { return true })
	if m.aliases != "" {
		var rows []object
		if m.alias {
			rows = append(rows, row("arn:aws:lambda:us-east-1:"+leftAccount+":function:canary:live", object{"function_version": "1", "additional_version_weights": "(not set)"}))
		}
		scan(w.left, "aws_lambda_alias", "lambda:ListAliases", rows...)
		scan(w.right, "aws_lambda_alias", "lambda:ListAliases")
	}
	for _, s := range []object{w.left, w.right} {
		p := s["provenance"].(object)
		p["started_at"], p["completed_at"] = fmt.Sprintf("2027-03-09T%02d:00:00Z", m.hour), fmt.Sprintf("2027-03-09T%02d:05:00Z", m.hour)
	}
	w.leftStates, w.noLineage = nil, m.nameless
	for _, name := range m.listed {
		w.leftStates = append(w.leftStates, state(name, m.claims[name]...))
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
	if chance(6) {
		m.hour -= 2 + random.IntN(3) // the same scan again, or an older one
	}
	for i := range 2 {
		m.drift[i] = m.drift[i] != chance(35)
		m.exists[i] = m.exists[i] && !chance(12)
		m.mapped[i] = !chance(10)
	}
	m.alias = m.alias && !chance(20)
	m.claims = maps.Clone(m.claims)
	m.listed = nil
	for _, name := range []string{"one", "two", "three"} {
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
	m.nameless, m.vpcs, m.right, m.aliases = chance(7), status(), status(), "complete"
	if chance(15) {
		m.aliases = ""
	}
	return m
}

// contested reports whether more than one state can still own a network. A
// state that is not listed keeps what it had, unless one that no review knew at
// that time claims the network since.
func contested(series []moment, id string) bool {
	now := series[len(series)-1]
	owners := 0
	for name := range now.claims {
		if slices.Contains(now.listed, name) {
			if slices.Contains(now.claims[name], id) {
				owners++
			}
			continue
		}
		last := -1
		for i, m := range series {
			if slices.Contains(m.listed, name) {
				last = i
			}
		}
		if last < 0 || !slices.Contains(series[last].claims[name], id) {
			continue
		}
		replaced := false
		for _, m := range series[last+1:] {
			for _, other := range m.listed {
				known := slices.ContainsFunc(series[:last+1], func(m moment) bool { return slices.Contains(m.listed, other) })
				replaced = replaced || slices.Contains(m.claims[other], id) && (!known || m.nameless || series[last].nameless)
			}
		}
		if !replaced {
			owners++
		}
	}
	return owners > 1
}

// Whatever a random series lacks, only what is really solved or gone may look
// so. Two reviews compared as a pair must agree with the series that they end.
func TestRandomSeriesAgreeWithTheWorldAndWithPairs(t *testing.T) {
	var mutex sync.Mutex
	settled := map[string]int{}
	t.Cleanup(func() {
		for _, state := range []string{assurance.FindingSolved, assurance.FindingGone, assurance.FindingUnverified, assurance.FindingReturned} {
			if settled[state] < 20 {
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
	m := moment{hour: 1, exists: [2]bool{true, true}, alias: true, claims: map[string][]string{"one": leftIDs, "two": {leftIDs[0]}, "three": nil},
		drift: [2]bool{true, false}}
	m.listed, m.vpcs, m.right, m.aliases, m.mapped = []string{"one", "two"}, "complete", "complete", "complete", [2]bool{true, true}
	series, files := []moment{m}, []string{m.world(t).private()}
	for step := range 2 + random.IntN(3) {
		m = m.next(random)
		w := m.world(t)
		series = append(series, m)
		name := fmt.Sprintf("seed %d, review %d", seed, len(series))
		var out strings.Builder
		code, diagnostic := execute(&out, "assess", "--resources", "--as-of", asOf, "--manifest", listed(t, w, files...))
		if older := !slices.IsSortedFunc(series, func(a, b moment) int { return a.hour - b.hour }); older && step > 0 {
			if code != 1 || !strings.Contains(diagnostic, "older scan") {
				t.Fatalf("%s: accepts an older review: %d %s", name, code, diagnostic)
			}
			break
		}
		if code != 0 {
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
			case proves && m.hour <= series[f.Last-1].hour,
				f.State == assurance.FindingSolved && (m.aliases == "" || f.Type == "aws_vpc" && (m.vpcs != "complete" || m.right != "complete")),
				f.State == assurance.FindingSolved && m.nameless && index >= 0 && slices.ContainsFunc(m.listed, func(name string) bool { return slices.Contains(m.claims[name], leftIDs[index]) }):
				t.Errorf("%s: no evidence for %+v, in %+v", name, f, series)
			case f.State == assurance.FindingGone:
				// A network that is gone has no node, so compare the numbers below.
				if f.Side == "destination" || f.Type != "aws_vpc" {
					t.Errorf("%s: %+v", name, f)
				}
			case f.State != assurance.FindingSolved || index < 0:
			case f.Reason == "configuration_drift" && m.drift[index],
				f.Reason == "duplicate_ownership" && contested(series, leftIDs[index]),
				f.Reason == "unresolved_identity" && !m.mapped[index]:
				t.Errorf("%s: %+v is not solved, in %+v", name, f, series)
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
		return slices.ContainsFunc(r.Limits, func(c assurance.Change) bool { return strings.HasSuffix(c.Kind, "_no_longer_supplied") })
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
		if got != want && !(got == assurance.FindingUnverified && (more || lost(series))) {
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
