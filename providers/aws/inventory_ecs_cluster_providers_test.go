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

const testECS = "arn:aws:ecs:us-east-1:123456789012:"

func testCluster(name, body string) string {
	return `{"clusterName":"` + name + `","clusterArn":"` + testECS + `cluster/` + name + `","status":"ACTIVE"` + body + `}`
}

func ecsOperation(r *http.Request) string { return arnLastSegment(r.Header.Get("X-Amz-Target"), ".") }

func TestInventoryClusterProviders(t *testing.T) {
	const custom = `,"capacityProviders":["workers","FARGATE","pool"],"defaultCapacityProviderStrategy":[{"capacityProvider":"pool","weight":2},{"capacityProvider":"FARGATE","base":1,"weight":1}]`
	const secrets = `,"tags":[{"key":"k","value":"private-response"}],"settings":[{"name":"containerInsights","value":"private-response"}],"configuration":{"executeCommandConfiguration":{"logConfiguration":{"s3BucketName":"private-response"}}}`
	lists := 0
	c := computeFixture(t, "aws_ecs_cluster_capacity_providers", func(r *http.Request) (*http.Response, error) {
		switch op := ecsOperation(r); op {
		case "ListClusters":
			lists++
			if lists == 1 {
				return discoveryXML(200, `{"clusterArns":["`+testECS+`cluster/dev","`+testECS+`cluster/gone"],"nextToken":"more"}`)
			}
			return discoveryXML(200, `{"clusterArns":["`+testECS+`cluster/empty"]}`)
		case "DescribeClusters":
			if lists == 1 {
				gone := strings.Replace(testCluster("gone", `,"capacityProviders":[]`), "ACTIVE", "INACTIVE", 1)
				return discoveryXML(200, `{"clusters":[`+gone+`,`+testCluster("dev", custom+secrets)+`]}`)
			}
			return discoveryXML(200, `{"clusters":[`+testCluster("empty", `,"capacityProviders":[],"defaultCapacityProviderStrategy":[]`)+`]}`)
		case "DescribeCapacityProviders":
			return discoveryXML(200, `{"capacityProviders":[{"name":"FARGATE"},{"name":"pool","capacityProviderArn":"`+testECS+`capacity-provider/pool"},{"name":"workers","capacityProviderArn":"`+testECS+`capacity-provider/dev/workers"}]}`)
		default:
			t.Fatalf("unexpected read %s", op)
			return nil, nil
		}
	})
	if c.Status != inventory.Complete || len(c.Resources) != 2 || c.Resources[0].ID != "dev" || c.Resources[1].ID != "empty" {
		t.Fatalf("unexpected associations: %+v", c)
	}
	dev, empty := c.Resources[0], c.Resources[1]
	checkOptional(t, dev, map[string]string{"capacity_providers": "FARGATE,pool,workers", "default_capacity_provider_strategy": "FARGATE:base=1:weight=1,pool:base=0:weight=2"})
	checkOptional(t, empty, map[string]string{"capacity_providers": inventory.NotSet, "default_capacity_provider_strategy": inventory.NotSet})
	if !slices.Equal(dev.Links, []inventory.Link{
		{Relation: "capacity-provider", Type: "aws_ecs_capacity_provider", ID: testECS + "capacity-provider/dev/workers"},
		{Relation: "capacity-provider", Type: "aws_ecs_capacity_provider", ID: testECS + "capacity-provider/pool"},
		{Relation: "cluster", Type: "aws_ecs_cluster", ID: testECS + "cluster/dev"},
	}) {
		t.Errorf("unexpected links: %+v", dev.Links)
	}
	if dev.Ownership != "unknown" || empty.Ownership != "unknown" {
		t.Error("a cluster does not prove who manages its providers")
	}
}

