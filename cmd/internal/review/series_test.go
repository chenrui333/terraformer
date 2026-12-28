// SPDX-License-Identifier: Apache-2.0

package review

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/internal/assurance"
)

// outcomes describes the findings that are not simply new or recurring.
func outcomes(p *assurance.Progress) string {
	var list []string
	for _, f := range p.Findings {
		if f.State != assurance.FindingNew && f.State != assurance.FindingRecurring {
			list = append(list, fmt.Sprintf("%s:%s:%s", f.Side, f.Reason, f.State))
		}
	}
	return strings.Join(list, " ")
}

// listed turns a manifest with a previous review into one with older ones too.
func listed(t *testing.T, w *world, reviews ...string) string {
	t.Helper()
	path := w.manifest(reviews[len(reviews)-1])
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var m object
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatal(err)
	}
	m["history"] = reviews[:len(reviews)-1]
	return evidence{t, filepath.Dir(path)}.write("canary-listed.json", m)
}

// The first review has drift and a resource with two owners. Whatever happens
// later, neither may count as solved while evidence for it is missing.
func TestSeriesNeedsEvidenceToSolve(t *testing.T) {
	broken := func(day string) *world {
		w := newWorld(t, day)
		resources(w.right)[0]["config"].(object)["cidr"] = "10.99.7.0/24"
		w.leftStates = append(w.leftStates, state("second", leftIDs[1]))
		return w
	}
	// Merging the state away needs a review that still lists it.
	fixed := func(day string) *world {
		w := newWorld(t, day)
		w.leftStates = append(w.leftStates, state("second"))
		return w
	}
	deny := func(s object) { s["collections"].([]object)[0]["status"] = "incomplete" }
	const drift, owners = "configuration_drift", "duplicate_ownership"
	for _, tc := range []struct {
		name  string
		later []func(day string) *world
		want  map[string]string
	}{
		{"solved", []func(string) *world{fixed, fixed}, map[string]string{drift: "solved", owners: "solved"}},
		{"solved, then unreadable", []func(string) *world{fixed, func(day string) *world { w := fixed(day); deny(w.right); return w }},
			// Neither side of a pair says enough about the resource.
			map[string]string{drift: "unverified", owners: "unverified"}},
		{"solved, then the state is not listed", []func(string) *world{fixed, func(day string) *world { return newWorld(t, day) }},
			// It held nothing by then.
			map[string]string{drift: "solved", owners: "solved"}},
		{"never solved, the state is not listed", []func(string) *world{func(day string) *world { return newWorld(t, day) }, func(day string) *world { return newWorld(t, day) }},
			map[string]string{drift: "unverified", owners: "unverified"}},
		{"the state is listed again", []func(string) *world{func(day string) *world { return newWorld(t, day) }, fixed},
			map[string]string{drift: "solved", owners: "solved"}},
		{"back again", []func(string) *world{fixed, broken}, map[string]string{drift: "returned", owners: "returned"}},
		{"unreadable, then back", []func(string) *world{func(day string) *world { w := fixed(day); deny(w.right); return w }, broken},
			map[string]string{drift: "recurring", owners: "recurring"}},
		{"source gone", []func(string) *world{fixed, func(day string) *world { w := fixed(day); w.left = snapshot(leftAccount, day, leftIDs[1]); return w }},
			map[string]string{drift: "resource_gone", owners: "solved"}},
		{"source gone from an incomplete scan", []func(string) *world{fixed, func(day string) *world {
			w := fixed(day)
			w.left = snapshot(leftAccount, day, leftIDs[1])
			deny(w.left)
			return w
		}}, map[string]string{drift: "unverified", owners: "unverified"}},
		{"accepted by the mapping", []func(string) *world{fixed, func(day string) *world {
			w := fixed(day)
			resources(w.right)[0]["config"].(object)["cidr"] = "10.99.7.0/24"
			w.expected = object{"field": "cidr", "left": "10.99.0.0/16", "right": "10.99.7.0/24"}
			return w
		}}, map[string]string{drift: "accepted", owners: "solved"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reviews := []string{broken("2027-03-07").private()}
			reviews = append(reviews, tc.later[0]("2027-03-08").private())
			now := tc.later[1]("2027-03-10")
			path := listed(t, now, reviews...)
			r := decodeReport(t, run(t, 0, "assess", "--as-of", asOf, "--manifest", path))
			got := make(map[string]string)
			for _, f := range r.Progress.Findings {
				if f.Side == "source" && tc.want[f.Reason] != "" {
					got[f.Reason] = f.State
				}
			}
			if len(got) != len(tc.want) || got[drift] != tc.want[drift] || got[owners] != tc.want[owners] {
				t.Errorf("got %v, want %v\n%+v", got, tc.want, r.Progress.Findings)
			}
			// The last two reviews agree that nothing is wrong, because both lack the state.
			forgotten := tc.name == "never solved, the state is not listed"
			if lost := slices.ContainsFunc(r.Limits, func(c assurance.Change) bool { return c.Kind == "state_no_longer_supplied" && c.Side == "source" }); lost != forgotten ||
				forgotten && (r.Readiness != "incomplete" || r.Plan.EvidenceComplete || r.Progress.Reviews[2].EvidenceComplete) {
				t.Errorf("readiness %s, limits %+v, %+v", r.Readiness, r.Limits, r.Progress.Reviews)
			}
			// Old evidence proves nothing, however complete it is.
			r = decodeReport(t, run(t, 0, "assess", "--as-of", "2027-04-10T12:00:00Z", "--max-age", "24h", "--manifest", path))
			for _, f := range r.Progress.Findings {
				if slices.Contains([]string{"solved", "accepted", "resource_gone"}, f.State) {
					t.Errorf("an old scan settled %+v", f)
				}
			}
			for _, format := range []string{"markdown", "html"} {
				run(t, 0, "assess", "--as-of", asOf, "--manifest", path, "--format", format) // run looks for identities
			}
		})
	}
}

