// SPDX-License-Identifier: Apache-2.0

package inventory_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/chenrui333/terraformer/internal/adoption"
)

func TestGatewayLoadBalancerStateCoverage(t *testing.T) {
	dir := t.TempDir()
	snapshot := filepath.Join(dir, "snapshot.json")
	state := filepath.Join(dir, "state.json")
	if err := os.WriteFile(snapshot, []byte(`{"version":1,"provider":"aws","account":"123456789012","region":"us-east-1","collections":[
		{"type":"aws_lb","status":"incomplete","resources":[]},
		{"type":"aws_lb_listener","status":"incomplete","resources":[]}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(state, []byte(`{"version":4,"resources":[
		{"mode":"managed","type":"aws_lb","name":"firewall","provider":"provider[\"registry.terraform.io/hashicorp/aws\"]","instances":[{"attributes":{"id":"arn:aws:elasticloadbalancing:us-east-1:123456789012:loadbalancer/gwy/fw/1234567890abcdef"}}]},
		{"mode":"managed","type":"aws_lb_listener","name":"firewall","provider":"provider[\"registry.terraform.io/hashicorp/aws\"]","instances":[{"attributes":{"id":"arn:aws:elasticloadbalancing:us-east-1:123456789012:listener/gwy/fw/1234567890abcdef/1111111111111111"}}]}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	report, err := adoption.Compare(snapshot, []string{state}, []string{"1:aws:123456789012:us-east-1"}, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	observed := map[string]bool{}
	for _, f := range report.Findings {
		if f.Coverage != "incomplete" || f.Block != "" {
			t.Fatal(f)
		}
		if len(f.Owners) == 1 {
			observed[f.Type] = true
		}
	}
	if !observed["aws_lb"] || !observed["aws_lb_listener"] {
		t.Fatal(report)
	}
}
