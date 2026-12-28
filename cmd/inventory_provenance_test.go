// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/internal/inventory"
)

const roleSnapshotV2 = `{"version":2,"provider":"aws","account":"123456789012","region":"global","provenance":{"partition":"aws-cn","endpoint_region":"cn-north-1","started_at":"2026-01-02T03:04:05Z","completed_at":"2026-01-02T03:04:06Z","terraformer_version":"dev","selected_types":["aws_iam_role"],"read_permissions":{"aws_iam_role":"iam:ListRoles"}},"collections":[{"type":"aws_iam_role","status":"complete","resources":[{"id":"App","ownership":"account"}]}]}`

func TestInventoryVersionSelection(t *testing.T) {
	const v1 = `{"version":1,"provider":"aws","account":"123456789012","region":"global","collections":[{"type":"aws_iam_role","status":"complete","resources":[{"id":"App","ownership":"account"}]}]}`
	for _, tc := range []struct{ flag, want string }{{"", v1}, {"1", v1}, {"2", roleSnapshotV2}, {"3", ""}} {
		source := func(raw string) inventoryReader {
			return func(context.Context, string, string, []string) (inventory.Snapshot, error) {
				if tc.want == "" {
					t.Fatal("read AWS before validating version")
				}
				return inventory.Read(strings.NewReader(raw))
			}
		}
		cmd := newInventoryCmd(source(v1), source(roleSnapshotV2), nil, nil)
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SilenceErrors, cmd.SilenceUsage = true, true
		args := []string{"aws", "--region=global", "--types=aws_iam_role"}
		if tc.flag != "" {
			args = append(args, "--snapshot-version", tc.flag)
		}
		cmd.SetArgs(args)
		err := cmd.Execute()
		if (err != nil) != (tc.want == "") || strings.TrimSuffix(out.String(), "\n") != tc.want {
			t.Fatalf("version %q: %v, output %s", tc.flag, err, out.String())
		}
	}
}

func TestGraphInventoryChecksums(t *testing.T) {
	file := adoptFile(t, roleSnapshotV2)
	for _, tc := range []struct {
		sum string
		ok  bool
	}{
		{fmt.Sprintf("%x", sha256.Sum256([]byte(roleSnapshotV2))), true},
		{fmt.Sprintf("%x", sha256.Sum256([]byte(roleSnapshotV2+"\n"))), false},
		{"", false}, {strings.Repeat("g", 64), false},
	} {
		cmd := NewCmdRoot()
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs([]string{"graph", "--inventory", file, "--inventory-sha256=" + tc.sum})
		err := cmd.Execute()
		if (err == nil) != tc.ok || tc.ok && !strings.Contains(out.String(), "aws_iam_role/App") || !tc.ok && out.Len() != 0 {
			t.Fatalf("graph checksum: %v, output %s", err, out.String())
		}
	}
}

func TestAdoptSnapshotPartition(t *testing.T) {
	file := adoptFile(t, roleSnapshotV2)
	const state = `{"version":4,"resources":[{"mode":"managed","type":"aws_iam_role","name":"app","provider":"provider[\"registry.terraform.io/hashicorp/aws\"]","instances":[{"attributes":{"id":"App","arn":"arn:aws:iam::123456789012:role/App"}}]}]}`
	if out, err := runAdopt(t, "--inventory", file, "--state", adoptFile(t, state)); err == nil || out != "" {
		t.Fatal("adopted a global name from another partition")
	}
	r := readAdoption(t, "--inventory", file, "--state", adoptFile(t, strings.Replace(state, "arn:aws:", "arn:aws-cn:", 1)))
	if len(r.Findings) != 1 || r.Findings[0].Status != "managed" {
		t.Fatalf("valid global owner lost: %+v", r)
	}
}
