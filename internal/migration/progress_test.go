// SPDX-License-Identifier: Apache-2.0

package migration

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestProgress(t *testing.T) {
	const key = "aws/111111111111/us-east-1/aws_vpc/private"
	review := func(day int) Report {
		makeSide := func() Report {
			return Report{Version: 1, Reasons: []string{}, Observation: &Observation{Account: "111111111111", Region: "us-east-1", Partition: "aws", Completed: time.Date(2026, 1, day, 0, 0, 0, 0, time.UTC), Lineages: []string{"first", "second"}}, Coverage: []Coverage{{Type: "aws_vpc", Source: "complete", Destination: "complete"}}, Nodes: []Node{{Key: key, Item: 1, Number: 1, Type: "aws_vpc", Ownership: "account", States: []int{1}, Reasons: []string{"managed"}}}}
		}
		a, b := makeSide(), makeSide()
		a.Version = 2
		a.Destination = &b
		return a
	}
	encode := func(r Report) *bytes.Reader {
		data, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		return bytes.NewReader(data)
	}
	before := review(1)
	after := review(2)
	after.Nodes[0].Number = 99
	after.Nodes[0].States = []int{2}
	slices.Reverse(after.Observation.Lineages)
	check := func(want int, event string) {
		t.Helper()
		p, err := Diff(encode(before), encode(after), false)
		if err != nil || p.ExitCode != want {
			t.Fatalf("%v %+v", err, p)
		}
		data, err := json.Marshal(p)
		if err != nil || strings.Contains(string(data), "private") || !strings.Contains(string(data), event) {
			t.Fatalf("%v %s", err, data)
		}
	}
	check(0, "")
	t.Run("field drift behind existing blocker", func(t *testing.T) {
		prev, next := review(1), review(2)
		for _, r := range []*Report{&prev, &next} {
			r.Nodes[0].Reasons = []string{"configuration_drift"}
			r.Nodes[0].Blocked = true
			r.ExitCode = 2
			r.Changes = []Change{{Type: "aws_vpc", Left: 1, Right: 1, Field: "cidr", Kind: "drift"}}
		}
		next.Changes[0].Field = "tenancy"
		p, err := Diff(encode(prev), encode(next), false)
		if err != nil || p.ExitCode != 2 || !slices.ContainsFunc(p.Events, func(e Event) bool { return e.Kind == "configuration_changed" }) {
			t.Fatalf("lost drift: %+v %v", p, err)
		}
		next.Changes[0].Field = "cidr"
		next.Nodes[0].Item = 7
		next.Changes[0].Left = 7
		if p, err = Diff(encode(prev), encode(next), false); err != nil || p.ExitCode != 0 {
			t.Fatalf("compared positions: %+v %v", p, err)
		}
		next.Changes[0].Right = 9
		if _, err = Diff(encode(prev), encode(next), false); err == nil {
			t.Fatal("accepted nonexistent destination")
		}
	})
	t.Run("report-only", func(t *testing.T) {
		next := review(2)
		next.Reasons = []string{"state_only"}
		p, err := Diff(encode(before), encode(next), false)
		if err != nil || p.ExitCode != 2 {
			t.Fatalf("ignored state-only finding: %+v %v", p, err)
		}
	})
	t.Run("opposite alias", func(t *testing.T) {
		prev, next := review(1), review(2)
		prev.Nodes[0].OtherStates = []int{1}
		next.Nodes[0].OtherStates = []int{2}
		p, err := Diff(encode(prev), encode(next), false)
		if err != nil || p.ExitCode != 2 {
			t.Fatalf("ignored changed opposite owner: %+v %v", p, err)
		}
	})
	t.Run("new owner without lineage", func(t *testing.T) {
		next := review(2)
		next.Nodes[0].Key = key + "-new"
		next.Observation.Lineages[0] = ""
		p, err := Diff(encode(before), encode(next), false)
		if err != nil || p.ExitCode != 3 {
			t.Fatalf("unverified lineage: %+v %v", p, err)
		}
	})
	after.Nodes[0].States = []int{1}
	check(2, "ownership_changed")
	after.Nodes = []Node{}
	check(2, "missing_from_complete_scan")
	after.Coverage[0].Source = "denied"
	check(3, "observation_unavailable")
	after = review(1)
	check(3, "freshness_unverified")
	after.Nodes[0].Key = ""
	if _, err := Diff(encode(before), encode(after), true); err == nil {
		t.Fatal("joined redacted node by number")
	}
}
