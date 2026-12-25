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

func TestInventoryDataClusterMembers(t *testing.T) {
	c := dataScan(t, "aws_rds_cluster", func(req *http.Request) (*http.Response, error) {
		if req.FormValue("Action") != "DescribeDBClusters" {
			t.Fatal("unexpected detail call")
		}
		return discoveryXML(200, `<DescribeDBClustersResponse><DescribeDBClustersResult><DBClusters>
<DBCluster><DBClusterIdentifier>app</DBClusterIdentifier><DBClusterArn>arn:aws:rds:us-east-1:123456789012:cluster:app</DBClusterArn><Engine>aurora-mysql</Engine><Status>available</Status>
<KmsKeyId>arn:aws:kms:us-east-1:123456789012:alias/app</KmsKeyId><DBClusterMembers>
<DBClusterMember><DBInstanceIdentifier>a</DBInstanceIdentifier><IsClusterWriter>true</IsClusterWriter></DBClusterMember>
<DBClusterMember><DBInstanceIdentifier>b</DBInstanceIdentifier><IsClusterWriter>false</IsClusterWriter></DBClusterMember>
<DBClusterMember><DBInstanceIdentifier>c</DBInstanceIdentifier></DBClusterMember></DBClusterMembers></DBCluster>
<DBCluster><DBClusterIdentifier>other</DBClusterIdentifier><DBClusterArn>arn:aws:rds:us-east-1:123456789012:cluster:other</DBClusterArn><Engine>mysql</Engine><Status>available</Status>
<DBClusterMembers><DBClusterMember><DBInstanceIdentifier>other-node</DBInstanceIdentifier></DBClusterMember></DBClusterMembers></DBCluster>
</DBClusters></DescribeDBClustersResult></DescribeDBClustersResponse>`)
	})
	if c.Status != inventory.Complete || len(c.Resources) != 2 || len(c.Resources[1].Links) != 0 {
		t.Fatal(c)
	}
	for _, link := range []inventory.Link{
		{Relation: "writer", Type: "aws_rds_cluster_instance", ID: "a"},
		{Relation: "reader", Type: "aws_rds_cluster_instance", ID: "b"},
		{Relation: "member", Type: "aws_rds_cluster_instance", ID: "c"},
		{Relation: "encryption-key", Type: "aws_kms_alias", ID: "alias/app", Account: "123456789012", Region: "us-east-1"},
	} {
		if !slices.Contains(c.Resources[0].Links, link) {
			t.Fatal(c)
		}
	}
}

func TestInventoryDataInstanceGroupMemberships(t *testing.T) {
	c := dataScan(t, "aws_db_instance", func(req *http.Request) (*http.Response, error) {
		if req.FormValue("Action") != "DescribeDBInstances" {
			t.Fatal("must not fetch parameter values or option settings")
		}
		return discoveryXML(200, `<DescribeDBInstancesResponse><DescribeDBInstancesResult><DBInstances>
<DBInstance><DBInstanceIdentifier>app</DBInstanceIdentifier><DBInstanceArn>arn:aws:rds:us-east-1:123456789012:db:app</DBInstanceArn><DbiResourceId>db-ABCDEFGHIJKLMNOPQRSTUVWXYZ</DbiResourceId><Engine>mysql</Engine><DBInstanceStatus>available</DBInstanceStatus>
<DBParameterGroups><DBParameterGroup><DBParameterGroupName>params</DBParameterGroupName></DBParameterGroup></DBParameterGroups>
<OptionGroupMemberships><OptionGroupMembership><OptionGroupName>old</OptionGroupName><Status>pending-removal</Status></OptionGroupMembership><OptionGroupMembership><OptionGroupName>new</OptionGroupName><Status>pending-apply</Status></OptionGroupMembership></OptionGroupMemberships></DBInstance>
</DBInstances></DescribeDBInstancesResult></DescribeDBInstancesResponse>`)
	})
	if c.Status != inventory.Complete || len(c.Resources) != 1 || c.Resources[0].Config["option_group"] != "" || c.Resources[0].Config["parameter_group"] != "params" {
		t.Fatal(c)
	}
	for _, id := range []string{"old", "new"} {
		if !slices.Contains(c.Resources[0].Links, inventory.Link{Relation: "option-group", Type: "aws_db_option_group", ID: id}) {
			t.Fatal(c)
		}
	}
}

