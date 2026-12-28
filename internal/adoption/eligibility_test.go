// SPDX-License-Identifier: Apache-2.0

package adoption

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/chenrui333/terraformer/internal/inventory"
)

func TestCompareSnapshotProposals(t *testing.T) {
	const account = "123456789012"
	const regional = "us-east-1"
	const db = "db-ABCDEFGHIJKLMNOPQRSTUVWXYZ"
	const state = `{"version":4,"resources":[{"mode":"managed","type":%q,"name":"old","provider":"provider[\"registry.terraform.io/hashicorp/aws\"]","instances":[{"attributes":{"id":%q}}]}]}`
	dir := t.TempDir()
	empty := filepath.Join(dir, "empty.tfstate")
	if err := os.WriteFile(empty, []byte(`{"version":4,"resources":[]}`), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		typ, id, region    string
		canImport, canMove bool
	}{
		{"aws_vpc", "vpc-01234567", regional, true, true},
		{"aws_subnet", "subnet-01234567", regional, true, true},
		{"aws_security_group", "sg-01234567", regional, true, true},
		{"aws_iam_role", "Team=Developers", "global", true, true},
		{"aws_rds_cluster", "payments-1", regional, false, true},
		{"aws_db_instance", db, regional, false, true},
		{"aws_s3_bucket", "example-audit-logs", regional, false, false},
	} {
		t.Run(tc.typ, func(t *testing.T) {
			owned := filepath.Join(dir, tc.typ+".tfstate")
			if err := os.WriteFile(owned, []byte(fmt.Sprintf(state, tc.typ, tc.id)), 0600); err != nil {
				t.Fatal(err)
			}
			s := inventory.Snapshot{Version: inventory.Version, Provider: "aws", Account: account, Region: tc.region,
				Collections: []inventory.Collection{{Type: tc.typ, Status: inventory.Complete, Resources: []inventory.Resource{{ID: tc.id, Ownership: "account"}}}}}
			if err := s.Normalize(); err != nil {
				t.Fatal(err)
			}
			compare := func(path string) Finding {
				t.Helper()
				r, err := CompareSnapshot(s, []string{path}, []string{"1:aws:" + account + ":" + tc.region}, []string{"1:" + tc.typ + ".new=" + tc.id}, "")
				if err != nil || len(r.Findings) != 1 {
					t.Fatalf("unexpected report: %+v, %v", r, err)
				}
				return r.Findings[0]
			}
			if f := compare(empty); tc.canImport && f.Block != fmt.Sprintf("import {\n  to = %s.new\n  id = %q\n}", tc.typ, tc.id) || !tc.canImport && (f.Withheld == "" || f.Block != "") {
				t.Fatalf("wrong import: %+v", f)
			}
			if f := compare(owned); tc.canMove && f.Block != fmt.Sprintf("moved {\n  from = %[1]s.old\n  to   = %[1]s.new\n}", tc.typ) || !tc.canMove && (f.Withheld == "" || f.Block != "") {
				t.Fatalf("wrong move: %+v", f)
			}
			s.Collections[0].Resources[0].Evidence = []string{"caller-account", "controller-managed"}
			for _, path := range []string{empty, owned} {
				if f := compare(path); f.Block != "" || f.Readiness != "blocked" || f.Withheld == "" {
					t.Fatalf("controller evidence ignored: %+v", f)
				}
			}
		})
	}
}

func TestCompareSnapshotOwnershipVetoes(t *testing.T) {
	empty := filepath.Join(t.TempDir(), "empty.tfstate")
	if err := os.WriteFile(empty, []byte(`{"version":4,"resources":[]}`), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		typ, id, name, engine string
	}{
		{"aws_security_group", "sg-01234567", "default", ""},
		{"aws_iam_role", "AWSReservedSSO_App_1234567890abcdef", "", ""},
		{"aws_iam_role", "AWSServiceRoleForSupport", "", ""},
		{"aws_rds_cluster", "orders", "", "docdb"},
		{"aws_rds_cluster", "orders", "", "neptune"},
		{"aws_db_instance", "db-ABCDEFGHIJKLMNOPQRSTUVWXYZ", "", "aurora-postgresql"},
	} {
		region := "us-east-1"
		if tc.typ == "aws_iam_role" {
			region = "global"
		}
		s := inventory.Snapshot{Version: inventory.Version, Provider: "aws", Account: "123456789012", Region: region,
			Collections: []inventory.Collection{{Type: tc.typ, Status: inventory.Complete, Resources: []inventory.Resource{{
				ID: tc.id, Name: tc.name, Config: map[string]string{"engine": tc.engine}, Ownership: "account",
			}}}}}
		if err := s.Normalize(); err != nil {
			t.Fatal(err)
		}
		r, err := CompareSnapshot(s, []string{empty}, []string{"1:aws:" + s.Account + ":" + region}, []string{"1:" + tc.typ + ".new=" + tc.id}, "")
		if err != nil || len(r.Findings) != 1 || r.Findings[0].Status != "controller_or_external" || r.Findings[0].Block != "" || r.Findings[0].Withheld != "unverified_ownership_or_coverage" {
			t.Fatalf("%s %s: unsafe ownership: %+v, %v", tc.id, tc.engine, r, err)
		}
	}
}

func TestCompareSnapshotMappedProviderKeys(t *testing.T) {
	const dir = "testdata/workspaces/"
	data, err := os.ReadFile(dir + "east.json")
	if err != nil {
		t.Fatal(err)
	}
	s, err := inventory.Read(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	states := []string{dir + "platform.json", dir + "application.json"}
	mapping := dir + "workspaces.json"
	if _, err := CompareSnapshot(s, states, nil, []string{"1:aws_vpc.destination=vpc-22222222222222222"}, mapping); err == nil {
		t.Fatal("out-of-scope owner still occupies the destination")
	}
	r, err := CompareSnapshot(s, states, nil, []string{"1:aws_vpc.new=vpc-11111111111111111"}, mapping)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range r.Findings {
		if f.TargetState == 1 && f.Status == "duplicate_owners" && len(f.Owners) == 2 && f.Withheld == "ambiguous_destination_scope" && f.Block == "" {
			return
		}
	}
	t.Fatalf("lost mixed-scope duplicate: %+v", r)
}
