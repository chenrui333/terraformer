// SPDX-License-Identifier: Apache-2.0

//go:build !tfm_select || !tfm_aws || !tfm_aws_core

package aws

import (
	"net/http"
	"slices"
	"testing"

	"github.com/chenrui333/terraformer/internal/inventory"
)

func dhcpOption(key string, values ...string) string {
	out := "<item><key>" + key + "</key><valueSet>"
	for _, v := range values {
		out += "<item><value>" + v + "</value></item>"
	}
	return out + "</valueSet></item>"
}

func dhcpSet(id, owner, options, tags string) string {
	return "<item><dhcpOptionsId>" + id + "</dhcpOptionsId><ownerId>" + owner + "</ownerId><dhcpConfigurationSet>" + options + "</dhcpConfigurationSet><tagSet>" + tags + "</tagSet></item>"
}

func TestInventoryDHCPFields(t *testing.T) {
	const none = inventory.NotSet
	checkFieldRows(t, dhcpKind, []fieldRow{
		{dhcpOption("domain-name", "corp.example") + dhcpOption("domain-name-servers", "private-response-1", "private-response-2") + dhcpOption("ntp-servers", "private-response") +
			dhcpOption("netbios-name-servers", "private-response") + dhcpOption("netbios-node-type", "2") + dhcpOption("ipv6-address-preferred-lease-time", "3600"),
			map[string]string{"domain_name": "corp.example", "domain_name_server_count": "2", "amazon_provided_dns": "false", "ntp_server_count": "1", "netbios_name_server_count": "1", "netbios_node_type": "2", "ipv6_address_preferred_lease_time": "3600"}},
		{dhcpOption("domain-name-servers", "AmazonProvidedDNS"),
			map[string]string{"domain_name": none, "domain_name_server_count": "1", "amazon_provided_dns": "true", "ntp_server_count": none, "netbios_name_server_count": none, "netbios_node_type": none, "ipv6_address_preferred_lease_time": none}},
		// An option that is present but unreadable is neither a value nor absent.
		{dhcpOption("domain-name") + dhcpOption("domain-name-servers", "private-response", "") + dhcpOption("ntp-servers"),
			map[string]string{"domain_name": "", "domain_name_server_count": "", "amazon_provided_dns": "", "ntp_server_count": "", "netbios_node_type": none}},
	}, func(body string) inventory.Collection {
		return dataScan(t, dhcpKind, func(r *http.Request) (*http.Response, error) {
			return inventoryResponse(t, map[string]string{"DescribeDhcpOptions": "<dhcpOptionsSet>" + dhcpSet("dopt-12345678", networkTestAccount, body, "") + "</dhcpOptionsSet>"}, r)
		})
	})

	c := dataScan(t, dhcpKind, func(r *http.Request) (*http.Response, error) {
		return inventoryResponse(t, map[string]string{"DescribeDhcpOptions": "<dhcpOptionsSet><item><dhcpOptionsId>dopt-12345678</dhcpOptionsId><ownerId>" + networkTestAccount + "</ownerId></item></dhcpOptionsSet>"}, r)
	})
	if len(c.Resources) != 1 || len(c.Resources[0].Config) != 0 || c.Resources[0].Ownership != "unknown" {
		t.Fatalf("missing configuration recorded as settings: %+v", c)
	}
}

func TestInventoryDHCPOwnership(t *testing.T) {
	amazon := dhcpOption("domain-name-servers", "AmazonProvidedDNS")
	custom := dhcpOption("domain-name", "corp.example")
	tag := func(key, value string) string {
		return "<item><key>" + key + "</key><value>" + value + "</value></item>"
	}
	for _, tc := range []struct{ name, owner, options, tags, ownership, evidence string }{
		{"custom", networkTestAccount, custom + amazon, tag("Name", "private-response"), "account", "caller-account"},
		{"default", networkTestAccount, dhcpOption("domain-name", "ec2.internal") + amazon, tag("Name", "app"), "external", "provider-managed"},
		{"another Region's default", networkTestAccount, dhcpOption("domain-name", "us-east-1.compute.internal") + amazon, "", "unknown", "default-status-unknown"},
		{"partial default", networkTestAccount, amazon, "", "unknown", "default-status-unknown"},
		{"unfamiliar option", networkTestAccount, custom + dhcpOption("new-option", "private-response"), "", "unknown", "default-status-unknown"},
		{"stack", networkTestAccount, custom, tag("aws:cloudformation:stack-name", "private-response"), "external", "cloudformation-stack-tag"},
		{"foreign", "222222222222", custom, "", "external", "foreign-account"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := scanNetworkFixture(t, dhcpKind, func(r *http.Request) (*http.Response, error) {
				return inventoryResponse(t, map[string]string{"DescribeDhcpOptions": "<dhcpOptionsSet>" + dhcpSet("dopt-12345678", tc.owner, tc.options, tc.tags) + "</dhcpOptionsSet>"}, r)
			})
			if c.Status != inventory.Complete || len(c.Resources) != 1 || c.Resources[0].Ownership != tc.ownership || !slices.Contains(c.Resources[0].Evidence, tc.evidence) {
				t.Fatalf("%+v", c)
			}
		})
	}
}

