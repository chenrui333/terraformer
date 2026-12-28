// SPDX-License-Identifier: Apache-2.0

package assurance

import (
	"bytes"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/chenrui333/terraformer/internal/migration"
)

const prefix = "aws/111111111111/us-east-1/"

func node(number int, id string, reasons ...string) migration.Node {
	return migration.Node{Number: number, Item: number, Key: prefix + "aws_vpc/" + id, Type: "aws_vpc", Reasons: reasons,
		Blocked: slices.ContainsFunc(reasons, migration.Blocks)}
}

func report(code int, reasons []string, nodes ...migration.Node) migration.Report {
	return migration.Report{Version: 2, ExitCode: code, Reasons: reasons, Nodes: nodes, Destination: &migration.Report{Version: 1}}
}

func reasons(b *Bucket) []string {
	var list []string
	for _, i := range b.Items {
		list = append(list, fmt.Sprintf("%s/%d:%s", i.Side, i.Node, strings.Join(i.Reasons, "+")))
	}
	return list
}

func TestBlockerHistory(t *testing.T) {
	old := report(6, []string{"duplicate_ownership"},
		node(1, "again", "configuration_drift"),
		node(2, "decided", "configuration_drift"),
		node(3, "fixed", "external"),
		node(4, "gone", "configuration_drift"),
		node(5, "unproven", "canary-from-file"))
	now := report(6, []string{"duplicate_ownership", "state_only"},
		node(1, "added", "review_ownership"),
		node(2, "again", "configuration_drift", "duplicate_ownership"),
		node(3, "decided", "configuration_drift", "policy_active"),
		node(4, "fixed", "managed"),
		node(5, "unproven", "managed"))
	for i, r := range []*migration.Report{&old, &now} {
		for _, side := range []*migration.Report{r, r.Destination} {
			side.Observation = &migration.Observation{Account: "111111111111", Region: "us-east-1", Completed: time.Date(2027, 3, 1+i, 0, 0, 0, 0, time.UTC)}
			side.Coverage = []migration.Coverage{{Type: "aws_vpc", Source: "complete", Destination: "complete"}}
		}
	}
	r := Assess(Input{Current: now, Previous: &old})
	for _, tc := range []struct {
		name   string
		bucket *Bucket
		want   []string
	}{
		// A second problem on a blocked resource is new. A decision is not.
		{"new", r.New, []string{"source/1:review_ownership", "source/2:duplicate_ownership", "source/0:state_only"}},
		{"recurring", r.Recurring, []string{"source/2:configuration_drift+duplicate_ownership", "source/3:configuration_drift"}},
		{"resolved", r.Resolved, []string{"source/4:"}},
		{"unconfirmed", r.Unconfirmed, []string{"source/5:", "source/0:"}},
	} {
		if got := reasons(tc.bucket); !slices.Equal(got, tc.want) || tc.bucket.Count != len(tc.want) {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
	var out bytes.Buffer
	if err := r.Render(&out, "json"); err != nil || strings.Contains(out.String(), "canary") {
		t.Fatalf("copied text from the previous file: %v %s", err, out.String())
	}
}

func TestDecisionIsNotBlockerHistory(t *testing.T) {
	undecided := report(0, nil, node(1, "a", "managed"))
	decided := report(6, []string{"policy_active"}, node(1, "a", "managed", "policy_active"))
	decided.Decisions = []migration.Decision{{Side: "source", Node: 1, Classification: "retained", Status: "active"}}
	event := func(kind string) migration.Progress {
		return migration.Progress{Events: []migration.Event{{Side: "source", Kind: kind, Key: prefix + "aws_vpc/a"}}}
	}
	for _, in := range []Input{
		{Current: decided, Previous: &undecided, Progress: event("new_blocker")},
		{Current: decided, Previous: &decided, Progress: event("recurring_blocker")},
		{Current: undecided, Previous: &decided, Progress: event("blocker_resolved")},
	} {
		r := Assess(in)
		if r.Readiness != Review || r.New.Count+r.Recurring.Count+r.Resolved.Count+r.Unconfirmed.Count != 0 || len(r.Changes) != 0 {
			t.Errorf("decision treated as a blocker: %+v", r)
		}
	}
	// With no decision to explain it, a failed review is never downgraded.
	if r := Assess(Input{Current: report(6, nil)}); r.Readiness != Blocked {
		t.Errorf("%+v", r)
	}
}

// Only context resources carry the finding, but it still fails the review.
func TestContextBlockerIsListed(t *testing.T) {
	r := report(6, []string{"blocked_dependency", "policy_active"}, node(1, "a", "managed", "policy_active"),
		migration.Node{Number: 2, Key: prefix + "aws_vpc/b", Reasons: []string{"blocked_dependency", "context_only"}, Blocked: true})
	r.Decisions = []migration.Decision{{Side: "source", Node: 1, Classification: "retained", Status: "active"}}
	got := Assess(Input{Current: r, Gates: []string{"blockers"}})
	if got.Readiness != Blocked || !slices.Equal(reasons(&got.Blockers), []string{"source/0:blocked_dependency"}) || got.Gates[0].Result != Fail {
		t.Fatalf("%+v", got)
	}
}

func TestContextTypesAreNotTrusted(t *testing.T) {
	r := report(3, []string{"missing_dependency"}, node(1, "app", "missing_dependency"),
		migration.Node{Number: 2, Key: prefix + "aws_kms_key/canary", Reasons: []string{"missing_dependency"}, Dependents: 2},
		migration.Node{Number: 3, Key: prefix + "canary_type/canary", Reasons: []string{"missing_dependency"}})
	got := Assess(Input{Current: r})
	if got.Missing.Count != 2 || got.Missing.Items[0].Type != "aws_kms_key" || got.Missing.Items[0].Service == "" || got.Missing.Items[1].Type != "" || got.Shared.Count != 1 {
		t.Fatalf("%+v", got)
	}
	for _, format := range []string{"json", "markdown", "html"} {
		var out bytes.Buffer
		if err := got.Render(&out, format); err != nil || strings.Contains(out.String(), "canary") {
			t.Errorf("%s: %v %s", format, err, out.String())
		}
	}
}

func TestMarkdownStaysInertAndBounded(t *testing.T) {
	r := Report{Readiness: Blocked, Change: NotCompared, NotSupplied: []string{"[x](http://canary)"}}
	for i := range 3 * maxItems {
		r.Blockers.add(Item{Side: "source", Node: i + 1, Type: "aws_vpc", Reasons: []string{"a|b\n# <img> @team `code`"}})
	}
	var out bytes.Buffer
	if err := r.Render(&out, "markdown"); err != nil {
		t.Fatal(err)
	}
	text := out.String()
	for _, active := range []string{"](", "<img", "@", "`", "a|b", "\n# <"} {
		if strings.Contains(text, active) {
			t.Errorf("active Markdown %q in %s", active, text)
		}
	}
	if strings.Count(text, "- source node ") != maxItems || !strings.Contains(text, "- 40 more in the JSON report") {
		t.Fatal(text)
	}
}

// The states of the other side are numbered separately, and may be reordered.
func TestCrossSideOwnersAreMatchedByLineage(t *testing.T) {
	conflicted := func(lineages []string, owners ...int) migration.Report {
		n := node(1, "a", "cross_state_conflict")
		n.States, n.OtherStates = []int{1}, owners
		r := report(6, []string{"cross_state_conflict"}, n)
		r.Observation = &migration.Observation{Lineages: []string{"own"}, Claims: []migration.Claim{}}
		r.Destination.Observation = &migration.Observation{Lineages: lineages, Claims: []migration.Claim{}}
		return r
	}
	old := conflicted([]string{"x", "y"}, 1)
	for _, tc := range []struct {
		name   string
		now    migration.Report
		added  int
		limits int
	}{
		{"reordered", conflicted([]string{"y", "x"}, 2), 0, 0},
		{"replaced", conflicted([]string{"x", "y"}, 2), 1, 0},
		{"another", conflicted([]string{"x", "y"}, 1, 2), 1, 0},
		{"unidentified", conflicted([]string{"", "y"}, 1), 0, 1},
	} {
		r := Assess(Input{Current: tc.now, Previous: &old, Gates: []string{"new-blockers"}})
		if r.New.Count != tc.added || len(r.Limits) != tc.limits || (r.Gates[0].Result == Pass) != (tc.added+tc.limits == 0) {
			t.Errorf("%s: %+v %+v %+v", tc.name, r.New, r.Limits, r.Gates)
		}
	}
}

func TestOmittedClaimsAreNotEvaluable(t *testing.T) {
	review := func(omitted int) migration.Report {
		r := report(6, []string{"state_only"}, node(1, "a", "managed"))
		r.Observation = &migration.Observation{ClaimsOmitted: omitted}
		if omitted == 0 {
			r.Observation.Claims = []migration.Claim{{Reason: "state_only", Subject: "x", Detail: "y"}}
		}
		return r
	}
	for _, tc := range [][2]int{{200000, 200000}, {200000, 0}, {0, 200000}} {
		old := review(tc[0])
		r := Assess(Input{Current: review(tc[1]), Previous: &old, Gates: []string{"new-blockers", "unreviewed-changes"}})
		if r.Change != Unknown || r.Gates[0].Result != NotEvaluable || r.Gates[1].Result != NotEvaluable ||
			!slices.ContainsFunc(r.Limits, func(c Change) bool { return c.Kind == "too_many_findings" && c.Count == 200000 }) || r.Blockers.Count != 1 {
			t.Errorf("%v: %+v", tc, r)
		}
	}
}
