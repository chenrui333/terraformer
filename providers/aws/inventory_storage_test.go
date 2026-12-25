// SPDX-License-Identifier: Apache-2.0

//go:build !tfm_select || !tfm_aws || !tfm_aws_core

package aws

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/internal/inventory"
)

func TestInventoryStorageGlobals(t *testing.T) {
	for _, tc := range []struct {
		kind, action, body string
		want               inventory.Link
	}{
		{"aws_rds_global_cluster", "DescribeGlobalClusters", `<GlobalClusters><GlobalClusterMember><GlobalClusterIdentifier>orders</GlobalClusterIdentifier><GlobalClusterArn>arn:aws:rds::123456789012:global-cluster:orders</GlobalClusterArn><Engine>aurora-mysql</Engine><DatabaseName>private-response</DatabaseName>
<GlobalClusterMembers><GlobalClusterMember><DBClusterArn>arn:aws:rds:eu-west-1:123456789012:cluster:orders-west</DBClusterArn><IsWriter>false</IsWriter></GlobalClusterMember></GlobalClusterMembers></GlobalClusterMember></GlobalClusters>`,
			inventory.Link{Type: "aws_rds_cluster", Relation: "reader", ID: "orders-west", Account: "123456789012", Region: "eu-west-1"}},
		{"aws_elasticache_global_replication_group", "DescribeGlobalReplicationGroups", `<GlobalReplicationGroups><GlobalReplicationGroup><GlobalReplicationGroupId>abcde-orders</GlobalReplicationGroupId><ARN>arn:aws:elasticache::123456789012:globalreplicationgroup:abcde-orders</ARN>
<Members><GlobalReplicationGroupMember><Role>PRIMARY</Role><ReplicationGroupRegion>us-west-2</ReplicationGroupRegion><ReplicationGroupId>orders</ReplicationGroupId></GlobalReplicationGroupMember></Members></GlobalReplicationGroup></GlobalReplicationGroups>`,
			inventory.Link{Type: "aws_elasticache_replication_group", Relation: "primary", ID: "orders", Account: "123456789012", Region: "us-west-2"}},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			cfg := inventoryConfig(func(req *http.Request) (*http.Response, error) {
				if strings.HasPrefix(req.URL.Host, "sts.") {
					return discoveryXML(200, inventoryIdentity)
				}
				if req.ParseForm() != nil || req.Form.Get("Action") != tc.action || tc.action == "DescribeGlobalReplicationGroups" && req.Form.Get("ShowMemberInfo") != "true" {
					t.Fatal("unexpected global read")
				}
				return discoveryXML(200, "<"+tc.action+"Response><"+tc.action+"Result>"+tc.body+"</"+tc.action+"Result></"+tc.action+"Response>")
			})
			s, err := scanInventory(t.Context(), cfg, "global", []string{tc.kind})
			if err != nil {
				t.Fatal(err)
			}
			c := s.Collections[0]
			b, err := json.Marshal(c)
			if err != nil || strings.Contains(string(b), "private-response") || c.Status != inventory.Complete || len(c.Resources) != 1 || !slices.Contains(c.Resources[0].Links, tc.want) || c.Resources[0].Ownership != "unknown" {
				t.Fatal("incorrect global projection")
			}
		})
	}
}

func TestInventoryStorageSnapshots(t *testing.T) {
	c := dataScan(t, "aws_db_snapshot", func(req *http.Request) (*http.Response, error) {
		if req.ParseForm() != nil || req.Form.Get("SnapshotType") != "manual" || req.Form.Get("Action") != "DescribeDBSnapshots" {
			t.Fatal("expected manual snapshots only")
		}
		return discoveryXML(200, `<DescribeDBSnapshotsResponse><DescribeDBSnapshotsResult><DBSnapshots>
<DBSnapshot><DBSnapshotIdentifier>copy</DBSnapshotIdentifier><SnapshotType>manual</SnapshotType><DBSnapshotArn>arn:aws:rds:us-east-1:123456789012:snapshot:copy</DBSnapshotArn><DBInstanceIdentifier>app</DBInstanceIdentifier><SourceDBSnapshotIdentifier>arn:aws:rds:eu-west-1:222222222222:snapshot:original</SourceDBSnapshotIdentifier><MasterUsername>private-response</MasterUsername><Encrypted>false</Encrypted></DBSnapshot>
<DBSnapshot><DBSnapshotIdentifier>rds:daily</DBSnapshotIdentifier><SnapshotType>automated</SnapshotType></DBSnapshot></DBSnapshots></DescribeDBSnapshotsResult></DescribeDBSnapshotsResponse>`)
	})
	want := inventory.Link{Relation: "copy-source", Type: "aws_db_snapshot", ID: "original", Region: "eu-west-1", Account: "222222222222"}
	if c.Status != inventory.Complete || len(c.Resources) != 1 || c.Resources[0].Config["encrypted"] != "false" || !slices.Equal(c.Resources[0].Links, []inventory.Link{want}) {
		t.Fatal(c)
	}
	c = dataScan(t, "aws_db_cluster_snapshot", func(req *http.Request) (*http.Response, error) {
		if req.ParseForm() != nil || req.Form.Get("SnapshotType") != "manual" || req.Form.Get("Action") != "DescribeDBClusterSnapshots" {
			t.Fatal("expected manual cluster snapshots only")
		}
		if req.Form.Get("Marker") == "again" {
			return discoveryXML(403, `<ErrorResponse><Error><Code>AccessDenied</Code></Error></ErrorResponse>`)
		}
		return discoveryXML(200, `<DescribeDBClusterSnapshotsResponse><DescribeDBClusterSnapshotsResult><DBClusterSnapshots><DBClusterSnapshot><DBClusterSnapshotIdentifier>release</DBClusterSnapshotIdentifier><SnapshotType>manual</SnapshotType><DBClusterSnapshotArn>arn:aws:rds:us-east-1:123456789012:cluster-snapshot:release</DBClusterSnapshotArn><DBClusterIdentifier>orders</DBClusterIdentifier><StorageEncrypted>true</StorageEncrypted></DBClusterSnapshot></DBClusterSnapshots><Marker>again</Marker></DescribeDBClusterSnapshotsResult></DescribeDBClusterSnapshotsResponse>`)
	})
	if c.Status != inventory.Incomplete || len(c.Resources) != 1 || !slices.Contains(c.Resources[0].Links, inventory.Link{Type: "aws_rds_cluster", Relation: "snapshot-of", ID: "orders", Inferred: true}) {
		t.Fatal(c)
	}
}
