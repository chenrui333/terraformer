//go:build !tfm_select || !tfm_aws || !tfm_aws_core

// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/internal/inventory"
)

func TestInventoryCapacity(t *testing.T) {
	const account = "123456789012"
	const scaling = "arn:aws:autoscaling:us-east-1:" + account + ":"
	const ecs = "arn:aws:ecs:us-east-1:" + account + ":"
	const template = "lt-1234567890abcdef0"
	const fleet = "fleet-12345678-1234-1234-1234-123456789012"
	const policy = scaling + "scalingPolicy:uuid:autoScalingGroupName/pool:policyName/cpu"
	for _, tc := range []struct {
		kind, id, body string
		link           inventory.Link
	}{
		{"aws_eks_fargate_profile", "dev:jobs", `{"fargateProfile":{"clusterName":"dev","fargateProfileName":"jobs","status":"ACTIVE","fargateProfileArn":"arn:aws:eks:us-east-1:123456789012:fargateprofile/dev/jobs/uuid","podExecutionRoleArn":"arn:aws:iam::123456789012:role/team/jobs","subnets":["subnet-12345678"],"tags":{"key":"private-response"}}}`,
			inventory.Link{Relation: "execution-role", Type: "aws_iam_role", ID: "jobs", Region: "global", Account: account}},
		{"aws_autoscaling_policy", policy, `<DescribePoliciesResponse><DescribePoliciesResult><ScalingPolicies><member><PolicyARN>` + policy + `</PolicyARN><PolicyName>cpu</PolicyName><AutoScalingGroupName>pool</AutoScalingGroupName><PolicyType>TargetTrackingScaling</PolicyType></member></ScalingPolicies></DescribePoliciesResult></DescribePoliciesResponse>`,
			inventory.Link{Relation: "group", Type: "aws_autoscaling_group", ID: "pool"}},
		{"aws_ec2_fleet", fleet, `<DescribeFleetsResponse><fleetSet><item><fleetId>` + fleet + `</fleetId><fleetState>active</fleetState><type>maintain</type><clientToken>private-response</clientToken><launchTemplateConfigs><item><launchTemplateSpecification><launchTemplateId>` + template + `</launchTemplateId><version>2</version></launchTemplateSpecification></item></launchTemplateConfigs></item></fleetSet></DescribeFleetsResponse>`,
			inventory.Link{Relation: "launch-template", Type: "aws_launch_template", ID: template}},
		{"aws_ecs_capacity_provider", ecs + "capacity-provider/pool", `{"capacityProviders":[{"name":"FARGATE"},{"name":"pool","capacityProviderArn":"` + ecs + `capacity-provider/pool","status":"ACTIVE","autoScalingGroupProvider":{"autoScalingGroupArn":"` + scaling + `autoScalingGroup:uuid:autoScalingGroupName/pool"}}]}`,
			inventory.Link{Relation: "backing-group", Type: "aws_autoscaling_group", ID: "pool"}},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			c := computeFixture(t, tc.kind, func(r *http.Request) (*http.Response, error) {
				switch r.URL.Path {
				case "/clusters":
					return discoveryXML(200, `{"clusters":["dev"]}`)
				case "/clusters/dev/fargate-profiles":
					return discoveryXML(200, `{"fargateProfileNames":["jobs"]}`)
				}
				if strings.HasSuffix(r.Header.Get("X-Amz-Target"), ".ListClusters") {
					return discoveryXML(200, `{"clusterArns":["`+ecs+`cluster/dev"]}`)
				}
				return discoveryXML(200, tc.body)
			})
			if c.Status != inventory.Complete || len(c.Resources) != 1 || c.Resources[0].ID != tc.id || !slices.Contains(c.Resources[0].Links, tc.link) {
				t.Fatalf("unexpected capacity: %+v", c)
			}
		})
	}
}

