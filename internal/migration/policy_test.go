// SPDX-License-Identifier: Apache-2.0

package migration

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/chenrui333/terraformer/internal/inventory"
	"github.com/chenrui333/terraformer/internal/relationships"
)

func TestPolicyEvidence(t *testing.T) {
	const key = "aws/111111111111/us-east-1/aws_vpc/vpc-11111111"
	const rule = `{"side":"source","partition":"aws","key":"` + key + `","classification":"retained","owner":"private-team","reason":"private-reason","expires":"2027-03-04","reference":"private-ticket"}`
	graph, err := relationships.BuildMigration([]inventory.Snapshot{{Version: 1, Provider: "aws", Account: "111111111111", Region: "us-east-1", Collections: []inventory.Collection{
		{Type: "aws_vpc", Status: inventory.Complete, Resources: []inventory.Resource{{ID: "vpc-11111111", Ownership: "account"}}},
	}}})
	if err != nil || graph.Nodes.Key(0) != key {
		t.Fatalf("%v: %v", graph, err)
	}
	snap := inventory.Snapshot{Region: "us-east-1", Collections: []inventory.Collection{{Type: "aws_vpc", Status: inventory.Complete}}}
	makeSide := func() Report {
		return Report{Version: 1, Observation: &Observation{Account: "111111111111", Partition: "aws", Region: "us-east-1", Completed: time.Date(2027, 3, 3, 0, 0, 0, 0, time.UTC)}, Nodes: []Node{{Number: 1, Key: key, Type: "aws_vpc", Item: 1, Reasons: []string{"duplicate_ownership", "configuration_drift"}, Blocked: true}}, Edges: []Edge{{From: 1, To: 1}}, Impact: []int{1}, ExitCode: 6, Reasons: []string{"duplicate_ownership"}, Coverage: []Coverage{{Type: "aws_vpc", Source: "complete", Destination: "complete"}}}
	}
	run := func(declarations string, show bool) (Report, error) {
		r, d := makeSide(), makeSide()
		r.Changes, d.Changes = []Change{}, []Change{}
		r.Version = 2
		r.Destination = &d
		if !show {
			r.Nodes[0].Key = ""
			d.Nodes[0].Key = ""
			r.Observation = nil
			d.Observation = nil
		}
		err := r.ApplyPolicy(strings.NewReader(`{"version":1,"declarations":[`+declarations+`]}`), time.Date(2027, 3, 4, 23, 59, 0, 0, time.UTC), snap, snap, graph, graph, show)
		return r, err
	}
	for _, tc := range []struct {
		rules, status string
		code          int
	}{
		{rule, "active", 6}, {rule + "," + rule, "ambiguous", 6}, {strings.Replace(rule, "2027-03-04", "2027-03-03", 1), "expired", 6}, {strings.Replace(rule, "aws/111", "aws/222", 1), "unmatched", 3}, {strings.Replace(rule, `"partition":"aws"`, `"partition":"aws-cn"`, 1), "unverified", 3},
	} {
		r, err := run(tc.rules, false)
		if err != nil {
			t.Fatal(err)
		}
		if r.Decisions[0].Status != tc.status || r.ExitCode != tc.code || !slices.Contains(r.Reasons, "duplicate_ownership") || !slices.Contains(r.Nodes[0].Reasons, "configuration_drift") || len(r.Edges) != 1 || len(r.Impact) != 1 {
			t.Fatalf("lost evidence: %+v", r)
		}
		for _, format := range []string{"json", "markdown", "summary"} {
			var buf bytes.Buffer
			if err := r.Render(&buf, format); err != nil || strings.Contains(buf.String(), "private-") || strings.Contains(buf.String(), key) || !strings.Contains(buf.String(), tc.status) {
				t.Fatalf("unsafe policy rendering %v: %s", err, buf.String())
			}
		}
	}
	missing := strings.Replace(rule, "aws/111", "aws/222", 1)
	wrong := strings.Replace(rule, `"partition":"aws"`, `"partition":"aws-cn"`, 1)
	for _, d := range []string{missing, wrong} {
		r, err := run(d+","+d, false)
		if err != nil || r.ExitCode != 3 || !slices.Contains(r.Reasons, "policy_ambiguous") {
			t.Errorf("duplicate hid evidence gap: %v %+v", err, r)
		}
	}
	for _, malformed := range []string{strings.Replace(rule, "retained", "ignore", 1), strings.Replace(rule, "private-team", " ", 1), strings.Replace(rule, "2027-03-04", "never", 1)} {
		if _, err := run(malformed, false); err == nil {
			t.Fatal("invalid declaration accepted")
		}
	}
	prior, err := run(rule, true)
	if err != nil {
		t.Fatal(err)
	}
	now, err := run(strings.Replace(rule, "private-team", "new-team", 1), true)
	if err != nil {
		t.Fatal(err)
	}
	now.Edges = []Edge{}
	now.Observation.Completed = now.Observation.Completed.AddDate(0, 0, 1)
	now.Destination.Observation.Completed = now.Observation.Completed
	encode := func(r Report) *bytes.Reader {
		data, e := json.Marshal(r)
		if e != nil {
			t.Fatal(e)
		}
		return bytes.NewReader(data)
	}
	changes, err := Diff(encode(prior), encode(now), false)
	if err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"policy_changed", "dependencies_changed", "recurring_blocker"} {
		if !slices.ContainsFunc(changes.Events, func(e Event) bool { return e.Kind == kind }) {
			t.Fatalf("lost %s: %+v", kind, changes)
		}
	}
}