// Every problem of the first review is still there in the second one, but some
// evidence is not. Whatever a gap hides must not look solved or gone.
func TestGapsNeverSolveAnything(t *testing.T) {
	collections := func(s object) []object { return s["collections"].([]object) }
	gaps := map[string]func(w *world){
		"nothing missing": func(*world) {},
		"source denied": func(w *world) {
			collections(w.left)[0]["status"], collections(w.left)[0]["resources"] = "denied", []object{}
		},
		"source partly": func(w *world) {
			collections(w.left)[0]["status"], collections(w.left)[0]["resources"] = "incomplete", resources(w.left)[:1]
		},
		"destination": func(w *world) {
			collections(w.right)[0]["status"], collections(w.right)[0]["resources"] = "unavailable", []object{}
		},
		"destination part":  func(w *world) { collections(w.right)[0]["status"] = "incomplete" },
		"first state":       func(w *world) { w.leftStates = w.leftStates[1:] },
		"last state":        func(w *world) { w.leftStates = w.leftStates[:len(w.leftStates)-1] },
		"destination state": func(w *world) { w.rightStates = nil },
		"all states":        func(w *world) { w.leftStates, w.rightStates = nil, nil },
		"lineages":          func(w *world) { w.noLineage = true },
		"contexts":          func(w *world) { w.leftContext, w.rightContext = nil, nil },
		"decisions":         func(w *world) { w.rules = nil },
		"pairs":             func(w *world) { w.pairs, w.queues = []string{ghosts[0], ghosts[1]}, false },
		"all but one pair":  func(w *world) { w.pairs, w.queues = w.pairs[:2], false },
	}
	for _, c := range injections {
		if c.name == "stale scan" || c.name == "future scan" || c.name == "stale context" || c.name == "undated scan" {
			continue // the age of a scan is not a finding
		}
		ids := []int{0, 1}[:c.max]
		first := newWorld(t, "2027-03-08")
		c.inject(first, ids...)
		if first.noDestinationEvidence || len(first.leftStates) == 0 {
			continue
		}
		reviews := []string{first.private()}
		for name, hide := range gaps {
			gap := func(day string) *world {
				w := newWorld(t, day)
				c.inject(w, ids...)
				hide(w)
				return w
			}
			now := gap("2027-03-10")
			if now.crossBound && len(now.rightStates) == 0 {
				continue // that state makes the claim
			}
			check := func(when, path string) bool {
				var out strings.Builder
				if code, diagnostic := execute(&out, "assess", "--as-of", asOf, "--manifest", path); code != 0 {
					if name == "nothing missing" {
						t.Fatalf("%s: %s", c.name, diagnostic)
					}
					return false // this combination is rejected
				}
				r := decodeReport(t, out.String())
				if r.Resolved.Count > 0 {
					t.Errorf("%s, %s missing%s: resolved %+v", c.name, name, when, r.Resolved.Items)
				}
				for _, f := range r.Progress.Findings {
					if f.State != assurance.FindingNew && f.State != assurance.FindingRecurring && f.State != assurance.FindingUnverified {
						t.Errorf("%s, %s missing%s: %s %s node %d is %s", c.name, name, when, f.Side, f.Reason, f.Node, f.State)
					}
				}
				return true
			}
			// Evidence that was lost earlier is still lost, although the last two reviews agree.
			if check("", now.manifest(reviews[0])) {
				check(" twice", listed(t, now, reviews[0], gap("2027-03-09").private()))
			}
		}
	}
}

