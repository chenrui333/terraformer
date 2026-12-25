// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/internal/comparison"
)

func TestCompareRefusesAmbiguousEvidence(t *testing.T) {
	const snapshot = `{"version":1,"provider":"aws","account":"111111111111","region":"us-east-1","collections":[{"type":"aws_vpc","status":"complete","resources":[]}]}`
	const mapping = `{"left":{"account":"111111111111","region":"us-east-1"},"right":{"account":"111111111111","region":"us-east-1"},"pairs":[{"type":"aws_vpc","logical_id":"network","left":"private-1","left":"vpc-a","right":"vpc-b"}]}`
	for _, input := range []string{`"status":"denied","status":"complete"`, `"status":"incomplete","Status":"complete"`} {
		left := strings.Replace(snapshot, `"status":"complete"`, input, 1)
		if _, err := comparison.Compare(strings.NewReader(left), strings.NewReader(snapshot), nil); err == nil {
			t.Errorf("accepted contradictory coverage: %s", input)
		}
	}
	_, err := comparison.Compare(strings.NewReader(snapshot), strings.NewReader(snapshot), strings.NewReader(mapping))
	if err == nil || strings.Contains(err.Error(), "private-1") {
		t.Errorf("ambiguous mapping was not rejected safely: %v", err)
	}
}

func TestCompareJSONRequiresObservedTargets(t *testing.T) {
	const snapshot = `{"version":1,"provider":"aws","account":"111111111111","region":"us-east-1","collections":[{"type":"aws_security_group","status":"complete","resources":[{"id":"sg-a","ownership":"account","dependencies":["private-network"]}]}]}`
	path := filepath.Join(t.TempDir(), "inventory.json")
	if err := os.WriteFile(path, []byte(snapshot), 0o600); err != nil {
		t.Fatal(err)
	}
	root := NewCmdRoot()
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetArgs([]string{"compare", path, path, "--json"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	var r comparison.Report
	if err := json.Unmarshal(out.Bytes(), &r); err != nil {
		t.Fatal(err)
	}
	if r.Compared != 1 || len(r.Findings) != 1 || r.Findings[0].Kind != "unknown" || r.Findings[0].Field != "dependencies" || strings.Contains(out.String(), "private-network") {
		t.Fatalf("uncollected VPC reference must remain unknown and private: %s", out.String())
	}
}

func TestCompareEKSMigration(t *testing.T) {
	const fixtures = "testdata/compare/"
	run := func(want int, flags ...string) string {
		t.Helper()
		root := NewCmdRoot()
		var out bytes.Buffer
		root.SetOut(&out)
		root.SetArgs(append([]string{"compare", fixtures + "eks-east.json", fixtures + "eks-west.json"}, flags...))
		if code, diagnostic := ExitStatus(root.Execute()); code != want || diagnostic != nil {
			t.Fatalf("exit %d, %v; want %d without diagnostics", code, diagnostic, want)
		}
		return out.String()
	}
	const mapping = fixtures + "eks-pairs.json"
	output := run(exitDrift, "--mapping", mapping, "--json", "--detailed-exitcode")
	if output != run(0, "--mapping", mapping, "--json") {
		t.Fatal("detailed exit status changed JSON report")
	}
	var r comparison.Report
	if err := json.Unmarshal([]byte(output), &r); err != nil {
		t.Fatal(err)
	}
	if r.Compared != 2 || len(r.Migration) != 2 || len(r.Findings) != 2 ||
		r.Migration[0].Service != "eks" || r.Migration[0].Readiness != "observations_aligned" ||
		r.Migration[0].Configuration != (comparison.Parity{Equal: 3, Expected: 1}) ||
		r.Migration[1].Readiness != "review_changes" || r.Migration[1].Configuration != (comparison.Parity{Equal: 2, Drift: 1}) ||
		r.Findings[0].Field != "version" || r.Findings[1].Field != "capacity_type" {
		t.Fatalf("unexpected scoped EKS comparison: %+v", r)
	}
	human := run(exitDrift, "--mapping", mapping, "--detailed-exitcode")
	if !strings.Contains(human, "eks aws_eks_node_group: review_changes") || !strings.Contains(human, "drift aws_eks_node_group pool: capacity_type") {
		t.Fatalf("missing human migration review: %s", human)
	}
	if out := run(exitAmbiguous, "--detailed-exitcode"); !strings.Contains(out, "Compared 0 pairs") {
		t.Fatalf("matched workers by name across accounts: %s", out)
	}
}

func TestCompareOffline(t *testing.T) {
	run := func(flags ...string) string {
		t.Helper()
		root := NewCmdRoot()
		var out bytes.Buffer
		root.SetOut(&out)
		root.SetArgs(append([]string{"compare", "testdata/compare/left.json", "testdata/compare/right.json"}, flags...))
		if err := root.Execute(); err != nil {
			t.Fatal(err)
		}
		for _, private := range []string{"private-", "111111111111", "db-LEFT", "vpc-left", "10.1.0.0"} {
			if strings.Contains(out.String(), private) {
				t.Fatalf("snapshot data in report: %s", out.String())
			}
		}
		return out.String()
	}
	human := run("--mapping", "testdata/compare/mapping.json")
	for _, want := range []string{"drift aws_db_instance database: engine_version", "unknown aws_security_group left=0 right=0: coverage left=complete right=denied", "expected aws_vpc network: cidr", "drift aws_subnet app: public_ip_on_launch"} {
		if !strings.Contains(human, want) {
			t.Errorf("missing %q in %s", want, human)
		}
	}
	var report comparison.Report
	output := run("--json", "--mapping", "testdata/compare/mapping.json")
	if output != run("--json", "--mapping", "testdata/compare/mapping.json") {
		t.Fatal("comparison JSON changed between runs")
	}
	if err := json.Unmarshal([]byte(output), &report); err != nil {
		t.Fatal(err)
	}
	var kinds []string
	for _, f := range report.Findings {
		kinds = append(kinds, f.Kind+":"+f.Field)
	}
	if report.Compared != 3 || !slices.Equal(kinds, []string{"drift:engine_version", "unknown:coverage", "drift:public_ip_on_launch", "expected:cidr"}) {
		t.Fatalf("unexpected mapping or dependency result: %+v", report)
	}
	if len(report.Migration) != 4 || report.Migration[1].Readiness != "incomplete" || report.Migration[3].Configuration != (comparison.Parity{Equal: 1, Expected: 1}) {
		t.Fatalf("unexpected migration summary: %+v", report.Migration)
	}
	if !strings.Contains(human, "aws_vpc: observations_aligned") || !strings.Contains(human, "fields equal=1 expected=1") {
		t.Fatalf("missing human configuration parity: %s", human)
	}
	unmapped := run()
	if strings.Count(unmapped, "ambiguous") != 6 || strings.Contains(unmapped, "\ndrift ") {
		t.Fatalf("inferred cross-account identity: %s", unmapped)
	}
}
