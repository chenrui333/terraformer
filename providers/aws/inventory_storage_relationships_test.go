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

func TestInventoryStorageRelationships(t *testing.T) {
	for _, tc := range []struct {
		kind, body string
		want       inventory.Link
	}{
		{"aws_dms_event_subscription", `{"EventSubscriptionsList":[{"CustSubscriptionId":"alarms","CustomerAwsId":"123456789012","SourceType":"replication-instance","SourceIdsList":["app"],"SnsTopicArn":"arn:aws:sns:us-east-1:123456789012:events"}]}`,
			inventory.Link{Type: "aws_dms_replication_instance", ID: "app", Relation: "event-source"}},
		{"aws_opensearch_outbound_connection", `{"Connections":[{"ConnectionId":"ccs-1234","LocalDomainInfo":{"AWSDomainInformation":{"DomainName":"orders","OwnerId":"123456789012","Region":"us-east-1"}},"RemoteDomainInfo":{"AWSDomainInformation":{"DomainName":"archive","OwnerId":"222222222222","Region":"eu-west-1"}},"ConnectionStatus":{"Message":"private-response"}}]}`,
			inventory.Link{Type: "aws_opensearch_domain", ID: "arn:aws:es:eu-west-1:222222222222:domain/archive", Relation: "remote-domain", Region: "eu-west-1", Account: "222222222222"}},
		{"aws_elasticache_cluster", `<DescribeCacheClustersResponse><DescribeCacheClustersResult><CacheClusters><CacheCluster><CacheClusterId>orders-001</CacheClusterId><ARN>arn:aws:elasticache:us-east-1:123456789012:cluster:orders-001</ARN><ReplicationGroupId>orders</ReplicationGroupId><ConfigurationEndpoint><Address>private-response</Address></ConfigurationEndpoint></CacheCluster></CacheClusters></DescribeCacheClustersResult></DescribeCacheClustersResponse>`,
			inventory.Link{Type: "aws_elasticache_replication_group", ID: "orders", Relation: "replication-group"}},
		{"aws_dynamodb_global_table", `{"GlobalTables":[{"GlobalTableName":"orders","ReplicationGroup":[{"RegionName":"us-east-1"},{"RegionName":"eu-west-1"}]}]}`,
			inventory.Link{Type: "aws_dynamodb_table", ID: "orders", Relation: "replica", Region: "eu-west-1", Account: "123456789012"}},
		{"aws_dynamodb_table", `{"Table":{"TableName":"orders","TableArn":"arn:aws:dynamodb:us-east-1:123456789012:table/orders","Replicas":[{"RegionName":"us-east-1"},{"RegionName":"eu-west-1","ReplicaArn":"arn:aws:dynamodb:eu-west-1:222222222222:table/orders"}]}}`,
			inventory.Link{Type: "aws_dynamodb_table", ID: "orders", Relation: "replica", Region: "eu-west-1", Account: "222222222222"}},
		{"aws_rds_cluster", `<DescribeDBClustersResponse><DescribeDBClustersResult><DBClusters><DBCluster><DBClusterIdentifier>orders</DBClusterIdentifier><DBClusterArn>arn:aws:rds:us-east-1:123456789012:cluster:orders</DBClusterArn><Engine>aurora-mysql</Engine><Status>available</Status><ReplicationSourceIdentifier>arn:aws:rds:us-west-2:123456789012:cluster:primary</ReplicationSourceIdentifier></DBCluster></DBClusters></DescribeDBClustersResult></DescribeDBClustersResponse>`,
			inventory.Link{Type: "aws_rds_cluster", ID: "primary", Relation: "replica-source", Region: "us-west-2", Account: "123456789012"}},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			c := dataScan(t, tc.kind, func(req *http.Request) (*http.Response, error) {
				target := req.Header.Get("X-Amz-Target")
				if strings.HasSuffix(target, ".ListTables") {
					return discoveryXML(200, `{"TableNames":["orders"]}`)
				}
				if tc.kind == "aws_dms_event_subscription" && !strings.HasSuffix(target, ".DescribeEventSubscriptions") {
					t.Fatal("unexpected DMS detail read")
				}
				return discoveryXML(200, tc.body)
			})
			if c.Status != inventory.Complete || len(c.Resources) != 1 || !slices.Contains(c.Resources[0].Links, tc.want) {
				t.Fatal(c)
			}
			if tc.kind == "aws_dynamodb_table" && (len(c.Resources[0].Links) != 1 || c.Resources[0].Ownership != "unknown") {
				t.Fatal("self link or local adoption of a global replica")
			}
		})
	}
}