func TestInventoryDataProxyTargetPages(t *testing.T) {
	c := dataScan(t, "aws_db_proxy_target", func(req *http.Request) (*http.Response, error) {
		switch req.FormValue("Action") {
		case "DescribeDBProxies":
			return discoveryXML(200, `<DescribeDBProxiesResponse><DescribeDBProxiesResult><DBProxies>
<member><DBProxyName>denied</DBProxyName><DBProxyArn>arn:aws:rds:us-east-1:123456789012:db-proxy:prx-1</DBProxyArn></member>
<member><DBProxyName>app</DBProxyName><DBProxyArn>arn:aws:rds:us-east-1:123456789012:db-proxy:prx-2</DBProxyArn><Auth><member><SecretArn>private-response</SecretArn></member></Auth></member>
</DBProxies></DescribeDBProxiesResult></DescribeDBProxiesResponse>`)
		case "DescribeDBProxyTargets":
			if req.FormValue("TargetGroupName") != "default" {
				t.Fatal("unscoped target group")
			}
			if req.FormValue("DBProxyName") == "denied" {
				return discoveryXML(403, `<ErrorResponse><Error><Code>AccessDenied</Code></Error></ErrorResponse>`)
			}
			if req.FormValue("DBProxyName") != "app" {
				t.Fatal("unscoped proxy")
			}
			if req.FormValue("Marker") == "next" {
				return discoveryXML(200, `<DescribeDBProxyTargetsResponse><DescribeDBProxyTargetsResult><Targets><member><Type>TRACKED_CLUSTER</Type><RdsResourceId>aurora</RdsResourceId><Endpoint>private-response</Endpoint></member></Targets></DescribeDBProxyTargetsResult></DescribeDBProxyTargetsResponse>`)
			}
			return discoveryXML(200, `<DescribeDBProxyTargetsResponse><DescribeDBProxyTargetsResult><Targets>
<member><Type>RDS_INSTANCE</Type><RdsResourceId>writer</RdsResourceId><TrackedClusterId>aurora</TrackedClusterId></member>
<member><Type>RDS_INSTANCE</Type><RdsResourceId>standalone</RdsResourceId><TargetArn>arn:aws:rds:us-east-1:123456789012:db:standalone</TargetArn></member></Targets><Marker>next</Marker></DescribeDBProxyTargetsResult></DescribeDBProxyTargetsResponse>`)
		default:
			t.Fatal("unexpected proxy or database detail read")
			return nil, nil
		}
	})
	if c.Status != inventory.Incomplete || len(c.Resources) != 2 || c.Resources[0].ID != "app/default/RDS_INSTANCE/standalone" || len(c.Resources[0].Links) != 1 || !slices.Contains(c.Resources[0].Dependencies, "arn:aws:rds:us-east-1:123456789012:db:standalone") || !slices.Contains(c.Resources[1].Links, inventory.Link{Relation: "target", Type: "aws_rds_cluster", ID: "aurora"}) || !slices.Contains(c.Resources[1].Links, inventory.Link{Relation: "proxy", Type: "aws_db_proxy", ID: "app"}) {
		t.Fatal(c)
	}
}

func TestInventoryDataCacheTopology(t *testing.T) {
	c := dataScan(t, "aws_elasticache_replication_group", func(*http.Request) (*http.Response, error) {
		return discoveryXML(200, `<DescribeReplicationGroupsResponse><DescribeReplicationGroupsResult><ReplicationGroups><ReplicationGroup>
<ReplicationGroupId>app</ReplicationGroupId><ARN>arn:aws:elasticache:us-east-1:123456789012:replicationgroup:app</ARN><Status>available</Status><ClusterEnabled>false</ClusterEnabled><AutomaticFailover>enabled</AutomaticFailover>
<MemberClusters><ClusterId>node-a</ClusterId><ClusterId>node-b</ClusterId></MemberClusters><NodeGroups><NodeGroup><PrimaryEndpoint><Address>private-response</Address></PrimaryEndpoint></NodeGroup></NodeGroups>
<GlobalReplicationGroupInfo><GlobalReplicationGroupId>global-app</GlobalReplicationGroupId><GlobalReplicationGroupMemberRole>SECONDARY</GlobalReplicationGroupMemberRole></GlobalReplicationGroupInfo>
</ReplicationGroup></ReplicationGroups></DescribeReplicationGroupsResult></DescribeReplicationGroupsResponse>`)
	})
	if c.Status != inventory.Complete || len(c.Resources) != 1 {
		t.Fatal(c)
	}
	r := c.Resources[0]
	if r.Ownership != "unknown" || r.Config["global_role"] != "SECONDARY" || r.Config["cluster_enabled"] != "false" || r.Config["shard_count"] != "1" || r.Config["member_count"] != "2" || !slices.Contains(r.Links, inventory.Link{Relation: "member", Type: "aws_elasticache_cluster", ID: "node-a"}) || len(r.Dependencies) != 0 ||
		!slices.Contains(r.Links, inventory.Link{Relation: "global-group", Type: "aws_elasticache_global_replication_group", ID: "global-app", Region: "global"}) {
		t.Fatal(c)
	}
}

