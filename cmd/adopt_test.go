// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/internal/adoption"
	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
)

const adoptFixtures = "testdata/adoption/"
const networkScope = "1:aws:123456789012:us-east-1"

func runAdopt(t *testing.T, args ...string) (string, error) {
	t.Helper()
	var buf bytes.Buffer
	cmd := NewCmdRoot()
	cmd.SetOut(&buf)
	cmd.SetErr(&buf)
	cmd.SetArgs(append([]string{"adopt"}, args...))
	err := cmd.Execute()
	if strings.Contains(strings.ToLower(buf.String()), "secret") || err != nil && strings.Contains(strings.ToLower(err.Error()), "secret") {
		t.Fatal("private data in output")
	}
	return buf.String(), err
}

func readAdoption(t *testing.T, args ...string) adoption.Report {
	t.Helper()
	output, err := runAdopt(t, append(args, "--format", "json")...)
	if err != nil {
		t.Fatal(err)
	}
	var report adoption.Report
	if err := json.Unmarshal([]byte(output), &report); err != nil {
		t.Fatal(err)
	}
	return report
}

func TestAdoptRawStates(t *testing.T) {
	args := []string{"--inventory", adoptFixtures + "inventory.json", "--state", adoptFixtures + "network.json", "--bind", networkScope, "--state", adoptFixtures + "other.json",
		"--target", "1:aws_vpc.new=vpc-87654321", "--target", `1:module.new.aws_vpc.primary["blue"]=vpc-12345678`,
		"--target", "1:aws_subnet.duplicate=subnet-12345678", "--target", "1:aws_subnet.old=subnet-87654321",
		"--target", "1:aws_vpc.unknown=vpc-00000000", "--target", "1:aws_vpc.external=vpc-11111111",
		"--target", "1:aws_db_instance.db=db-ABCDEFGHIJKLMNOPQRSTUVWXYZ"}
	report := readAdoption(t, args...)
	if report.Unsupported != 1 {
		t.Fatalf("expected password resource to be unsupported: %+v", report)
	}
	var blocks []string
	statuses := map[string]int{}
	for _, f := range report.Findings {
		statuses[f.Status]++
		if f.Status == "duplicate_owners" && (len(f.Owners) != 2 || f.Owners[0].Address != "aws_subnet.zone[0]" || f.Owners[1].State != 2 || !strings.HasSuffix(f.Owners[1].Provider, ".prod")) {
			t.Fatalf("lost multi-state owners: %+v", f)
		}
		if f.Status == "absent" && f.Owners[0].Address != "aws_subnet.zone[1]" {
			t.Fatalf("false absence: %+v", f)
		}
		if f.Block != "" {
			blocks = append(blocks, f.Block)
			if _, d := hclsyntax.ParseConfig([]byte(f.Block+"\n"), "review.tf", hcl.InitialPos); d.HasErrors() {
				t.Fatal(d)
			}
		}
	}
	for status, count := range map[string]int{"managed": 1, "unmanaged": 2, "duplicate_owners": 1, "deposed": 1, "absent": 1, "denied": 2, "incomplete": 2, "controller_or_external": 1, "unknown_ownership": 1} {
		if statuses[status] != count {
			t.Errorf("%s: got %+v", status, report)
		}
	}
	if len(blocks) != 2 || blocks[0] != `moved {
  from = module.env["prod"].module.net[0].aws_vpc.this["blue"]
  to   = module.new.aws_vpc.primary["blue"]
}` || blocks[1] != `import {
  to = aws_vpc.new
  id = "vpc-87654321"
}` {
		t.Fatalf("unexpected proposals: %v", blocks)
	}
	text, err := runAdopt(t, args...)
	if err != nil || !strings.Contains(text, blocks[1]) || !strings.Contains(text, "aws_subnet.zone[0]") || strings.Contains(text, "sg-22222222") {
		t.Fatalf("human output: %s, %v", text, err)
	}
}

func adoptFile(t *testing.T, data string) string {
	t.Helper()
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := root.Close(); err != nil {
			t.Error(err)
		}
	})
	if err := root.WriteFile("input.json", []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	return filepath.Join(dir, "input.json")
}

