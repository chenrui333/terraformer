// SPDX-License-Identifier: Apache-2.0
package cmd

import (
	"bytes"
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/internal/inventory"
)

type inventoryFailedWriter struct{ short bool }

func (w inventoryFailedWriter) Write(b []byte) (int, error) {
	if w.short {
		return len(b) / 2, nil
	}
	return 0, errors.New("private-output-detail")
}

func TestInventoryOutputFailure(t *testing.T) {
	for _, mode := range []string{"canceled", "short", "failed"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			cmd := newInventoryCmd(func(_ context.Context, _, region string, kinds []string) (inventory.Snapshot, error) {
				if mode == "canceled" {
					cancel()
				}
				return inventory.Snapshot{Version: 1, Provider: "aws", Account: "123456789012", Region: region, Collections: []inventory.Collection{{Type: kinds[0], Status: inventory.Complete, Resources: []inventory.Resource{}}}}, nil
			}, nil, nil, nil)
			var buf bytes.Buffer
			if mode == "canceled" {
				cmd.SetOut(&buf)
			} else {
				cmd.SetOut(inventoryFailedWriter{short: mode == "short"})
			}
			cmd.SilenceUsage = true
			cmd.SilenceErrors = true
			cmd.SetArgs([]string{"aws", "--region=us-west-2", "--types=aws_vpc"})
			err := cmd.ExecuteContext(ctx)
			if err == nil || strings.Contains(err.Error(), "private-output-detail") || buf.Len() != 0 {
				t.Fatalf("unexpected result: %v, %q", err, buf.String())
			}
		})
	}
}

func TestInventoryOptIn(t *testing.T) {
	const kind = "aws_ecs_service"
	for _, tc := range []struct {
		flags       []string
		links, tags int
	}{
		{nil, 0, 0},
		{[]string{"--ecs-config-links=false"}, 0, 0},
		{[]string{"--ecs-config-links"}, 1, 0},
		{[]string{"--ecs-config-links", "--snapshot-version=2"}, 2, 0},
		{[]string{"--inspect-managers=false"}, 0, 0},
		{[]string{"--inspect-managers"}, 0, 1},
		{[]string{"--inspect-managers", "--snapshot-version=2"}, 0, 2},
	} {
		direct := func(_ context.Context, _, region string, kinds []string) (inventory.Snapshot, error) {
			return inventory.Snapshot{Version: 1, Provider: "aws", Account: "123456789012", Region: region, Collections: []inventory.Collection{{Type: kinds[0], Status: inventory.Complete, Resources: []inventory.Resource{}}}}, nil
		}
		denied := errors.New("projected read denied")
		project := func(want int) enrichedReader {
			return func(_ context.Context, profile, region string, kinds []string, version int) (inventory.Snapshot, error) {
				if version != want || profile != "audit" || region != "us-west-2" || len(kinds) != 1 || kinds[0] != kind {
					t.Fatalf("unexpected projected scope: %s %s %v v%d", profile, region, kinds, version)
				}
				return inventory.Snapshot{}, denied
			}
		}
		cmd := newInventoryCmd(direct, direct, project(tc.links), project(tc.tags))
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SilenceUsage, cmd.SilenceErrors = true, true
		cmd.SetArgs(append([]string{"aws", "--region=us-west-2", "--profile=audit", "--types=" + kind}, tc.flags...))
		err := cmd.Execute()
		if tc.links+tc.tags == 0 {
			if err != nil || !strings.Contains(out.String(), `"status":"complete"`) {
				t.Fatal(out.String(), err)
			}
		} else if !errors.Is(err, denied) || out.Len() != 0 {
			t.Fatalf("projected read failed open: %v %s", err, out.String())
		}
	}
}

func TestInventoryWithoutOutputFiles(t *testing.T) {
	t.Chdir(t.TempDir())
	var buf bytes.Buffer
	cmd := newInventoryCmd(func(_ context.Context, _, region string, kinds []string) (inventory.Snapshot, error) {
		return inventory.Snapshot{Version: 1, Provider: "aws", Account: "123456789012", Region: region, Collections: []inventory.Collection{{Type: kinds[0], Status: inventory.Denied, Resources: []inventory.Resource{}}}}, nil
	}, nil, nil, nil)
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
