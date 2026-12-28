// SPDX-License-Identifier: Apache-2.0

//go:build !tfm_select || !tfm_aws || !tfm_aws_core

package aws

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/internal/inventory"
)

func stackMember(id, status string) string {
	return "<member><PhysicalResourceId>" + id + "</PhysicalResourceId><ResourceStatus>" + status + "</ResourceStatus></member>"
}

// CloudFormation left its tags out of older endpoints, so only the stack shows
// who manages this one.
func TestInventoryStacks(t *testing.T) {
	const endpoint = `<DescribeVpcEndpointsResponse><vpcEndpointSet><item><vpcEndpointId>vpce-12345678</vpcEndpointId><state>available</state><requesterManaged>false</requesterManaged><vpcId>vpc-12345678</vpcId><ownerId>123456789012</ownerId><tagSet/></item></vpcEndpointSet></DescribeVpcEndpointsResponse>`
	token := func(action string) map[string]string {
		answers := stackAnswers(stackMember("other", "CREATE_COMPLETE"))
		answers[action] = strings.Replace(answers[action], "</"+action+"Result>", "<NextToken>same</NextToken></"+action+"Result>", 1)
		return answers
	}
	bare := func(action, list string) map[string]string {
		answers := stackAnswers("")
		answers[action] = "<" + action + "Response><" + action + "Result></" + action + "Result></" + action + "Response>" + list
		return answers
	}
	for name, tc := range map[string]struct {
		answers map[string]string
		status  string
		member  bool
	}{
		"no stack has it":     {unrelatedStack, inventory.Complete, false},
		"member":              {stackAnswers(stackMember("vpce-12345678", "CREATE_COMPLETE")), inventory.Complete, true},
		"failed deletion":     {stackAnswers(stackMember("vpce-12345678", "DELETE_FAILED")), inventory.Complete, true},
		"retained":            {stackAnswers(stackMember("vpce-12345678", "DELETE_SKIPPED")), inventory.Complete, false},
		"never created":       {stackAnswers(stackMember("", "CREATE_FAILED")), inventory.Complete, false},
		"still being created": {stackAnswers(stackMember("", "CREATE_IN_PROGRESS")), inventory.Incomplete, false},
		"no stack list":       {bare("ListStacks", ""), inventory.Incomplete, false},
		"no resource list":    {bare("ListStackResources", ""), inventory.Incomplete, false},
		"repeated stacks":     {token("ListStacks"), inventory.Incomplete, false},
		"repeated resources":  {token("ListStackResources"), inventory.Incomplete, false},
		"denied":              {map[string]string{}, inventory.Incomplete, false},
	} {
		c := computeFixtureWithEnrichment(t, "aws_vpc_endpoint", inventoryManagers(), func(r *http.Request) (*http.Response, error) {
			if err := r.ParseForm(); err != nil {
				t.Fatal(err)
			}
			if r.Form.Get("Action") == "DescribeVpcEndpoints" {
				return discoveryXML(200, endpoint)
			}
			if body, ok := tc.answers[r.Form.Get("Action")]; ok {
				return discoveryXML(200, body)
			}
			return discoveryXML(403, `<ErrorResponse><Error><Code>AccessDenied</Code><Message>no</Message></Error></ErrorResponse>`)
		})
		if c.Status != tc.status || len(c.Resources) != 1 {
			t.Fatalf("%s: %+v", name, c)
		}
		inspected := slices.Contains(c.Resources[0].Evidence, inventory.StacksInspected)
		if (c.Resources[0].Ownership == "external") != tc.member || inspected != (tc.status == inventory.Complete && !tc.member) {
			t.Fatalf("%s: %+v", name, c)
		}
	}
}

// A stack and a scan name one object in different ways.
func TestStackPhysicalNames(t *testing.T) {
	for id, physical := range map[string]string{
		"arn:aws:ecs:us-east-1:123456789012:cluster/prod": "prod",
		"prod:web":       "prod/web",
		"orders/nightly": "orders|nightly",
		"orders-reader":  "Orders-Reader",
		"arn:aws:network-firewall:us-east-1:123456789012:firewall/edge": "arn:aws:network-firewall:us-east-1:123456789012:firewall/edge",
	} {
		members := stackMembers{}
		for _, name := range physicalNames(physical) {
			members[name] = true
		}
		if !members.contain(id) || members.contain("another") {
			t.Errorf("%s does not match %s", id, physical)
		}
	}
}