func TestSeriesOrder(t *testing.T) {
	first, second := newWorld(t, "2027-03-07").private(), newWorld(t, "2027-03-08").private()
	reused := newWorld(t, "2027-03-08").private()
	now := newWorld(t, "2027-03-10")
	other := now.region("us-east-1", leftIDs...)
	other["account"] = "333333333333"
	foreign := evidence{t, t.TempDir()}
	path := foreign.write("canary-foreign.json", object{"version": 1,
		"source":      object{"inventory": filepath.Base(foreign.write("canary-l.json", other))},
		"destination": object{"inventory": filepath.Base(foreign.write("canary-r.json", now.right))}})
	private := filepath.Join(foreign.dir, "canary-private.json")
	run(t, 0, "assess", "--as-of", asOf, "--manifest", path, "--private-report", private)
	for _, tc := range []struct {
		name    string
		reviews []string
		message string
	}{
		{"wrong order", []string{second, first}, "manifest previous: review 2 has an older scan than review 1; list the reviews from the oldest to the newest"},
		{"wrong order in history", []string{second, first, second}, "manifest history, entry 2: review 2 has an older scan than review 1"},
		{"another account", []string{first, private}, "reviews 1 and 2 cover different accounts, regions or partitions"},
		{"another account later", []string{first, second, private}, "reviews 2 and 3 cover different accounts, regions or partitions"},
	} {
		if out := run(t, 1, "assess", "--as-of", asOf, "--manifest", listed(t, now, tc.reviews...)); !strings.Contains(out, tc.message) {
			t.Errorf("%s: %s", tc.name, out)
		}
		args := []string{"migration-diff", "--after", tc.reviews[len(tc.reviews)-1]}
		for _, review := range append([]string{first}, tc.reviews[:len(tc.reviews)-1]...) {
			args = append(args, "--before", review)
		}
		if out := run(t, 1, args...); !strings.Contains(out, "review") || !strings.Contains(out, "older scan") && !strings.Contains(out, "different accounts") {
			t.Errorf("%s: %s", tc.name, out)
		}
	}
	// A scan that was assessed twice is not out of order, but it proves nothing new.
	r := decodeReport(t, run(t, 0, "assess", "--as-of", asOf, "--manifest", listed(t, now, first, second, reused)))
	if n := len(r.Progress.Reviews); n != 4 || r.Progress.Reviews[2].Comparable || !r.Progress.Reviews[1].Comparable || !r.Progress.Reviews[3].Comparable {
		t.Errorf("%+v", r.Progress.Reviews)
	}
	if out := run(t, 1, "assess", "--manifest", evidence{t, t.TempDir()}.write("m.json", `{"version":1,"source":{"inventory":"a"},"destination":{"inventory":"b"},"history":["c"]}`)); !strings.Contains(out, "manifest history: requires previous") {
		t.Error(out)
	}
}

