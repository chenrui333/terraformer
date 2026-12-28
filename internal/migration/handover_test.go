// SPDX-License-Identifier: Apache-2.0

package migration

import (
	"slices"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/internal/adoption"
	"github.com/chenrui333/terraformer/internal/comparison"
	"github.com/chenrui333/terraformer/internal/inventory"
	"github.com/chenrui333/terraformer/internal/relationships"
)

// Workspaces of one account can be merged without moving anything. An object is
// handed over only if exactly one new state owns it and nobody else claims it.
func TestHandoverWithinOneAccount(t *testing.T) {
	const account, id = "111111111111", "vpc-11111111"
	type side struct {
		status, coverage string
		owners           []adoption.Owner
		ownership        string
		unresolved       bool
	}
	one := []adoption.Owner{{State: 1, Address: "a"}}
	gone, taken := side{status: "unmanaged"}, side{status: "managed", owners: one}
	for _, tc := range []struct {
		name                string
		source, destination side
		region, mapping     string
		done                bool
	}{
		{name: "finished", source: gone, destination: taken, done: true},
		{name: "not started", source: taken, destination: gone},
		{name: "claimed twice", source: taken, destination: taken},
		{name: "nobody", source: gone, destination: gone},
		{name: "two new owners", source: gone, destination: side{status: "duplicate_owners", owners: append(one, adoption.Owner{State: 2})}},
		{name: "tainted", source: gone, destination: side{status: "managed", owners: []adoption.Owner{{State: 1, Tainted: true}}}},
		{name: "possible second claim", source: side{status: "unmanaged", unresolved: true}, destination: taken},
		{name: "possible second new claim", source: gone, destination: side{status: "managed", owners: one, unresolved: true}},
		{name: "incomplete source", source: side{status: "unmanaged", coverage: inventory.Incomplete}, destination: taken},
		{name: "incomplete destination", source: gone, destination: side{status: "managed", owners: one, coverage: inventory.Incomplete}},
		{name: "another manager", source: side{status: "unmanaged", ownership: "unknown"}, destination: taken},
		{name: "another region", source: gone, destination: taken, region: "us-west-2"},
		{name: "mapped to something else", source: gone, destination: taken,
			mapping: `{"left":{"account":"111111111111","region":"us-east-1"},"right":{"account":"111111111111","region":"us-east-1"},"pairs":[{"logical_id":"network","type":"aws_vpc","left":"vpc-11111111","right":"vpc-22222222"}]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			build := func(s side, region string) (inventory.Snapshot, relationships.Report, *adoption.Report) {
				if s.coverage == "" {
					s.coverage = inventory.Complete
				}
				if s.ownership == "" {
					s.ownership = "account"
				}
				snapshot := inventory.Snapshot{Version: 1, Provider: "aws", Account: account, Region: region, Collections: []inventory.Collection{{Type: "aws_vpc", Status: s.coverage,
					Resources: []inventory.Resource{{ID: id, Ownership: s.ownership, Config: map[string]string{"cidr": "10.0.0.0/16", "tenancy": "default", "secondary_cidrs": inventory.NotSet}}}}}}
				g, err := relationships.BuildMigration([]inventory.Snapshot{snapshot})
				if err != nil {
					t.Fatal(err)
				}
				return snapshot, g, &adoption.Report{Findings: []adoption.Finding{{Type: "aws_vpc", Item: 1, Status: s.status, Coverage: s.coverage, Ownership: s.ownership, Owners: s.owners, Unresolved: s.unresolved}}}
			}
			region := "us-east-1"
			if tc.region != "" {
				region = tc.region
			}
			a, left, owners := build(tc.source, "us-east-1")
			b, right, target := build(tc.destination, region)
			var diff comparison.Report
			var err error
			if tc.mapping == "" {
				diff, err = comparison.CompareMigration(a, b, nil)
			} else {
				diff, err = comparison.CompareMigration(a, b, strings.NewReader(tc.mapping))
			}
			if err != nil {
				t.Fatal(err)
			}
			status := owners.Findings[0].Status
			r, err := Bilateral(a, b, left, right, owners, target, diff, "", true)
			if err != nil {
				t.Fatal(err)
			}
			x, y := &r.Nodes[0], &r.Destination.Nodes[0]
			if done := r.ExitCode == 0 && !x.Blocked && !y.Blocked && slices.Contains(x.Reasons, "handed_over"); done != tc.done {
				t.Errorf("handed over %v: exit %d, %v and %v", done, r.ExitCode, x.Reasons, y.Reasons)
			}
			if tc.done && len(r.Changes) != 0 {
				t.Errorf("still asks for a pair: %+v", r.Changes)
			}
			if owners.Findings[0].Status != status {
				t.Error("changed its input")
			}
		})
	}
}
