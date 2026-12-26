// SPDX-License-Identifier: Apache-2.0

package inventory_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/chenrui333/terraformer/internal/adoption"
)

// The association's state ID is not its import argument. State must match the
// observation without either type gaining a proposal.
func TestDHCPStateIdentity(t *testing.T) {
	const options, vpc = "dopt-0123456789abcdef0", "vpc-0123456789abcdef0"
	dir := t.TempDir()
	snapshot := filepath.Join(dir, "snapshot.json")
	state := filepath.Join(dir, "state.json")
	if err := os.WriteFile(snapshot, []byte(`{"version":1,"provider":"aws","account":"123456789012","region":"us-east-1","collections":[
		{"type":"aws_vpc_dhcp_options","status":"complete","resources":[{"id":"`+options+`","ownership":"account","evidence":["caller-account"]}]},
		{"type":"aws_vpc_dhcp_options_association","status":"complete","resources":[
			{"id":"`+options+`-`+vpc+`","ownership":"account","evidence":["caller-account"]},
			{"id":"`+options+`-vpc-12345678","ownership":"account","evidence":["caller-account"]}]}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(state, []byte(`{"version":4,"resources":[
		{"mode":"managed","type":"aws_vpc_dhcp_options","name":"app","provider":"provider[\"registry.terraform.io/hashicorp/aws\"]","instances":[{"attributes":{"id":"`+options+`","arn":"arn:aws:ec2:us-east-1:123456789012:dhcp-options/`+options+`","owner_id":"123456789012"}}]},
		{"mode":"managed","type":"aws_vpc_dhcp_options_association","name":"app","provider":"provider[\"registry.terraform.io/hashicorp/aws\"]","instances":[{"attributes":{"id":"`+options+`-`+vpc+`","dhcp_options_id":"`+options+`","vpc_id":"`+vpc+`"}}]}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	report, err := adoption.Compare(snapshot, []string{state}, []string{"1:aws:123456789012:us-east-1"}, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	managed := map[string]int{}
	for _, f := range report.Findings {
		if f.Block != "" {
			t.Errorf("unexpected proposal: %+v", f)
		}
		if f.Status == "managed" && len(f.Owners) == 1 {
			managed[f.Type]++
		}
	}
	// The second binding has no state owner.
	if len(report.Findings) != 3 || managed["aws_vpc_dhcp_options"] != 1 || managed["aws_vpc_dhcp_options_association"] != 1 {
		t.Fatalf("%+v", report.Findings)
	}
}
