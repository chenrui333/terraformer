//go:build !tfm_select || !tfm_aws || !tfm_aws_core

// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/internal/inventory"
)

func computeFixture(t *testing.T, kind string, respond discoveryHTTPClient) inventory.Collection {
	t.Helper()
	return computeFixtureWithEnrichment(t, kind, nil, respond)
}

func computeFixtureWithEnrichment(t *testing.T, kind string, enrich inventoryRead, respond discoveryHTTPClient) inventory.Collection {
	t.Helper()
	cfg := inventoryConfig(func(r *http.Request) (*http.Response, error) {
		if strings.HasPrefix(r.URL.Host, "sts.") {
			return discoveryXML(200, inventoryIdentity)
		}
		return respond(r)
	})
	snapshot, err := scanInventoryVersion(t.Context(), cfg, cfg.Region, []string{kind}, inventory.Version, enrich)
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(snapshot)
	if err != nil || strings.Contains(string(b), "private-response") {
		t.Fatal("non-public compute data in snapshot")
	}
	c := snapshot.Collections[0]
	spec, ok := inventory.Lookup(kind)
	if !ok || spec.ImportByID && kind != "aws_eks_pod_identity_association" {
		t.Fatal("unsafe compute capability")
	}
	for _, r := range c.Resources {
		if spec.StateID != nil && !spec.StateID.MatchString(r.ID) {
			t.Errorf("unmatched state ID %s", r.ID)
		}
		for k := range r.Config {
			if !slices.Contains(spec.Fields, k) {
				t.Fatalf("unregistered public field %s", k)
			}
		}
	}
	return c
}

