// SPDX-License-Identifier: Apache-2.0

package migration

import (
	"slices"
	"testing"

	"github.com/chenrui333/terraformer/internal/adoption"
	"github.com/chenrui333/terraformer/internal/comparison"
	"github.com/chenrui333/terraformer/internal/inventory"
	"github.com/chenrui333/terraformer/internal/relationships"
)

// Queues have no state identity. Another finding must not hide that, and a
// state-only object of the same status must not spread to observed rows.
func TestUnsupportedAlongsideOtherFindings(t *testing.T) {
	const kind = "aws_sqs_queue"
	s := inventory.Snapshot{Version: 1, Provider: "aws", Account: "111111111111", Region: "us-east-1", Collections: []inventory.Collection{
		{Type: kind, Status: inventory.Complete, Resources: []inventory.Resource{{ID: "a", Ownership: "account"}, {ID: "b", Ownership: "unknown"}}},
	}}
	if err := s.Normalize(); err != nil {
		t.Fatal(err)
	}
	graph, err := relationships.BuildMigration([]inventory.Snapshot{s})
	if err != nil {
		t.Fatal(err)
	}
	unmatched := adoption.Finding{Type: kind, Coverage: inventory.Complete, Status: "unsupported"}
	diff := comparison.Report{Findings: []comparison.Finding{{Type: kind, Left: 1, Field: "presence", Kind: "drift"}}}
	r, err := Review(s, graph, &adoption.Report{Findings: []adoption.Finding{unmatched}}, diff, "", false)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"missing_destination", "unsupported"}; !slices.Equal(r.Nodes[0].Reasons, want) {
		t.Errorf("want %v, got %v", want, r.Nodes[0].Reasons)
	}
	if want := []string{"unknown_ownership", "unsupported"}; !slices.Equal(r.Nodes[1].Reasons, want) {
		t.Errorf("want %v, got %v", want, r.Nodes[1].Reasons)
	}

	stateOnly := unmatched
	stateOnly.Owners = []adoption.Owner{{State: 1}}
	managed := adoption.Finding{Type: kind, Item: 1, Coverage: inventory.Complete, Status: "managed", Owners: []adoption.Owner{{State: 1}}}
	r, err = Review(s, graph, &adoption.Report{Findings: []adoption.Finding{managed, stateOnly}}, comparison.Report{}, "", false)
	if err != nil {
		t.Fatal(err)
	}
	if r.ExitCode != 6 || slices.Contains(r.Nodes[0].Reasons, "unsupported") || !slices.Contains(r.Reasons, "unsupported") {
		t.Fatalf("state-only finding changed an observed row: %+v", r)
	}
}