func TestAdoptRejectsAmbiguity(t *testing.T) {
	raw, err := os.ReadFile(adoptFixtures + "network.json")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, before, after string
		flags               []string
	}{
		{"unbound alias", "", "", nil},
		{"wrong binding", "", "", []string{"--bind", "1:aws:123456789012:us-west-2"}},
		{"account", "123456789012", "000000000000", nil},
		{"region", "us-east-1", "us-west-2", nil},
		{"source", "hashicorp/aws", "foreign/aws", nil},
		{"identity", "vpc/vpc-12345678", "vpc/vpc-00000000", nil},
		{"index", "blue", `${SECRET_INJECTION}`, nil},
		{"duplicate key", `"resources":`, `"resources":[],"resources":`, nil},
		{"wrong format", `"version":4`, `"version":3`, nil},
		{"bad target", "", "", []string{"--target", `1:aws_vpc.x["${SECRET_INJECTION}"]=vpc-87654321`}},
		{"occupied target", "", "", []string{"--target", `1:module.env["prod"].module.net[0].aws_vpc.this=vpc-87654321`}},
		{"unknown target", "", "", []string{"--target", "1:aws_vpc.target=vpc-99999999"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := adoptFile(t, strings.Replace(string(raw), tc.before, tc.after, 1))
			args := []string{"--inventory", adoptFixtures + "inventory.json", "--state", path}
			if tc.name != "unbound alias" {
				args = append(args, "--bind", networkScope)
			}
			output, err := runAdopt(t, append(args, tc.flags...)...)
			if err == nil || output != "" {
				t.Fatalf("expected failure before output: %q, %v", output, err)
			}
		})
	}
}

func TestAdoptMixedStateAndProviderInstances(t *testing.T) {
	state := adoptFile(t, `{"version":4,"resources":[
 {"mode":"managed","type":"aws_vpc","name":"network","instances":[{"provider":"provider[\"registry.opentofu.org/hashicorp/aws\"].by_region[\"east\"]","attributes":{"id":"vpc-12345678","arn":"arn:aws:ec2:us-east-1:123456789012:vpc/vpc-12345678"}}]},
 {"mode":"managed","type":"aws_iam_role","name":"svc","provider":"provider[\"registry.opentofu.org/hashicorp/aws\"]","instances":[{"attributes":{"id":"Role","arn":"arn:aws:iam::123456789012:role/Role"}}]},
 {"mode":"managed","type":"newrelic_alert_policy","name":"policy","instances":[{"attributes":{"account_id":12345}}]},
 {"mode":"data","type":"other","name":"foreign","instances":[{"attributes":{"region":12}}]}
 ]}`)
	regional := adoptFile(t, `{"version":1,"provider":"aws","account":"123456789012","region":"us-east-1","collections":[{"type":"aws_vpc","status":"complete","resources":[{"id":"vpc-12345678","ownership":"account"}]},{"type":"aws_rds_cluster","status":"complete","resources":[{"id":"multi-az","ownership":"account","config":{"engine":"postgres"}}]}]}`)
	global := adoptFile(t, `{"version":1,"provider":"aws","account":"123456789012","region":"global","collections":[{"type":"aws_iam_role","status":"complete","resources":[{"id":"Role","ownership":"account"}]}]}`)
	r := readAdoption(t, "--inventory", regional, "--state", state, "--target", "1:aws_rds_cluster.database=multi-az")
	if r.Unsupported != 1 || r.OutOfScope != 1 || len(r.Findings) != 2 || !strings.Contains(r.Findings[0].Block, `id = "multi-az"`) || r.Findings[1].Status != "managed" || !strings.HasSuffix(r.Findings[1].Owners[0].Provider, `.by_region["east"]`) {
		t.Fatalf("unexpected regional results: %+v", r)
	}
	r = readAdoption(t, "--inventory", global, "--state", state)
	if r.OutOfScope != 1 || len(r.Findings) != 1 || r.Findings[0].Status != "managed" {
		t.Fatalf("unexpected global results: %+v", r)
	}
}

func TestAdoptGlobalRoleAndUnprovenOwnership(t *testing.T) {
	inv := adoptFile(t, `{"version":1,"provider":"aws","account":"123456789012","region":"global","collections":[{"type":"aws_iam_role","status":"complete","resources":[{"id":"App","ownership":"account"},{"id":"Service","ownership":"account","config":{"path":"/aws-service-role/service/"}},{"id":"Writer","ownership":"account"}]}]}`)
	state := adoptFile(t, `{"version":4,"resources":[{"mode":"managed","type":"aws_iam_role","name":"app","provider":"provider[\"registry.terraform.io/hashicorp/aws\"]","instances":[{"attributes":{"id":"App","arn":"arn:aws:iam::123456789012:role/team/App"}}]}]}`)
	r := readAdoption(t, "--inventory", inv, "--state", state, "--target", "1:aws_iam_role.writer=Writer", "--target", "1:aws_iam_role.service=Service")
	if len(r.Findings) != 3 || r.Findings[0].Status != "managed" || r.Findings[1].Block != "" || !strings.Contains(r.Findings[2].Block, `id = "Writer"`) {
		t.Fatalf("unsafe global reconciliation: %+v", r)
	}
}