// migration-diff follows the same series from the private reports alone.
func TestDiffSeries(t *testing.T) {
	first := newWorld(t, "2027-03-07")
	resources(first.right)[0]["config"].(object)["cidr"] = "10.99.7.0/24"
	a, b, c := first.private(), newWorld(t, "2027-03-08").private(), newWorld(t, "2027-03-09").private()
	args := []string{"migration-diff", "--before", a, "--before", b, "--after", c}
	type series struct {
		Events []object            `json:"events"`
		Series *assurance.Progress `json:"series"`
	}
	read := func(out string) (s series) {
		t.Helper()
		if err := json.Unmarshal([]byte(out), &s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	redacted := run(t, 0, args...) // looks for identities
	s := read(redacted)
	if len(s.Series.Reviews) != 3 || outcomes(s.Series) != "source:configuration_drift:solved destination:configuration_drift:solved" {
		t.Errorf("%s", redacted)
	}
	if again := run(t, 0, args...); again != redacted {
		t.Error("the same reviews give another report")
	}
	// The events and the exit code describe the last two reviews, as before.
	if pair := read(run(t, 0, "migration-diff", "--before", b, "--after", c)); pair.Series != nil || fmt.Sprint(pair.Events) != fmt.Sprint(s.Events) {
		t.Errorf("%+v", pair)
	}
	// A second owner that vanished with its state is no solution.
	claimed := newWorld(t, "2027-03-07")
	claimed.leftStates = append(claimed.leftStates, state("second", leftIDs...))
	if events := run(t, 0, "migration-diff", "--before", claimed.private(), "--after", b); strings.Contains(events, "blocker_resolved") {
		t.Errorf("resolved without the state that made the claim: %s", events)
	}
	var out strings.Builder
	if code, diagnostic := execute(&out, append(args, "--show-identities")...); code != 0 || diagnostic != "" || !strings.Contains(out.String(), leftKey) {
		t.Errorf("exit %d: %s %s", code, diagnostic, out.String())
	}
}

// The file was written by the released v0.21.0 binary, from the evidence of
// newWorld with drift in one pair and a second state that owns one resource.
func TestReleasedPrivateReviewStaysReadable(t *testing.T) {
	const released = "testdata/private-v0.21.0.json"
	old, err := filepath.Abs(released)
	if err != nil {
		t.Fatal(err)
	}
	middle, now := newWorld(t, "2027-03-09"), newWorld(t, "2027-03-10")
	middle.leftStates = append(middle.leftStates, state("second"))
	r := decodeReport(t, run(t, 0, "assess", "--as-of", asOf, "--manifest", listed(t, now, old, middle.private())))
	want := "source:configuration_drift:solved source:duplicate_ownership:solved source:manual_migration:solved destination:configuration_drift:solved"
	if got := outcomes(r.Progress); got != want {
		t.Errorf("got %s", got)
	}
	r = decodeReport(t, run(t, 0, "assess", "--as-of", asOf, "--manifest", middle.manifest(old)))
	if r.Resolved.Count != 3 || r.Unconfirmed.Count != 0 || r.Blockers.Count != 0 {
		t.Errorf("%+v, %+v", r.Resolved, r.Unconfirmed)
	}
}