func TestInventoryComputeEKS(t *testing.T) {
	const prefix = "arn:aws:eks:us-east-1:123456789012:"
	const role = "arn:aws:iam::123456789012:role/team/node"
	const principal = "arn:aws:iam::222222222222:role/team/node"
	const policy = "arn:aws:eks::aws:cluster-access-policy/AmazonEKSViewPolicy"
	for _, tc := range []struct {
		kind, id, ownership, field, value string
		link                              inventory.Link
	}{
		{"cluster", "dev", "account", "version", "1.34", inventory.Link{Relation: "subnet", Type: "aws_subnet", ID: "subnet-12345678", Inferred: true}},
		{"node_group", "dev:blue", "account", "capacity_type", "SPOT", inventory.Link{Relation: "backing-group", Type: "aws_autoscaling_group", ID: "pool"}},
		{"addon", "dev:vpc-cni", "unknown", "", "", inventory.Link{Relation: "cluster", Type: "aws_eks_cluster", ID: "dev"}},
		{"pod_identity_association", "dev,a-1", "external", "role_arn", role, inventory.Link{Relation: "managed-by", Type: "aws_eks_addon", ID: "dev:vpc-cni"}},
		{"access_entry", "dev:" + principal, "account", "type", "STANDARD", inventory.Link{Relation: "principal", Type: "aws_iam_role", ID: "node", Region: "global", Account: "222222222222"}},
		{"access_policy_association", "dev#" + principal + "#" + policy, "unknown", "namespaces", "apps,web", inventory.Link{Relation: "access-entry", Type: "aws_eks_access_entry", ID: "dev:" + principal}},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			c := computeFixture(t, "aws_eks_"+tc.kind, func(r *http.Request) (*http.Response, error) {
				if r.Method != "GET" {
					t.Fatal("non-read request")
				}
				switch r.URL.Path {
				case "/clusters":
					if r.URL.Query().Get("nextToken") == "second" {
						return discoveryXML(200, `{"clusters":["dev"]}`)
					}
					return discoveryXML(200, `{"clusters":[],"nextToken":"second"}`)
				case "/clusters/dev":
					return discoveryXML(200, `{"cluster":{"name":"dev","status":"ACTIVE","arn":"`+prefix+`cluster/dev","version":"1.34","roleArn":"`+role+`","resourcesVpcConfig":{"subnetIds":["subnet-12345678"]},"certificateAuthority":{"data":"private-response"},"encryptionConfig":[{"provider":{"keyArn":"arn:aws:kms:us-east-1:222222222222:key/12345678-1234-1234-1234-123456789012"}}],"computeConfig":{"nodeRoleArn":"`+role+`"}}}`)
				case "/clusters/dev/node-groups":
					return discoveryXML(200, `{"nodegroups":["blue"]}`)
				case "/clusters/dev/node-groups/blue":
					return discoveryXML(200, `{"nodegroup":{"clusterName":"dev","nodegroupName":"blue","nodegroupArn":"`+prefix+`nodegroup/dev/blue/uuid","status":"ACTIVE","capacityType":"SPOT","nodeRole":"`+role+`","resources":{"autoScalingGroups":[{"name":"pool"}],"remoteAccessSecurityGroup":"sg-01234567"},"remoteAccess":{"sourceSecurityGroups":["sg-12345678"]}}}`)
				case "/clusters/dev/addons":
					return discoveryXML(200, `{"addons":["vpc-cni"],"configurationValues":"private-response"}`)
				case "/clusters/dev/pod-identity-associations":
					return discoveryXML(200, `{"associations":[{"associationId":"a-1"}]}`)
				case "/clusters/dev/pod-identity-associations/a-1":
					return discoveryXML(200, `{"association":{"associationId":"a-1","clusterName":"dev","associationArn":"`+prefix+`podidentityassociation/dev/a-1","ownerArn":"`+prefix+`addon/dev/vpc-cni/id","roleArn":"`+role+`","targetRoleArn":"`+principal+`","namespace":"apps","serviceAccount":"cni","policy":"private-response","externalId":"private-response"}}`)
				case "/clusters/dev/access-entries":
					return discoveryXML(200, `{"accessEntries":["`+principal+`"]}`)
				case "/clusters/dev/access-entries/" + principal:
					if tc.kind != "access_entry" {
						t.Fatal("policy scan described unrelated entry")
					}
					return discoveryXML(200, `{"accessEntry":{"clusterName":"dev","principalArn":"`+principal+`","accessEntryArn":"`+prefix+`access-entry/dev/role/222222222222/node/id","type":"STANDARD","username":"private-response"}}`)
				case "/clusters/dev/access-entries/" + principal + "/access-policies":
					if r.URL.Query().Get("nextToken") == "policies" {
						return discoveryXML(200, `{"associatedAccessPolicies":[{"policyArn":"`+policy+`","accessScope":{"type":"namespace","namespaces":["web","apps"]}}]}`)
					}
					return discoveryXML(200, `{"associatedAccessPolicies":[],"nextToken":"policies"}`)
				}
				t.Fatalf("unexpected EKS request %s", r.URL.Path)
				return nil, nil
			})
			if c.Status != inventory.Complete || len(c.Resources) != 1 {
				t.Fatal(c)
			}
			r := c.Resources[0]
			if r.ID != tc.id || r.Ownership != tc.ownership || r.Config[tc.field] != tc.value || !slices.Contains(r.Links, tc.link) {
				t.Fatal(r)
			}
			switch tc.kind {
			case "access_policy_association":
				if !slices.Contains(r.Links, inventory.Link{Relation: "principal", Type: "aws_iam_role", ID: "node", Region: "global", Account: "222222222222"}) || !slices.Contains(r.Links, inventory.Link{Relation: "cluster", Type: "aws_eks_cluster", ID: "dev"}) {
					t.Fatal(r.Links)
				}
			case "cluster":
				if !slices.Contains(r.Links, inventory.Link{Relation: "encryption_key", Type: "aws_kms_key", ID: "12345678-1234-1234-1234-123456789012", Account: "222222222222", Region: "us-east-1"}) || !slices.Contains(r.Links, inventory.Link{Relation: "auto-mode-node-role", Type: "aws_iam_role", ID: "node", Account: "123456789012", Region: "global"}) {
					t.Fatal(r.Links)
				}
			case "node_group":
				if !slices.Contains(r.Links, inventory.Link{Relation: "remote-access-source", Type: "aws_security_group", ID: "sg-12345678", Inferred: true}) || !slices.Contains(r.Links, inventory.Link{Relation: "remote-access-group", Type: "aws_security_group", ID: "sg-01234567", Inferred: true}) {
					t.Fatal(r.Links)
				}
			case "pod_identity_association":
				if !slices.Contains(r.Links, inventory.Link{Relation: "target-role", Type: "aws_iam_role", ID: "node", Account: "222222222222", Region: "global"}) {
					t.Fatal(r.Links)
				}
			}
		})
	}
}