func TestInventoryDataSearchTopology(t *testing.T) {
	const cert = "arn:aws:acm:us-east-1:123456789012:certificate/aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"
	c := dataScan(t, "aws_opensearch_domain", func(req *http.Request) (*http.Response, error) {
		if req.URL.Path == "/2021-01-01/domain" {
			return discoveryXML(200, `{"DomainNames":[{"DomainName":"app"}]}`)
		}
		return discoveryXML(200, `{"DomainStatus":{"DomainName":"app","ARN":"arn:aws:es:us-east-1:123456789012:domain/app","Created":true,"EngineVersion":"OpenSearch_2.13","AccessPolicies":"private-response","ClusterConfig":{"InstanceCount":3,"ZoneAwarenessEnabled":true,"ZoneAwarenessConfig":{"AvailabilityZoneCount":3}},"NodeToNodeEncryptionOptions":{"Enabled":false},"DomainEndpointOptions":{"CustomEndpoint":"private-response","CustomEndpointEnabled":true,"CustomEndpointCertificateArn":"`+cert+`","EnforceHTTPS":true}}}`)
	})
	if c.Status != inventory.Complete || len(c.Resources) != 1 {
		t.Fatal(c)
	}
	r := c.Resources[0]
	if r.Config["instance_count"] != "3" || r.Config["availability_zone_count"] != "3" || r.Config["node_to_node_encryption"] != "false" || r.Config["enforce_https"] != "true" || !slices.Contains(r.Links, inventory.Link{Type: "aws_acm_certificate", Relation: "certificate", ID: cert, Account: "123456789012", Region: "us-east-1"}) {
		t.Fatal(c)
	}
}

func TestInventoryDataEncryptionFailureCoverage(t *testing.T) {
	for _, tc := range []struct{ code, status string }{
		{"ServerSideEncryptionConfigurationNotFoundError", inventory.Complete},
		{"NoSuchBucket", inventory.Incomplete},
		{"AccessDenied", inventory.Incomplete},
	} {
		t.Run(tc.code, func(t *testing.T) {
			c := dataScan(t, "aws_s3_bucket_server_side_encryption_configuration", func(req *http.Request) (*http.Response, error) {
				if req.URL.Query().Get("bucket-region") == "us-east-1" {
					return discoveryXML(200, `<ListAllMyBucketsResult><Buckets><Bucket><Name>denied</Name><BucketRegion>us-east-1</BucketRegion></Bucket><Bucket><Name>app</Name><BucketRegion>us-east-1</BucketRegion></Bucket></Buckets></ListAllMyBucketsResult>`)
				}
				if !req.URL.Query().Has("encryption") {
					t.Fatal("unexpected bucket detail read")
				}
				if strings.HasPrefix(req.URL.Host, "denied.") || req.URL.Path == "/denied" {
					return discoveryXML(404, `<Error><Code>`+tc.code+`</Code><Message>private-response</Message></Error>`)
				}
				return discoveryXML(200, `<ServerSideEncryptionConfiguration><Rule><ApplyServerSideEncryptionByDefault><SSEAlgorithm>AES256</SSEAlgorithm></ApplyServerSideEncryptionByDefault></Rule></ServerSideEncryptionConfiguration>`)
			})
			if c.Status != tc.status || len(c.Resources) != 1 || c.Resources[0].ID != "app" || c.Resources[0].Ownership != "unknown" || len(c.Resources[0].Links) != 1 {
				t.Fatal(c)
			}
		})
	}
}

func TestInventoryDataBucketEncryption(t *testing.T) {
	c := dataScan(t, "aws_s3_bucket_server_side_encryption_configuration", func(req *http.Request) (*http.Response, error) {
		if req.URL.Query().Get("bucket-region") == "us-east-1" {
			return discoveryXML(200, `<ListAllMyBucketsResult><Buckets><Bucket><Name>app-bucket</Name><BucketRegion>us-east-1</BucketRegion></Bucket></Buckets></ListAllMyBucketsResult>`)
		}
		if !req.URL.Query().Has("encryption") || req.Header.Get("X-Amz-Expected-Bucket-Owner") != "123456789012" {
			t.Fatal("unexpected bucket read")
		}
		return discoveryXML(200, `<ServerSideEncryptionConfiguration><Rule><ApplyServerSideEncryptionByDefault><SSEAlgorithm>aws:kms</SSEAlgorithm><KMSMasterKeyID>arn:aws:kms:us-east-1:222222222222:alias/backup</KMSMasterKeyID></ApplyServerSideEncryptionByDefault><BucketKeyEnabled>false</BucketKeyEnabled></Rule></ServerSideEncryptionConfiguration>`)
	})
	if c.Status != inventory.Complete || len(c.Resources) != 1 {
		t.Fatal(c)
	}
	r := c.Resources[0]
	if r.Ownership != "unknown" || r.Config["algorithm"] != "aws:kms" || r.Config["bucket_key_enabled"] != "false" || !slices.Contains(r.Links, inventory.Link{Relation: "bucket", Type: "aws_s3_bucket", ID: "app-bucket"}) || !slices.Contains(r.Links, inventory.Link{Relation: "encryption-key", Type: "aws_kms_alias", ID: "alias/backup", Region: "us-east-1", Account: "222222222222"}) {
		t.Fatal(c)
	}
}
