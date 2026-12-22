// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"reflect"
	"slices"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/ec2/types"
)

const networkTestAccount = "123456789012"

func TestSubnetsExcludeSharedAndKeepZone(t *testing.T) {
	g := &SubnetGenerator{}
	g.Resources = g.createResources(&ec2.DescribeSubnetsOutput{Subnets: []types.Subnet{
		{SubnetId: aws.String("subnet-shared"), OwnerId: aws.String("210987654321")},
		{SubnetId: aws.String("subnet-owned"), OwnerId: aws.String(networkTestAccount)},
	}}, networkTestAccount)
	if got := awsResourceIDs(g.Resources, "aws_subnet"); !slices.Equal(got, []string{"subnet-owned"}) {
		t.Fatalf("subnets = %v", got)
	}
	if got := g.Resources[0].IgnoreKeys; !slices.Equal(got, []string{"^availability_zone_id$"}) {
		t.Fatalf("IgnoreKeys = %v", got)
	}
	g.Resources[0].Item = map[string]any{"map_customer_owned_ip_on_launch": "false", "enable_lni_at_device_index": "0"}
	if err := g.PostConvertHook(); err != nil {
		t.Fatal(err)
	}
	if len(g.Resources[0].Item) != 0 {
		t.Fatalf("Outpost-only settings retained: %v", g.Resources[0].Item)
	}
}

func TestNetworkACLOwnershipAndRuleObjects(t *testing.T) {
	g := &NaclGenerator{}
	g.Resources = g.createResources(&ec2.DescribeNetworkAclsOutput{NetworkAcls: []types.NetworkAcl{
		{NetworkAclId: aws.String("acl-shared"), OwnerId: aws.String("210987654321")},
		{NetworkAclId: aws.String("acl-default"), OwnerId: aws.String(networkTestAccount), IsDefault: aws.Bool(true)},
		{NetworkAclId: aws.String("acl-custom"), OwnerId: aws.String(networkTestAccount)},
	}}, networkTestAccount)
	if len(g.Resources) != 2 || g.Resources[0].InstanceInfo.Type != "aws_default_network_acl" ||
		g.Resources[0].InstanceState.Attributes["default_network_acl_id"] != "acl-default" {
		t.Fatalf("resources = %+v", g.Resources)
	}
	g.Resources[1].Item = map[string]any{"ingress": []any{map[string]any{"cidr_block": "0.0.0.0/0", "icmp_type": "8"}}}
	if err := g.PostConvertHook(); err != nil {
		t.Fatal(err)
	}
	want := []any{map[string]any{"cidr_block": "0.0.0.0/0", "icmp_type": "8", "icmp_code": nil, "ipv6_cidr_block": nil}}
	if got := g.Resources[1].Item["ingress"]; !reflect.DeepEqual(got, want) {
		t.Fatalf("ingress = %#v", got)
	}
}

func TestInternetGatewaysIncludeDetachedAndExcludeShared(t *testing.T) {
	resources := (&IgwGenerator{}).createResources(&ec2.DescribeInternetGatewaysOutput{InternetGateways: []types.InternetGateway{
		{InternetGatewayId: aws.String("igw-shared"), OwnerId: aws.String("210987654321"),
			Attachments: []types.InternetGatewayAttachment{{VpcId: aws.String("vpc-shared")}}},
		{InternetGatewayId: aws.String("igw-detached"), OwnerId: aws.String(networkTestAccount)},
	}}, networkTestAccount)
	if got := awsResourceIDs(resources, "aws_internet_gateway"); !slices.Equal(got, []string{"igw-detached"}) {
		t.Fatalf("internet gateways = %v", got)
	}
}

func TestElasticIPBindingOwnership(t *testing.T) {
	service := map[string]bool{"eni-nat": true}
	for name, tt := range map[string]struct {
		address types.Address
		ok      bool
		ignored []string
	}{
		"interface": {types.Address{NetworkInterfaceId: aws.String("eni-user")}, true, nil},
		"instance": {types.Address{NetworkInterfaceId: aws.String("eni-user"), InstanceId: aws.String("i-1")}, true,
			[]string{"^network_interface$"}},
		"NAT gateway":     {types.Address{NetworkInterfaceId: aws.String("eni-nat")}, true, []string{"^network_interface$"}},
		"service-managed": {types.Address{ServiceManaged: types.ServiceManagedAlb}, false, nil},
	} {
		tt.address.AllocationId = aws.String("eipalloc-1")
		resource, ok := newElasticIPResource(tt.address, service)
		if ok != tt.ok || !slices.Equal(resource.IgnoreKeys, tt.ignored) {
			t.Errorf("%s: got (%v, %t)", name, resource.IgnoreKeys, ok)
		}
	}
}

func TestNATGatewayOmitsConflictingFields(t *testing.T) {
	g := &NatGatewayGenerator{}
	resources := g.createResources(&ec2.DescribeNatGatewaysOutput{NatGateways: []types.NatGateway{
		{NatGatewayId: aws.String("nat-zonal")},
		{NatGatewayId: aws.String("nat-regional"), AvailabilityMode: types.AvailabilityModeRegional},
	}})
	ignored := map[string][]string{}
	for _, r := range resources {
		ignored[r.InstanceState.ID] = r.IgnoreKeys
		_, seeded := r.InstanceState.Attributes["secondary_allocation_ids.#"]
		if regional := r.InstanceState.ID == "nat-regional"; seeded != regional {
			t.Errorf("%s: empty zonal sets seeded = %t, want %t", r.InstanceState.ID, seeded, regional)
		}
	}
	want := map[string][]string{
		"nat-zonal":    {"^secondary_private_ip_address_count$", "^vpc_id$"},
		"nat-regional": {"^secondary_private_ip_address_count$"},
	}
	if !reflect.DeepEqual(ignored, want) {
		t.Fatalf("IgnoreKeys = %v", ignored)
	}
}
