// SPDX-License-Identifier: Apache-2.0

package migration

import (
	"bytes"
	"slices"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/internal/adoption"
	"github.com/chenrui333/terraformer/internal/comparison"
	"github.com/chenrui333/terraformer/internal/inventory"
	"github.com/chenrui333/terraformer/internal/relationships"
)

func TestBilateralOwnership(t *testing.T) {
	const kind = "aws_vpc"
	const account = "111111111111"
	snapshot := func(account string) inventory.Snapshot {
		return inventory.Snapshot{Version: 1, Provider: "aws", Account: account, Region: "us-east-1", Collections: []inventory.Collection{{Type: kind, Status: inventory.Complete, Resources: []inventory.Resource{{ID: "vpc-11111111", Ownership: "account", Config: map[string]string{"cidr": "10.0.0.0/16", "tenancy": "default"}}}}}}
	}
	const mapping = `{"left":{"account":"111111111111","region":"us-east-1"},"right":{"account":"222222222222","region":"us-east-1"},"pairs":[{"logical_id":"network","type":"aws_vpc","left":"vpc-11111111","right":"vpc-11111111"}]}`
	owner := adoption.Owner{State: 1, Address: "private-address"}
	state := func(status string, owners ...adoption.Owner) *adoption.Report {
		return &adoption.Report{Findings: []adoption.Finding{{Type: kind, Item: 1, Status: status, Coverage: inventory.Complete, Owners: owners}}}
	}
	managed := state("managed", owner)
	for _, tc := range []struct {
		name   string
		target *adoption.Report
		code   int
		reason string
	}{
		{"parallel", managed, 0, "ready_for_review"},
		{"missing", nil, 3, "state_not_supplied"},
		{"no owner", state("unmanaged"), 2, "review_ownership"},
		{"duplicate", state("duplicate_owners", owner, adoption.Owner{State: 2}), 6, "duplicate_ownership"},
		{"same physical object", managed, 6, "cross_state_conflict"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, b := snapshot(account), snapshot("222222222222")
			var diff comparison.Report
			var err error
			if tc.reason == "cross_state_conflict" {
				b = a
				diff, err = comparison.CompareMigration(a, b, nil)
			} else {
				diff, err = comparison.CompareMigration(a, b, strings.NewReader(mapping))
			}
			if err != nil {
				t.Fatal(err)
			}
			graph := func(s inventory.Snapshot) relationships.Report {
				g, e := relationships.BuildMigration([]inventory.Snapshot{s})
				if e != nil {
					t.Fatal(e)
				}
				return g
			}
			r, err := Bilateral(a, b, graph(a), graph(b), managed, tc.target, diff, "", false)
			if err != nil || r.ExitCode != tc.code || !slices.Contains(r.Destination.Nodes[0].Reasons, tc.reason) {
				t.Fatalf("%v %+v %+v", err, r, r.Destination)
			}
			if tc.code == 0 && (len(r.Matches) != 1 || r.Matches[0].Right != 1) {
				t.Fatal("missing reviewed correspondence")
			}
			for _, format := range []string{"json", "markdown", "summary"} {
				var buf bytes.Buffer
				if err := r.Render(&buf, format); err != nil || strings.Contains(buf.String(), account) || strings.Contains(buf.String(), owner.Address) || strings.Contains(buf.String(), "vpc-11111111") || tc.code != 0 && strings.Contains(buf.String(), "ready_for_review") {
					t.Errorf("%v: %s", err, buf.String())
				}
			}
		})
	}
}
