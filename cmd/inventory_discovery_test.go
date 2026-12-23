// SPDX-License-Identifier: Apache-2.0
package cmd

import (
	"bytes"
	"context"
	"os"
	"testing"

	"github.com/chenrui333/terraformer/internal/inventory"
)

func TestInventoryWithoutOutputFiles(t *testing.T) {
	t.Chdir(t.TempDir())
	var buf bytes.Buffer
	cmd := newInventoryCmd(func(_ context.Context, _, region string, kinds []string) (inventory.Snapshot, error) {
		return inventory.Snapshot{Version: 1, Provider: "aws", Account: "123456789012", Region: region, Collections: []inventory.Collection{{Type: kinds[0], Status: inventory.Denied, Resources: []inventory.Resource{}}}}, nil
	})
	cmd.SetOut(&buf)
	cmd.SilenceUsage = true
	cmd.SilenceErrors = true
	cmd.SetArgs([]string{"aws", "--region=us-west-2", "--types=aws_vpc"})
	if cmd.Execute() == nil {
		t.Fatal("denied inventory appeared complete")
	}
	got, err := inventory.Read(&buf)
	if err != nil || got.Region != "us-west-2" || got.Collections[0].Status != inventory.Denied {
		t.Fatalf("wrong inventory: %+v, %v", got, err)
	}
	if entries, err := os.ReadDir("."); err != nil || len(entries) != 0 {
		t.Fatalf("unexpected files: %v, %v", entries, err)
	}
}