func TestInventoryClusterProvidersPartialReads(t *testing.T) {
	const pool = `,"capacityProviders":["pool"],"defaultCapacityProviderStrategy":[]`
	const listed = `{"clusterArns":["` + testECS + `cluster/dev"]}`
	for _, tc := range []struct {
		name, list, clusters, providers string
		want                            string
		rows                            int
	}{
		{"list denied", "", "", "", inventory.Denied, 0},
		{"clusters missing from list", `{}`, "", "", inventory.Incomplete, 0},
		{"description denied", listed, "", "", inventory.Incomplete, 0},
		{"cluster unaccounted for", listed, `{"clusters":[]}`, "", inventory.Incomplete, 0},
		{"cluster failed", listed, `{"clusters":[],"failures":[{"reason":"private-response"}]}`, "", inventory.Incomplete, 0},
		{"another cluster", listed, `{"clusters":[` + testCluster("other", pool) + `]}`, "", inventory.Incomplete, 0},
		{"providers unreported", listed, `{"clusters":[` + testCluster("dev", "") + `]}`, "", inventory.Incomplete, 1},
		{"providers denied", listed, `{"clusters":[` + testCluster("dev", pool) + `]}`, "", inventory.Incomplete, 1},
		{"provider missing", listed, `{"clusters":[` + testCluster("dev", pool) + `]}`, `{"capacityProviders":[]}`, inventory.Incomplete, 1},
		{"provider in another account", listed, `{"clusters":[` + testCluster("dev", pool) + `]}`, `{"capacityProviders":[{"name":"pool","capacityProviderArn":"arn:aws:ecs:us-east-1:222222222222:capacity-provider/pool"}]}`, inventory.Incomplete, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := computeFixture(t, "aws_ecs_cluster_capacity_providers", func(r *http.Request) (*http.Response, error) {
				body := map[string]string{"ListClusters": tc.list, "DescribeClusters": tc.clusters, "DescribeCapacityProviders": tc.providers}[ecsOperation(r)]
				if body == "" {
					return discoveryXML(400, `{"__type":"AccessDeniedException","message":"private-response"}`)
				}
				return discoveryXML(200, body)
			})
			if c.Status != tc.want || len(c.Resources) != tc.rows {
				t.Fatalf("unexpected collection: %+v", c)
			}
			for _, r := range c.Resources {
				if !slices.Equal(r.Links, []inventory.Link{{Relation: "cluster", Type: "aws_ecs_cluster", ID: testECS + "cluster/dev"}}) {
					t.Errorf("unproved provider link: %+v", r.Links)
				}
			}
		})
	}
}

// Each cluster has its own provider read, so one refusal says nothing about the
// clusters after it, on the same page or a later one.
func TestInventoryClusterProvidersFailureIsolated(t *testing.T) {
	const pool = `,"capacityProviders":["pool"],"defaultCapacityProviderStrategy":[]`
	lists := 0
	c := computeFixture(t, "aws_ecs_cluster_capacity_providers", func(r *http.Request) (*http.Response, error) {
		switch op := ecsOperation(r); op {
		case "ListClusters":
			if lists++; lists == 1 {
				return discoveryXML(200, `{"clusterArns":["`+testECS+`cluster/a","`+testECS+`cluster/b"],"nextToken":"more"}`)
			}
			return discoveryXML(200, `{"clusterArns":["`+testECS+`cluster/c"]}`)
		case "DescribeClusters":
			if lists == 1 {
				return discoveryXML(200, `{"clusters":[`+testCluster("a", pool)+`,`+testCluster("b", strings.Replace(pool, "pool", "FARGATE", 1))+`]}`)
			}
			return discoveryXML(200, `{"clusters":[`+testCluster("c", pool)+`]}`)
		}
		if lists == 1 {
			return discoveryXML(400, `{"__type":"AccessDeniedException","message":"private-response"}`)
		}
		return discoveryXML(200, `{"capacityProviders":[{"name":"pool","capacityProviderArn":"`+testECS+`capacity-provider/pool"}]}`)
	})
	if c.Status != inventory.Incomplete || len(c.Resources) != 3 {
		t.Fatalf("lost a readable cluster: %+v", c)
	}
	for i, links := range []int{1, 1, 2} {
		if r := c.Resources[i]; r.Config["capacity_providers"] == "" || len(r.Links) != links {
			t.Errorf("%s: %+v", r.ID, r)
		}
	}
}

func TestInventoryClusterProvidersFields(t *testing.T) {
	const kind = "aws_ecs_cluster_capacity_providers"
	checkFieldRows(t, kind, []fieldRow{
		{`,"capacityProviders":["FARGATE_SPOT","FARGATE"],"defaultCapacityProviderStrategy":[{"capacityProvider":"FARGATE","weight":1}]`,
			map[string]string{"capacity_providers": "FARGATE,FARGATE_SPOT", "default_capacity_provider_strategy": "FARGATE:base=0:weight=1"}},
		{`,"capacityProviders":["FARGATE"],"defaultCapacityProviderStrategy":[]`,
			map[string]string{"capacity_providers": "FARGATE", "default_capacity_provider_strategy": inventory.NotSet}},
		{`,"capacityProviders":[]`, map[string]string{"capacity_providers": inventory.NotSet, "default_capacity_provider_strategy": ""}},
	}, func(body string) inventory.Collection {
		return computeFixture(t, kind, func(r *http.Request) (*http.Response, error) {
			return inventoryResponse(t, map[string]string{
				"ListClusters":     `{"clusterArns":["` + testECS + `cluster/dev"]}`,
				"DescribeClusters": `{"clusters":[` + testCluster("dev", body) + `]}`,
			}, r)
		})
	})
}