func TestInventoryComputePartialReads(t *testing.T) {
	denied := func() (*http.Response, error) {
		resp, err := discoveryXML(403, `{"message":"private-response"}`)
		resp.Header.Set("X-Amzn-ErrorType", "AccessDeniedException")
		return resp, err
	}
	for _, mode := range []string{"denied", "later", "missing-list", "duplicate-parent", "empty-id", "wrong-account", "repeated-token"} {
		t.Run(mode, func(t *testing.T) {
			kind := "aws_eks_addon"
			if mode == "wrong-account" {
				kind = "aws_eks_cluster"
			}
			c := computeFixture(t, kind, func(r *http.Request) (*http.Response, error) {
				switch r.URL.Path {
				case "/clusters":
					if mode == "denied" {
						return denied()
					}
					if mode == "duplicate-parent" {
						return discoveryXML(200, `{"clusters":["dev","dev"]}`)
					}
					return discoveryXML(200, `{"clusters":["dev"]}`)
				case "/clusters/dev/addons":
					switch mode {
					case "missing-list":
						return discoveryXML(200, `{}`)
					case "duplicate-parent":
						return discoveryXML(200, `{"addons":[]}`)
					case "empty-id":
						return discoveryXML(200, `{"addons":[""]}`)
					case "later":
						if r.URL.Query().Get("nextToken") == "more" {
							return denied()
						}
					}
					return discoveryXML(200, `{"addons":[],"nextToken":"more"}`)
				case "/clusters/dev":
					return discoveryXML(200, `{"cluster":{"name":"dev","arn":"arn:aws:eks:us-east-1:222222222222:cluster/dev","roleArn":"arn:aws:iam::222222222222:role/team/node"}}`)
				}
				t.Fatalf("unexpected request %s", r.URL.Path)
				return nil, nil
			})
			want := inventory.Incomplete
			if mode == "denied" {
				want = inventory.Denied
			}
			if c.Status != want || len(c.Resources) != 0 {
				t.Fatal(c)
			}
		})
	}
}

func TestInventoryComputeInconsistentEKS(t *testing.T) {
	const prefix = "arn:aws:eks:us-east-1:123456789012:"
	const principal = "arn:aws:iam::123456789012:role/team/node"
	for _, tc := range []struct{ kind, body string }{
		{"cluster", `{"cluster":{"name":"dev","arn":"arn:aws-cn:eks:us-east-1:123456789012:cluster/dev","roleArn":"` + principal + `"}}`},
		{"cluster", `{"cluster":{"name":"dev","arn":"` + prefix + `cluster/dev","roleArn":"arn:aws:iam::222222222222:role/team/node"}}`},
		{"node_group", `{"nodegroup":{"clusterName":"dev","nodegroupName":"blue","nodegroupArn":"` + prefix + `nodegroup/dev/blue/","nodeRole":"` + principal + `"}}`},
		{"access_entry", `{"accessEntry":{"clusterName":"dev","principalArn":"` + principal + `","accessEntryArn":"` + prefix + `access-entry/dev/role/123456789012/other/id","type":"STANDARD"}}`},
		{"access_policy_association", `{"associatedAccessPolicies":[{"policyArn":"arn:aws:eks::aws:cluster-access-policy/AmazonEKSViewPolicy","accessScope":{"type":"namespace"}}]}`},
		{"pod_identity_association", `{"association":{"associationId":"a-1","clusterName":"dev","associationArn":"` + prefix + `podidentityassociation/dev/a-1","roleArn":"` + principal + `","namespace":"other","serviceAccount":"app"}}`},
		{"pod_identity_association", `{"association":{"associationId":"a-1","clusterName":"dev","associationArn":"` + prefix + `podidentityassociation/dev/a-1","roleArn":"` + principal + `","namespace":"apps","serviceAccount":"app","targetRoleArn":"arn:aws-cn:iam::222222222222:role/target"}}`},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			c := computeFixture(t, "aws_eks_"+tc.kind, func(r *http.Request) (*http.Response, error) {
				switch r.URL.Path {
				case "/clusters":
					return discoveryXML(200, `{"clusters":["dev"]}`)
				case "/clusters/dev/node-groups":
					return discoveryXML(200, `{"nodegroups":["blue"]}`)
				case "/clusters/dev/access-entries":
					return discoveryXML(200, `{"accessEntries":["`+principal+`"]}`)
				case "/clusters/dev/pod-identity-associations":
					return discoveryXML(200, `{"associations":[{"associationId":"a-1","namespace":"apps","serviceAccount":"app"}]}`)
				default:
					return discoveryXML(200, tc.body)
				}
			})
			if c.Status != inventory.Incomplete || len(c.Resources) != 0 {
				t.Fatal(c)
			}
		})
	}
}

