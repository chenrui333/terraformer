// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"net/http"
	"strings"
	"testing"
)

func TestVpcPeeringScopedPagination(t *testing.T) {
	var g VpcPeeringConnectionGenerator
	if err := g.ParseFilters([]string{"aws_vpc_peering_connection=pcx-active"}); err != nil {
		t.Fatal(err)
	}
	calls := 0
	svc := transitGatewayTestReader(t, func(r *http.Request) (*http.Response, error) {
		calls++
		action, fields := queryAction(t, r)
		if calls > 2 || action != "DescribeVpcPeeringConnections" || fields.Get("VpcPeeringConnectionId.1") != "pcx-active" {
			t.Fatalf("unexpected request %d: %v", calls, fields)
		}
		return discoveryXML(200, `<DescribeVpcPeeringConnectionsResponse><nextToken>cycle</nextToken></DescribeVpcPeeringConnectionsResponse>`)
	})
	if err := g.loadPeerings(svc, "123456789012", "us-east-1"); err == nil || !strings.Contains(err.Error(), "repeated continuation token") {
		t.Fatalf("did not reject repeated token: %v", err)
	}
}

func TestVpcPeeringRequiresActiveStatus(t *testing.T) {
	var g VpcPeeringConnectionGenerator
	svc := transitGatewayTestReader(t, func(r *http.Request) (*http.Response, error) {
		body := `<DescribeVpcPeeringConnectionsResponse><vpcPeeringConnectionSet>`
		for _, status := range []string{"", "active", "pending-acceptance", "provisioning", "rejected", "expired", "failed", "deleted", "deleting"} {
			body += `<item><vpcPeeringConnectionId>pcx-` + status + `</vpcPeeringConnectionId>
				<requesterVpcInfo><region>us-east-1</region><ownerId>123456789012</ownerId><vpcId>vpc-local</vpcId></requesterVpcInfo>
				<accepterVpcInfo><region>us-west-2</region><ownerId>210987654321</ownerId><vpcId>vpc-remote</vpcId></accepterVpcInfo>`
			if status != "" {
				body += `<status><code>` + status + `</code></status>`
			}
			body += `</item>`
		}
		return discoveryXML(200, body+`</vpcPeeringConnectionSet></DescribeVpcPeeringConnectionsResponse>`)
	})
	if err := g.loadPeerings(svc, "123456789012", "us-east-1"); err != nil {
		t.Fatal(err)
	}
	if len(g.Resources) != 1 || g.Resources[0].InstanceState.ID != "pcx-active" {
		t.Fatalf("unexpected peering inventory: %v", g.Resources)
	}
}