func TestInventoryDHCPAssociations(t *testing.T) {
	const denied = `<Response><Errors><Error><Code>UnauthorizedOperation</Code><Message>private-response</Message></Error></Errors></Response>`
	network := func(id, owner, options, state string) string {
		return "<item><vpcId>" + id + "</vpcId><ownerId>" + owner + "</ownerId><state>" + state + "</state><dhcpOptionsId>" + options + "</dhcpOptionsId></item>"
	}
	sets := dhcpSet("dopt-11111111", networkTestAccount, dhcpOption("domain-name", "ec2.internal")+dhcpOption("domain-name-servers", "AmazonProvidedDNS"), "") +
		dhcpSet("dopt-22222222", networkTestAccount, dhcpOption("domain-name", "corp.example")+dhcpOption("ntp-servers", "private-response"), "")
	scan := func(t *testing.T, deny, sets string) inventory.Collection {
		return scanNetworkFixture(t, bindingKind, func(r *http.Request) (*http.Response, error) {
			action, token := r.FormValue("Action"), r.FormValue("NextToken")
			if action+token == deny {
				return discoveryXML(403, denied)
			}
			switch action + token {
			case "DescribeVpcs":
				return discoveryXML(200, "<DescribeVpcsResponse><vpcSet>"+network("vpc-11111111", networkTestAccount, "dopt-11111111", "available")+
					network("vpc-22222222", networkTestAccount, "dopt-22222222", "available")+"</vpcSet><nextToken>two</nextToken></DescribeVpcsResponse>")
			case "DescribeVpcstwo":
				return discoveryXML(200, "<DescribeVpcsResponse><vpcSet>"+network("vpc-33333333", "222222222222", "dopt-33333333", "available")+
					network("vpc-44444444", networkTestAccount, "default", "available")+
					network("vpc-55555555", networkTestAccount, "dopt-22222222", "pending")+"</vpcSet></DescribeVpcsResponse>")
			case "DescribeDhcpOptions":
				return discoveryXML(200, "<DescribeDhcpOptionsResponse><dhcpOptionsSet>"+sets+"</dhcpOptionsSet></DescribeDhcpOptionsResponse>")
			}
			t.Fatalf("unexpected read %s", action)
			return nil, nil
		})
	}
	owners := func(c inventory.Collection) map[string]string {
		got := map[string]string{}
		for _, r := range c.Resources {
			got[r.ID] = r.Ownership
		}
		return got
	}

	c := scan(t, "", sets)
	got := owners(c)
	if c.Status != inventory.Complete || len(got) != 4 || got["dopt-11111111-vpc-11111111"] != "external" || got["dopt-22222222-vpc-22222222"] != "account" ||
		got["dopt-33333333-vpc-33333333"] != "external" || got["dopt-22222222-vpc-55555555"] != "unknown" {
		t.Fatalf("%+v", c)
	}
	for _, r := range c.Resources {
		if r.ID == "dopt-22222222-vpc-22222222" && !slices.Equal(r.Links, []inventory.Link{
			{Relation: "options", Type: dhcpKind, ID: "dopt-22222222", Account: networkTestAccount},
			{Relation: "vpc", Type: "aws_vpc", ID: "vpc-22222222", Account: networkTestAccount},
		}) {
			t.Fatalf("links: %+v", r.Links)
		}
	}

	// A binding stays visible without its options set, but nobody can claim it.
	for name, c := range map[string]inventory.Collection{"denied": scan(t, "DescribeDhcpOptions", ""), "missing": scan(t, "", "")} {
		if got := owners(c); c.Status != inventory.Incomplete || len(got) != 4 || got["dopt-22222222-vpc-22222222"] != "unknown" || got["dopt-11111111-vpc-11111111"] != "unknown" {
			t.Fatalf("%s options: %+v", name, c)
		}
	}
	if c := scan(t, "DescribeVpcstwo", sets); c.Status != inventory.Incomplete || len(c.Resources) != 2 {
		t.Fatalf("later VPC page: %+v", c)
	}
	if c := scan(t, "DescribeVpcs", sets); c.Status != inventory.Denied || c.Permission != "ec2:DescribeVpcs" || len(c.Resources) != 0 {
		t.Fatalf("denied VPCs: %+v", c)
	}
}