func TestInventoryComputeRepeatedPageItem(t *testing.T) {
	for _, kind := range []string{"aws_launch_template", "aws_autoscaling_group", "aws_ecs_task_definition"} {
		t.Run(kind, func(t *testing.T) {
			calls := 0
			c := computeFixture(t, kind, func(r *http.Request) (*http.Response, error) {
				calls++
				if calls > 2 {
					t.Fatal("continued past duplicate")
				}
				if calls == 2 {
					var token string
					if kind == "aws_ecs_task_definition" {
						var request struct{ NextToken string }
						if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
							t.Fatal(err)
						}
						token = request.NextToken
					} else {
						token = r.FormValue("NextToken")
					}
					if token != "more" {
						t.Fatal("missing continuation")
					}
				}
				switch kind {
				case "aws_launch_template":
					return discoveryXML(200, `<DescribeLaunchTemplatesResponse><launchTemplates><item><launchTemplateId>lt-0123456789abcdef0</launchTemplateId><launchTemplateName>pool</launchTemplateName><defaultVersionNumber>1</defaultVersionNumber><latestVersionNumber>2</latestVersionNumber></item></launchTemplates><nextToken>more</nextToken></DescribeLaunchTemplatesResponse>`)
				case "aws_autoscaling_group":
					return discoveryXML(200, `<DescribeAutoScalingGroupsResponse><DescribeAutoScalingGroupsResult><AutoScalingGroups><member><AutoScalingGroupName>pool</AutoScalingGroupName><AutoScalingGroupARN>arn:aws:autoscaling:us-east-1:123456789012:autoScalingGroup:uuid:autoScalingGroupName/pool</AutoScalingGroupARN><MinSize>0</MinSize><MaxSize>1</MaxSize><DesiredCapacity>0</DesiredCapacity></member></AutoScalingGroups><NextToken>more</NextToken></DescribeAutoScalingGroupsResult></DescribeAutoScalingGroupsResponse>`)
				default:
					return discoveryXML(200, `{"taskDefinitionArns":["`+ecsTestARN+`task-definition/web:1"],"nextToken":"more"}`)
				}
			})
			if calls != 2 || c.Status != inventory.Incomplete || len(c.Resources) != 1 {
				t.Fatal(c)
			}
		})
	}
}

func TestInventoryComputeMalformedECS(t *testing.T) {
	for _, path := range []string{"task-definition/web:01", "task-definition/a b:2", "service/dev/bad#name", "cluster/dev:extra"} {
		kind, _, _ := strings.Cut(path, "/")
		t.Run(path, func(t *testing.T) {
			c := computeFixture(t, "aws_ecs_"+strings.ReplaceAll(kind, "-", "_"), func(r *http.Request) (*http.Response, error) {
				switch arnLastSegment(r.Header.Get("X-Amz-Target"), ".") {
				case "ListClusters":
					if kind == "service" {
						return discoveryXML(200, `{"clusterArns":["`+ecsTestARN+`cluster/dev"]}`)
					}
					return discoveryXML(200, `{"clusterArns":["`+ecsTestARN+path+`"]}`)
				case "ListServices":
					return discoveryXML(200, `{"serviceArns":["`+ecsTestARN+path+`"]}`)
				default:
					return discoveryXML(200, `{"taskDefinitionArns":["`+ecsTestARN+path+`"]}`)
				}
			})
			if c.Status != inventory.Incomplete || len(c.Resources) != 0 {
				t.Fatal(c)
			}
		})
	}
}

func TestInventoryComputeScaling(t *testing.T) {
	const lt = "lt-0123456789abcdef0"
	groups := computeFixture(t, "aws_autoscaling_group", func(r *http.Request) (*http.Response, error) {
		action, fields := queryAction(t, r)
		if action != "DescribeAutoScalingGroups" || fields.Get("IncludeInstances") != "false" {
			t.Fatal(action, fields)
		}
		return discoveryXML(200, `<DescribeAutoScalingGroupsResponse><DescribeAutoScalingGroupsResult><AutoScalingGroups><member>
 <AutoScalingGroupName>pool</AutoScalingGroupName><AutoScalingGroupARN>arn:aws:autoscaling:us-east-1:123456789012:autoScalingGroup:uuid:autoScalingGroupName/pool</AutoScalingGroupARN>
 <MinSize>0</MinSize><MaxSize>5</MaxSize><DesiredCapacity>0</DesiredCapacity>
 <Status>Delete in progress</Status>
 <ServiceLinkedRoleARN>arn:aws:iam::123456789012:role/aws-service-role/autoscaling.amazonaws.com/AWSServiceRoleForAutoScaling</ServiceLinkedRoleARN>
 <Tags><member><Key>eks:nodegroup-name</Key><Value>private-response</Value></member></Tags>
 <MixedInstancesPolicy><LaunchTemplate><LaunchTemplateSpecification><LaunchTemplateId>`+lt+`</LaunchTemplateId></LaunchTemplateSpecification></LaunchTemplate></MixedInstancesPolicy>
 </member><member>
 <AutoScalingGroupName>retiring</AutoScalingGroupName><AutoScalingGroupARN>arn:aws:autoscaling:us-east-1:123456789012:autoScalingGroup:uuid:autoScalingGroupName/retiring</AutoScalingGroupARN>
 <MinSize>0</MinSize><MaxSize>1</MaxSize><DesiredCapacity>0</DesiredCapacity><Status>Delete in progress</Status>
 <LaunchConfigurationName>original</LaunchConfigurationName><LoadBalancerNames><member>classic</member></LoadBalancerNames>
 </member></AutoScalingGroups></DescribeAutoScalingGroupsResult></DescribeAutoScalingGroupsResponse>`)
	})
	if groups.Status != inventory.Complete || len(groups.Resources) != 2 || groups.Resources[0].Ownership != "external" || groups.Resources[0].Config["desired_capacity"] != "0" || !slices.Contains(groups.Resources[0].Links, inventory.Link{Relation: "launch-template", Type: "aws_launch_template", ID: lt}) {
		t.Fatal(groups)
	}
	if !slices.Contains(groups.Resources[0].Links, inventory.Link{Relation: "service-linked-role", Type: "aws_iam_role", ID: "AWSServiceRoleForAutoScaling", Region: "global", Account: "123456789012"}) {
		t.Fatal(groups.Resources[0].Links)
	}
	retiring := groups.Resources[1]
	if retiring.Ownership != "unknown" || !slices.Contains(retiring.Links, inventory.Link{Relation: "launch-configuration", Type: "aws_launch_configuration", ID: "original"}) || !slices.Contains(retiring.Links, inventory.Link{Relation: "load-balancer", Type: "aws_elb", ID: "classic"}) {
		t.Fatal(retiring)
	}
	templates := computeFixture(t, "aws_launch_template", func(r *http.Request) (*http.Response, error) {
		if r.FormValue("Action") != "DescribeLaunchTemplates" {
			t.Fatal("attempt to fetch template contents")
		}
		return discoveryXML(200, `<DescribeLaunchTemplatesResponse><launchTemplates><item><launchTemplateId>`+lt+`</launchTemplateId><launchTemplateName>pool</launchTemplateName><defaultVersionNumber>2</defaultVersionNumber><latestVersionNumber>4</latestVersionNumber><createdBy>arn:aws:sts::123456789012:assumed-role/AWSServiceRoleForAmazonEKSNodegroup/private-response</createdBy></item></launchTemplates></DescribeLaunchTemplatesResponse>`)
	})
	if templates.Status != inventory.Complete || len(templates.Resources) != 1 || templates.Resources[0].Ownership != "external" || templates.Resources[0].Config["default_version"] != "2" {
		t.Fatal(templates)
	}
}

func TestInventoryComputeECS(t *testing.T) {
	const cluster = ecsTestARN + "cluster/dev"
	const service = ecsTestARN + "service/dev/web"
	const task = ecsTestARN + "task-definition/web:1"
	for _, mode := range []string{"cluster", "service", "task_definition", "partial"} {
		t.Run(mode, func(t *testing.T) {
			kind := mode
			if kind == "partial" {
				kind = "service"
			}
			c := computeFixture(t, "aws_ecs_"+kind, func(r *http.Request) (*http.Response, error) {
				var request struct {
					Cluster, NextToken, ResourceManagementType string
				}
				if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
					t.Fatal(err)
				}
				switch arnLastSegment(r.Header.Get("X-Amz-Target"), ".") {
				case "ListClusters":
					if kind != "task_definition" {
						return discoveryXML(200, `{"clusterArns":["`+cluster+`"]}`)
					}
				case "ListTaskDefinitions":
					if kind != "task_definition" {
						t.Fatal("unrequested definitions")
					}
					if request.NextToken == "more" {
						return discoveryXML(200, `{"taskDefinitionArns":["`+ecsTestARN+`task-definition/web:2"]}`)
					}
					return discoveryXML(200, `{"taskDefinitionArns":["`+task+`"],"nextToken":"more"}`)
				case "ListServices":
					if kind != "service" || request.Cluster != cluster {
						t.Fatal("lost cluster scope")
					}
					switch request.ResourceManagementType {
					case "CUSTOMER":
						return discoveryXML(200, `{"serviceArns":["`+service+`"]}`)
					case "ECS":
						if mode == "partial" {
							return discoveryXML(403, `{"__type":"AccessDeniedException","message":"private-response"}`)
						}
						return discoveryXML(200, `{"serviceArns":["`+ecsTestARN+`service/dev/zexpress"],"events":[{"message":"private-response"}],"logConfiguration":{"options":{"key":"private-response"}}}`)
					}
				}
				t.Fatal("unexpected ECS read")
				return nil, nil
			})
			if mode == "partial" {
				if c.Status != inventory.Incomplete || len(c.Resources) != 1 || c.Resources[0].ID != service {
					t.Fatal(c)
				}
				return
			}
			if c.Status != inventory.Complete || len(c.Resources) == 0 {
				t.Fatal(c)
			}
			r := c.Resources[0]
			switch mode {
			case "cluster":
				if r.ID != cluster || r.Name != "dev" {
					t.Fatal(r)
				}
			case "service":
				if len(c.Resources) != 2 || c.Resources[1].Ownership != "external" || !slices.Contains(c.Resources[1].Evidence, "ecs-express-managed") {
					t.Fatal(c)
				}
				if r.ID != service || r.Ownership != "unknown" || r.Config["resource_management_type"] != "CUSTOMER" || !slices.Contains(r.Links, inventory.Link{Relation: "cluster", Type: "aws_ecs_cluster", ID: cluster}) {
					t.Fatal(r)
				}
			case "task_definition":
				if len(c.Resources) != 2 || r.ID != task || c.Resources[1].Config["revision"] != "2" {
					t.Fatal(c)
				}
			}
		})
	}
}

func TestInventoryComputeLegacyServices(t *testing.T) {
	const short = ecsTestARN + "service/web"
	const blue = ecsTestARN + "cluster/blue"
	const green = ecsTestARN + "cluster/green"
	cfg := inventoryConfig(func(r *http.Request) (*http.Response, error) {
		if strings.HasPrefix(r.URL.Host, "sts.") {
			return discoveryXML(200, inventoryIdentity)
		}
		switch arnLastSegment(r.Header.Get("X-Amz-Target"), ".") {
		case "ListClusters":
			return discoveryXML(200, `{"clusterArns":["`+green+`","`+blue+`"]}`)
		case "ListServices":
			var req struct{ ResourceManagementType string }
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Fatal(err)
			}
			if req.ResourceManagementType == "ECS" {
				return discoveryXML(200, `{"serviceArns":[]}`)
			}
			return discoveryXML(200, `{"serviceArns":["`+short+`"]}`)
		}
		t.Fatal("unexpected ECS service details request")
		return nil, nil
	})
	s, err := scanInventory(t.Context(), cfg, cfg.Region, []string{"aws_ecs_service", "aws_ecs_cluster"})
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Collections) != 2 || len(s.Collections[0].Resources) != 2 || s.Collections[1].Status != inventory.Complete {
		t.Fatal(s)
	}
	rows := s.Collections[1].Resources
	spec, _ := inventory.Lookup("aws_ecs_service")
	if len(rows) != 2 || rows[0].ID != blue+"#"+short || rows[1].ID != green+"#"+short || spec.StateID.MatchString(short) {
		t.Fatal(rows)
	}
}

func TestInventoryComputeLambdaMetadata(t *testing.T) {
	c := computeFixture(t, "aws_lambda_function", func(r *http.Request) (*http.Response, error) {
		var req struct{ Expression, NextToken string }
		if !strings.HasSuffix(r.Header.Get("X-Amz-Target"), ".SelectResourceConfig") || json.NewDecoder(r.Body).Decode(&req) != nil {
			t.Fatal("unexpected Lambda discovery API")
		}
		for _, forbidden := range []string{"*", "environment", "code", "configuration,"} {
			if strings.Contains(strings.ToLower(req.Expression), forbidden) {
				t.Fatal("unsafe Config projection")
			}
		}
		if req.NextToken == "" {
			return discoveryXML(200, `{"Results":[],"NextToken":"more"}`)
		}
		const row = `{"arn":"arn:aws:lambda:us-east-1:123456789012:function:worker","configuration":{"functionName":"worker","role":"arn:aws:iam::123456789012:role/team/runtime","memorySize":128,"environment":{"variables":{"key":"private-response"}}}}`
		data, err := json.Marshal(map[string][]string{"Results": {row}})
		if err != nil {
			t.Fatal(err)
		}
		return discoveryXML(200, string(data))
	})
	if c.Status != inventory.Incomplete || len(c.Resources) != 1 || c.Resources[0].ID != "worker" || c.Resources[0].Config["memory_size"] != "128" || !slices.Contains(c.Resources[0].Links, inventory.Link{Relation: "execution-role", Type: "aws_iam_role", ID: "runtime", Account: "123456789012", Region: "global"}) {
		t.Fatal(c)
	}
}

func TestInventoryPodAssociationManagers(t *testing.T) {
	const prefix = "arn:aws:eks:us-east-1:123456789012:"
	for _, tc := range []struct {
		name, tags, ownership string
		evidence              []string
	}{
		{"not reported", ``, "account", []string{"caller-account"}},
		{"untagged", `,"tags":{}`, "account", []string{"caller-account", inventory.TagsInspected}},
		{"managed", `,"tags":{"services.k8s.aws/namespace":"private-response"}`, "external", []string{"kubernetes-controller-tag"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := computeFixture(t, "aws_eks_pod_identity_association", func(r *http.Request) (*http.Response, error) {
				switch r.URL.Path {
				case "/clusters":
					return discoveryXML(200, `{"clusters":["dev"]}`)
				case "/clusters/dev/pod-identity-associations":
					return discoveryXML(200, `{"associations":[{"associationId":"a-1"}]}`)
				}
				return discoveryXML(200, `{"association":{"associationId":"a-1","clusterName":"dev","associationArn":"`+prefix+`podidentityassociation/dev/a-1","roleArn":"arn:aws:iam::123456789012:role/app","namespace":"apps","serviceAccount":"app"`+tc.tags+`}}`)
			})
			if c.Status != inventory.Complete || len(c.Resources) != 1 || c.Resources[0].Ownership != tc.ownership || !slices.Equal(c.Resources[0].Evidence, tc.evidence) {
				t.Fatalf("%+v", c)
			}
		})
	}
}
