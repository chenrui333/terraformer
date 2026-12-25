// SPDX-License-Identifier: Apache-2.0

package migration

import (
	"bytes"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/internal/adoption"
	"github.com/chenrui333/terraformer/internal/comparison"
	"github.com/chenrui333/terraformer/internal/inventory"
	"github.com/chenrui333/terraformer/internal/relationships"
)

func TestMigrationImpact(t *testing.T) {
	const kind = "aws_vpc"
	const region = "us-east-1"
	const account = "111111111111"
	resource := func(id string, targets ...string) inventory.Resource {
		x := inventory.Resource{ID: id, Ownership: "account", Config: map[string]string{"cidr": "private-value"}}
		for _, target := range targets {
			x.Links = append(x.Links, inventory.Link{Relation: "private-relation", Type: kind, ID: target})
		}
		return x
	}
	s := inventory.Snapshot{Version: 1, Provider: "aws", Region: region, Account: account, Collections: []inventory.Collection{{Type: kind, Status: inventory.Complete, Resources: []inventory.Resource{resource("vpc-11111111"), resource("vpc-22222222", "vpc-11111111"), resource("vpc-33333333", "vpc-11111111"), resource("vpc-44444444", "vpc-33333333", "vpc-22222222")}}}}
	var owners adoption.Report
	for i := 1; i <= 4; i++ {
		owners.Findings = append(owners.Findings, adoption.Finding{Type: kind, Item: i, Coverage: inventory.Complete, Status: "managed", Ownership: "account", Owners: []adoption.Owner{{State: 1, Address: "private-address"}}})
	}
	diff := comparison.Report{Migration: []comparison.Review{{Type: kind, Compared: 4, Left: inventory.Complete, Right: inventory.Complete}}}
	run := func(o *adoption.Report) Report {
		t.Helper()
		if err := s.Normalize(); err != nil {
			t.Fatal(err)
		}
		graph, err := relationships.Build([]inventory.Snapshot{s}, nil, "", false)
		if err != nil {
			t.Fatal(err)
		}
		result, err := Review(s, graph, o, diff, "aws/111111111111/us-east-1/aws_vpc/vpc-11111111", false)
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	r := run(&owners)
	if r.ExitCode != 0 || !slices.Equal(r.Impact, []int{2, 3, 4}) || r.Nodes[0].Dependents != 2 || r.Nodes[3].Stage != 3 || r.Nodes[1].Stage != r.Nodes[2].Stage {
		t.Fatalf("unexpected diamond: %+v", r)
	}
	for _, format := range []string{"json", "markdown", "dot", "mermaid", "summary"} {
		var b bytes.Buffer
		if err := r.Render(&b, format); err != nil || strings.Contains(b.String(), "private-") || strings.Contains(b.String(), account) || strings.Contains(b.String(), "vpc-11111111") {
			t.Fatalf("unsafe %s: %v %s", format, err, b.String())
		}
		if err := r.Render(failingWriter{}, format); err == nil {
			t.Fatalf("lost %s write error", format)
		}
	}
	if run(nil).ExitCode != 3 {
		t.Fatal("missing state evidence appeared complete")
	}
	owners.Findings[0].Owners[0].Tainted = true
	r = run(&owners)
	if r.ExitCode != 6 || !r.Nodes[3].Blocked {
		t.Fatal("tainted dependency did not block descendants")
	}
	owners.Findings[0].Owners[0].Tainted = false
	s.Collections[0].Resources[0] = resource("vpc-11111111", "vpc-22222222")
	r = run(&owners)
	if r.ExitCode != 6 || r.Nodes[0].Cycle == 0 || r.Nodes[0].Cycle != r.Nodes[1].Cycle {
		t.Fatal("cycle presented as independent reviews")
	}
	s.Collections[0].Resources[0].Links[0].Inferred = true
	if run(&owners).ExitCode != 3 {
		t.Fatal("inferred relationship presented as verified")
	}
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }
