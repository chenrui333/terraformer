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

func TestInventoryWorkloadIssuer(t *testing.T) {
	const issuer = "oidc.eks.us-east-1.amazonaws.com/id/ABC123"
	for _, url := range []string{"https://" + issuer, "https://" + issuer + "?private-response", "https://oidc.eks.us-west-2.amazonaws.com/id/ABC123", "https://oidc.eks.us-east-1.example/id/ABC123"} {
		c := computeFixture(t, "aws_eks_cluster", func(r *http.Request) (*http.Response, error) {
			switch r.URL.Path {
			case "/clusters":
				return discoveryXML(200, `{"clusters":["dev","prod"]}`)
			case "/clusters/prod":
				return discoveryXML(200, `{"cluster":{"name":"prod","status":"ACTIVE","arn":"arn:aws:eks:us-east-1:123456789012:cluster/prod","roleArn":"arn:aws:iam::123456789012:role/prod"}}`)
			case "/clusters/dev":
				return discoveryXML(200, `{"cluster":{"name":"dev","status":"ACTIVE","arn":"arn:aws:eks:us-east-1:123456789012:cluster/dev","roleArn":"arn:aws:iam::123456789012:role/node","identity":{"oidc":{"issuer":"`+url+`"}}}}`)
			}
			t.Fatal("unexpected issuer lookup")
			return nil, nil
		})
		if len(c.Resources) != 2 || c.Resources[0].ID != "dev" || c.Resources[1].ID != "prod" {
			t.Fatal("issuer metadata lost a verified cluster", c)
		}
		if url != "https://"+issuer {
			role := inventory.Link{Relation: "cluster-role", Type: "aws_iam_role", ID: "node", Account: "123456789012", Region: "global"}
			if c.Status != inventory.Incomplete || !slices.Equal(c.Resources[0].Links, []inventory.Link{role}) {
				t.Fatal(c)
			}
			continue
		}
		want := inventory.Link{Relation: "oidc-issuer", Type: "aws_iam_openid_connect_provider", ID: "arn:aws:iam::123456789012:oidc-provider/" + issuer, Account: "123456789012", Region: "global", Inferred: true}
		if c.Status != inventory.Complete || !slices.Contains(c.Resources[0].Links, want) {
			t.Fatal(c)
		}
	}
}

func TestInventoryWorkloadLoginProviders(t *testing.T) {
	for _, denied := range []bool{false, true} {
		c := computeFixture(t, "aws_eks_identity_provider_config", func(r *http.Request) (*http.Response, error) {
			switch r.URL.Path {
			case "/clusters":
				return discoveryXML(200, `{"clusters":["dev","prod"]}`)
			case "/clusters/dev/identity-provider-configs", "/clusters/prod/identity-provider-configs":
				if r.URL.Query().Get("nextToken") == "more" {
					if denied {
						return discoveryXML(403, `{"message":"private-response"}`)
					}
					return discoveryXML(200, `{"identityProviderConfigs":[]}`)
				}
				return discoveryXML(200, `{"identityProviderConfigs":[{"name":"login","type":"OIDC"}],"nextToken":"more"}`)
			}
			t.Fatal("unexpected provider details read")
			return nil, nil
		})
		if denied {
			if c.Status != inventory.Incomplete || len(c.Resources) != 1 || c.Resources[0].ID != "dev:login" {
				t.Fatal(c)
			}
		} else if c.Status != inventory.Complete || len(c.Resources) != 2 || c.Resources[1].ID != "prod:login" || c.Resources[1].Ownership != "unknown" || !slices.Contains(c.Resources[1].Links, inventory.Link{Relation: "cluster", Type: "aws_eks_cluster", ID: "prod"}) {
			t.Fatal(c)
		}
	}
}

func TestInventoryWorkloadSchedules(t *testing.T) {
	const prefix = "arn:aws:autoscaling:us-east-1:123456789012:scheduledUpdateGroupAction:uuid:autoScalingGroupName/"
	for _, mode := range []string{"complete", "denied", "wrong-group", "duplicate"} {
		t.Run(mode, func(t *testing.T) {
			c := computeFixture(t, "aws_autoscaling_schedule", func(r *http.Request) (*http.Response, error) {
				action, fields := queryAction(t, r)
				if action != "DescribeScheduledActions" || fields.Get("IncludeManagedResources") != "true" {
					t.Fatal(action, fields)
				}
				if mode == "denied" {
					return discoveryXML(403, `<ErrorResponse><Error><Code>AccessDenied</Code><Message>private-response</Message></Error></ErrorResponse>`)
				}
				group, parent, next := "blue", "blue", "<NextToken>more</NextToken>"
				if fields.Get("NextToken") == "more" {
					next = ""
					if mode != "duplicate" {
						group = "green"
					}
					if mode == "complete" {
						parent = group
					}
				}
				return discoveryXML(200, `<DescribeScheduledActionsResponse><DescribeScheduledActionsResult><ScheduledUpdateGroupActions><member>
<AutoScalingGroupName>`+group+`</AutoScalingGroupName><ScheduledActionName>night</ScheduledActionName><ScheduledActionARN>`+prefix+parent+`:scheduledActionName/night</ScheduledActionARN>
<Recurrence>0 0 * * *</Recurrence><TimeZone>UTC</TimeZone><DesiredCapacity>0</DesiredCapacity><StartTime>2026-01-01T00:00:00Z</StartTime>
</member></ScheduledUpdateGroupActions>`+next+`</DescribeScheduledActionsResult></DescribeScheduledActionsResponse>`)
			})
			switch mode {
			case "denied":
				if c.Status != inventory.Denied || c.Permission != "autoscaling:DescribeScheduledActions" || len(c.Resources) != 0 {
					t.Fatal(c)
				}
			case "complete":
				if c.Status != inventory.Complete || len(c.Resources) != 2 {
					t.Fatal(c)
				}
				r := c.Resources[1]
				if r.ID != prefix+"green:scheduledActionName/night" || r.Ownership != "unknown" || r.Config["desired_capacity"] != "0" || r.Config["start_time"] != "2026-01-01T00:00:00Z" || !slices.Contains(r.Links, inventory.Link{Relation: "group", Type: "aws_autoscaling_group", ID: "green"}) {
					t.Fatal(r)
				}
			default:
				if c.Status != inventory.Incomplete || len(c.Resources) != 1 || c.Resources[0].ID != prefix+"blue:scheduledActionName/night" {
					t.Fatal(c)
				}
			}
		})
	}
}

func TestInventoryECSConfigScope(t *testing.T) {
	for _, kinds := range [][]string{nil, {"aws_ecs_cluster"}, {"aws_vpc", "aws_eks_cluster"}} {
		if _, err := InventoryWithECSConfigLinks(t.Context(), "", "us-east-1", kinds, inventory.Version); err == nil || !strings.Contains(err.Error(), "--ecs-config-links") {
			t.Fatalf("invalid Config selection %v: %v", kinds, err)
		}
	}

	// An opt-in still cannot expand empty lists or unrelated selections.
	cfg := inventoryConfig(func(r *http.Request) (*http.Response, error) {
		if strings.HasPrefix(r.URL.Host, "sts.") {
			return discoveryXML(200, inventoryIdentity)
		}
		switch arnLastSegment(r.Header.Get("X-Amz-Target"), ".") {
		case "ListClusters":
			return discoveryXML(200, `{"clusterArns":["`+ecsTestARN+`cluster/dev"]}`)
		case "ListServices":
			return discoveryXML(200, `{"serviceArns":[]}`)
		case "ListTaskDefinitions":
			return discoveryXML(200, `{"taskDefinitionArns":[]}`)
		}
		t.Fatal("unexpected Config call for empty ECS lists")
		return nil, nil
	})
	s, err := scanInventoryVersion(t.Context(), cfg, cfg.Region, []string{"aws_ecs_cluster", "aws_ecs_service", "aws_ecs_task_definition"}, inventory.Version2, inventoryECSConfigLinks)
	if err != nil || s.Provenance == nil || len(s.Collections) != 3 || len(s.Collections[0].Resources) != 1 {
		t.Fatal(s, err)
	}
	for _, c := range s.Collections {
		if c.Status != inventory.Complete {
			t.Fatal(c)
		}
	}
}

