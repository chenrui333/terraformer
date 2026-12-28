// SPDX-License-Identifier: Apache-2.0

package assurance

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	pairs "github.com/chenrui333/terraformer/internal/comparison"
	"github.com/chenrui333/terraformer/internal/migration"
)

// Nothing constrains the text of an old file, so only known words may leave it.
func TestSeriesCopiesNoText(t *testing.T) {
	review := func(day int, nodes ...migration.Node) migration.Report {
		r := report(2, []string{"configuration_drift"}, nodes...)
		for _, side := range []*migration.Report{&r, r.Destination} {
			side.Observation = &migration.Observation{Account: "111111111111", Region: "us-east-1", Partition: "aws", Completed: time.Date(2027, 3, day, 0, 0, 0, 0, time.UTC)}
			side.Coverage = []migration.Coverage{{Type: "aws_vpc", Source: "complete", Destination: "complete"}}
		}
		r.Destination.Nodes, r.Destination.Reasons = []migration.Node{node(1, "other", "managed")}, []string{"managed"}
		return r
	}
	old := review(1, node(1, "canary-gone", "configuration_drift", "canary-from-file"), node(2, "canary-kept", "external"))
	now := review(2, node(1, "canary-kept", "configuration_drift"))
	in := Input{Current: now, History: NewSeries(), AsOf: time.Date(2027, 3, 2, 12, 0, 0, 0, time.UTC)}
	previous, err := migration.IndexReview(old)
	if err != nil {
		t.Fatal(err)
	}
	current, err := migration.IndexReview(now)
	if err != nil {
		t.Fatal(err)
	}
	in.Indexed = &current
	if err := errors.Join(in.History.Add(previous, in.Supplied, false), in.Order()); err != nil {
		t.Fatal(err)
	}
	r := Assess(in)
	states := make(map[string]string)
	for _, f := range r.Progress.Findings {
		states[f.Reason+" "+f.State] = f.Type
	}
	if len(states) != 3 || states["configuration_drift resource_gone"] != "aws_vpc" || states["external solved"] != "aws_vpc" || states["configuration_drift new"] != "aws_vpc" {
		t.Errorf("%+v", r.Progress.Findings)
	}
	for _, format := range []string{"json", "markdown", "html"} {
		var out bytes.Buffer
		if err := r.Render(&out, format); err != nil || strings.Contains(out.String(), "canary") || strings.Contains(out.String(), "111111111111") {
			t.Errorf("%s: %v %s", format, err, out.String())
		}
	}
}

// Every source resource of a mapped pair disappears. Each finding of the
// destination then looks for its own claim, which must not read all of them.
func TestManyDisappearedPairs(t *testing.T) {
	review := func(day, count int, gone bool) migration.PrivateReview {
		r := report(0, []string{"managed"})
		r.Impact, r.Destination.Reasons = []int{}, []string{"managed"}
		accounts := [2]string{"111111111111", "222222222222"}
		for i, side := range []*migration.Report{&r, r.Destination} {
			side.Observation = &migration.Observation{Account: accounts[i], Region: "us-east-1", Partition: "aws",
				Completed: time.Date(2027, 3, day, 0, 0, 0, 0, time.UTC), Claims: []migration.Claim{}}
			side.Coverage = []migration.Coverage{{Type: "aws_vpc", Source: "complete", Destination: "complete"}}
			for item := 1; item <= count; item++ {
				n := node(item, "", "managed")
				n.Key = fmt.Sprintf("aws/%s/us-east-1/aws_vpc/%08d", accounts[i], item)
				if gone && i == 0 && item > 1 {
					continue
				}
				if gone && i == 1 && item > 1 {
					n.Reasons, n.Blocked = []string{"unexpected_destination"}, true
					r.Changes = append(r.Changes, migration.Change{Type: "aws_vpc", Right: item, Field: "presence", Kind: "drift"})
					side.Observation.Claims = append(side.Observation.Claims, migration.Claim{Reason: "unexpected_destination", Node: item, Subject: fmt.Sprint(item), Detail: "other"})
				} else if i == 0 {
					r.Matches = append(r.Matches, pairs.Match{Type: "aws_vpc", Left: item, Right: item})
				}
				side.Nodes = append(side.Nodes, n)
			}
		}
		indexed, err := migration.IndexReview(r)
		if err != nil {
			t.Fatal(err)
		}
		return indexed
	}
	duration := func(count int) time.Duration {
		best := time.Hour
		for range 3 {
			s := NewSeries()
			if err := s.Add(review(1, count, false), [2]map[string]bool{}, false); err != nil {
				t.Fatal(err)
			}
			last := review(2, count, true)
			start := time.Now()
			if err := s.Add(last, [2]map[string]bool{}, false); err != nil {
				t.Fatal(err)
			}
			best = min(best, time.Since(start))
			if got := s.Progress(false).count(FindingNew); got != count-1 {
				t.Fatalf("%d new findings", got)
			}
		}
		return best
	}
	small, large := duration(5000), duration(20000)
	t.Logf("5,000 pairs: %s; 20,000: %s", small, large)
	// Four times the work, with room for a busy machine. Squared, it is 16.
	if large > 10*small {
		t.Errorf("5,000 pairs take %s, but 20,000 take %s", small, large)
	}
}
