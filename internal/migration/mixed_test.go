// SPDX-License-Identifier: Apache-2.0

package migration

import (
	"os"
	"slices"
	"testing"

	"github.com/chenrui333/terraformer/internal/adoption"
	"github.com/chenrui333/terraformer/internal/comparison"
	"github.com/chenrui333/terraformer/internal/inventory"
	"github.com/chenrui333/terraformer/internal/relationships"
)

func TestMixedWorkspaceConflict(t *testing.T) {
	const root = "../adoption/testdata/workspaces/"
	load := func(name string) (inventory.Snapshot, relationships.Report) {
		f, err := os.Open(root + name + ".json")
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		s, err := inventory.Read(f)
		if err != nil {
			t.Fatal(err)
		}
		g, err := relationships.BuildMigration([]inventory.Snapshot{s})
		if err != nil {
			t.Fatal(err)
		}
		return s, g
	}
	east, left := load("east")
	west, right := load("west")
	var inputs adoption.StateInputs
	states := []string{root + "platform.json", root + "application.json"}
	source, err := inputs.Compare(east, states, nil, nil, root+"workspaces.json")
	if err != nil {
		t.Fatal(err)
	}
	target := adoption.Report{Findings: []adoption.Finding{{Type: "aws_vpc", Item: 1, Status: "managed", Coverage: inventory.Complete, Owners: []adoption.Owner{{State: 1}}}}}
	r, err := Bilateral(east, west, left, right, &source, &target, comparison.Report{}, "", false)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(r.Destination.Nodes[0].Reasons, "cross_state_conflict") {
		t.Fatalf("lost alias owner: %+v", r.Destination.Nodes[0])
	}
	if _, err = inputs.Compare(west, states, nil, nil, root+"workspaces.json"); err == nil {
		t.Fatal("accepted repeated state files")
	}
}