func TestInventoryWorkloadECSProjection(t *testing.T) {
	const cluster = ecsTestARN + "cluster/dev"
	const service = ecsTestARN + "service/dev/web"
	const task = ecsTestARN + "task-definition/web:3"
	for _, mode := range []string{"service", "definition", "denied", "wrong-parent", "wrong-account"} {
		t.Run(mode, func(t *testing.T) {
			kind := "aws_ecs_service"
			if mode == "definition" {
				kind = "aws_ecs_task_definition"
			}
			c := computeFixtureWithEnrichment(t, kind, inventoryECSConfigLinks, func(r *http.Request) (*http.Response, error) {
				var req struct{ Expression, NextToken, ResourceManagementType string }
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
					t.Fatal(err)
				}
				switch arnLastSegment(r.Header.Get("X-Amz-Target"), ".") {
				case "ListClusters":
					return discoveryXML(200, `{"clusterArns":["`+cluster+`"]}`)
				case "ListServices":
					if req.ResourceManagementType == "ECS" {
						return discoveryXML(200, `{"serviceArns":[]}`)
					}
					return discoveryXML(200, `{"serviceArns":["`+service+`"]}`)
				case "ListTaskDefinitions":
					return discoveryXML(200, `{"taskDefinitionArns":["`+task+`"]}`)
				case "SelectResourceConfig":
					want := `SELECT arn, configuration.Cluster, configuration.TaskDefinition WHERE resourceType = 'AWS::ECS::Service'`
					if mode == "definition" {
						want = `SELECT arn, configuration.TaskRoleArn, configuration.ExecutionRoleArn WHERE resourceType = 'AWS::ECS::TaskDefinition'`
					}
					if req.Expression != want {
						t.Fatal("unsafe Config projection", req.Expression)
					}
					if mode == "denied" {
						return discoveryXML(403, `{"__type":"AccessDeniedException","message":"private-response"}`)
					}
					if req.NextToken == "" {
						return discoveryXML(200, `{"Results":[],"NextToken":"more"}`)
					}
					if req.NextToken != "more" {
						t.Fatal(req.NextToken)
					}
					parent, target := cluster, task
					if mode == "wrong-parent" {
						parent = ecsTestARN + "cluster/other"
					}
					if mode == "wrong-account" {
						target = strings.Replace(task, "123456789012", "222222222222", 1)
					}
					row := `{"arn":"` + service + `","configuration":{"Cluster":"` + parent + `","TaskDefinition":"` + target + `"}}`
					if mode == "definition" {
						row = `{"arn":"` + task + `","configuration":{"TaskRoleArn":"arn:aws:iam::123456789012:role/team/task","ExecutionRoleArn":"arn:aws:iam::123456789012:role/exec","ContainerDefinitions":[{"Environment":"private-response"}]}}`
					}
					data, err := json.Marshal(map[string][]string{"Results": {`{"arn":"` + ecsTestARN + `task-definition/web:2"}`, row}})
					if err != nil {
						t.Fatal(err)
					}
					return discoveryXML(200, string(data))
				}
				t.Fatal("unexpected broad ECS read")
				return nil, nil
			})
			if c.Status != inventory.Incomplete || len(c.Resources) != 1 {
				t.Fatal(c)
			}
			r := c.Resources[0]
			switch mode {
			case "service":
				if r.ID != service || !slices.Contains(r.Links, inventory.Link{Relation: "task-definition", Type: "aws_ecs_task_definition", ID: task, Inferred: true}) {
					t.Fatal(r)
				}
			case "definition":
				for relation, id := range map[string]string{"task-role": "task", "execution-role": "exec"} {
					if r.ID != task || !slices.Contains(r.Links, inventory.Link{Relation: relation, Type: "aws_iam_role", ID: id, Account: "123456789012", Region: "global", Inferred: true}) {
						t.Fatal(r)
					}
				}
			default:
				if r.ID != service || len(r.Links) != 1 || r.Links[0].ID != cluster {
					t.Fatal(r)
				}
			}
		})
	}
}