func TestInventoryCapacityFleetTemplateName(t *testing.T) {
	const first = "fleet-12345678-1234-1234-1234-123456789012"
	const second = "fleet-22345678-1234-1234-1234-123456789012"
	const template = "lt-1234567890abcdef0"
	const named = `<item><launchTemplateSpecification><launchTemplateName>private-response</launchTemplateName><version>1</version></launchTemplateSpecification></item>`
	const identified = `<item><launchTemplateSpecification><launchTemplateId>` + template + `</launchTemplateId></launchTemplateSpecification></item>`
	c := computeFixture(t, "aws_ec2_fleet", func(r *http.Request) (*http.Response, error) {
		if err := r.ParseForm(); err != nil || r.Form.Get("Action") != "DescribeFleets" {
			t.Fatal("expected only fleet metadata reads")
		}
		id, configs, next := first, named, `<nextToken>more</nextToken>`
		if r.Form.Get("NextToken") == "more" {
			id, configs, next = second, named+identified, ""
		}
		return discoveryXML(200, `<DescribeFleetsResponse><fleetSet><item><fleetId>`+id+`</fleetId><fleetState>active</fleetState><type>maintain</type><launchTemplateConfigs>`+configs+`</launchTemplateConfigs></item></fleetSet>`+next+`</DescribeFleetsResponse>`)
	})
	if c.Status != inventory.Incomplete || len(c.Resources) != 2 || c.Resources[0].ID != first || len(c.Resources[0].Links) != 0 ||
		c.Resources[1].ID != second || !slices.Equal(c.Resources[1].Links, []inventory.Link{{Relation: "launch-template", Type: "aws_launch_template", ID: template}}) {
		t.Fatalf("expected both fleets and only the verified template link: %+v", c)
	}
}

func TestInventoryCapacityManagedInstances(t *testing.T) {
	const prefix = "arn:aws:ecs:us-east-1:123456789012:"
	const cluster = prefix + "cluster/dev"
	const managed = `{"capacityProviders":[{"name":"workers","cluster":"dev","capacityProviderArn":"` + prefix + `capacity-provider/dev/workers","status":"ACTIVE","managedInstancesProvider":{"infrastructureRoleArn":"arn:aws:iam::123456789012:role/infra","instanceLaunchTemplate":{"ec2InstanceProfileArn":"arn:aws:iam::123456789012:instance-profile/path/worker","networkConfiguration":{"subnets":["subnet-12345678"]}}}}],"nextToken":"again"}`
	providerCalls := 0
	c := computeFixture(t, "aws_ecs_capacity_provider", func(r *http.Request) (*http.Response, error) {
		if strings.HasSuffix(r.Header.Get("X-Amz-Target"), ".ListClusters") {
			return discoveryXML(200, `{"clusterArns":["`+cluster+`"]}`)
		}
		providerCalls++
		switch providerCalls {
		case 1:
			return discoveryXML(200, `{"capacityProviders":[]}`)
		case 2:
			return discoveryXML(200, managed)
		default:
			return discoveryXML(200, `{"capacityProviders":[],"failures":[{"reason":"private-response"}]}`)
		}
	})
	if c.Status != inventory.Incomplete || len(c.Resources) != 1 ||
		!slices.Contains(c.Resources[0].Links, inventory.Link{Relation: "cluster", Type: "aws_ecs_cluster", ID: cluster}) ||
		!slices.Contains(c.Resources[0].Links, inventory.Link{Relation: "instance-profile", Type: "aws_iam_instance_profile", ID: "worker", Account: "123456789012", Region: "global"}) {
		t.Fatalf("lost verified capacity on later failure: %+v", c)
	}
}

func TestInventoryCapacityReplication(t *testing.T) {
	for _, region := range []string{"us-west-2", "cn-north-1"} {
		c := computeFixture(t, "aws_ecr_replication_configuration", func(r *http.Request) (*http.Response, error) {
			return discoveryXML(200, `{"registryId":"123456789012","replicationConfiguration":{"rules":[{"destinations":[{"registryId":"222222222222","region":"`+region+`"},{"registryId":"123456789012","region":"us-west-1"}],"repositoryFilters":[{"filter":"private-response","filterType":"PREFIX_MATCH"}]}]}}`)
		})
		if region == "cn-north-1" {
			if c.Status == inventory.Complete || len(c.Resources) != 0 {
				t.Fatal("accepted cross-partition replication")
			}
		} else if c.Status != inventory.Complete || len(c.Resources) != 1 || c.Resources[0].Config["destinations"] != "123456789012:us-west-1,222222222222:us-west-2" {
			t.Fatalf("unexpected replication: %+v", c)
		}
	}
}
