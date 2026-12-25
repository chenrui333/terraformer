// SPDX-License-Identifier: Apache-2.0

//go:build !tfm_select || !tfm_aws || !tfm_aws_core

package aws

import (
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/internal/inventory"
)

func dataScan(t *testing.T, kind string, respond discoveryHTTPClient) inventory.Collection {
	t.Helper()
	cfg := inventoryConfig(func(req *http.Request) (*http.Response, error) {
		if strings.HasPrefix(req.Host, "sts.") || strings.HasPrefix(req.URL.Host, "sts.") {
			return discoveryXML(200, inventoryIdentity)
		}
		return respond(req)
	})
	s, err := scanInventory(t.Context(), cfg, cfg.Region, []string{kind})
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(s)
	if err != nil || strings.Contains(string(data), "private-response") {
		t.Fatal("unexpected disclosure")
	}
	c := s.Collections[0]
	spec, ok := inventory.Lookup(kind)
	if !ok {
		t.Fatal("unknown inventory type")
	}
	for _, r := range c.Resources {
		if spec.StateID != nil && !spec.StateID.MatchString(r.ID) {
			t.Fatalf("wrong state id %q", r.ID)
		}
		for field := range r.Config {
			// Replica references are informational, not required parity fields.
			replica := (kind == "aws_db_instance" || kind == "aws_rds_cluster_instance") && (field == "replica_source" || field == "read_replicas")
			if !replica && !slices.Contains(spec.Fields, field) {
				t.Fatalf("unregistered field %s", field)
			}
		}
	}
	return c
}

func TestInventoryDataAurora(t *testing.T) {
	c := dataScan(t, "aws_rds_cluster_instance", func(req *http.Request) (*http.Response, error) {
		if err := req.ParseForm(); err != nil || req.Form.Get("Action") != "DescribeDBInstances" || req.Form.Get("Filters.Filter.1.Name") != "engine" {
			t.Fatal("expected Aurora-only read")
		}
		var engines []string
		for key, values := range req.Form {
			if strings.HasPrefix(key, "Filters.Filter.1.Values.") {
				engines = append(engines, values...)
			}
		}
		slices.Sort(engines)
		if !slices.Equal(engines, []string{"aurora-mysql", "aurora-postgresql"}) {
			t.Fatalf("unsupported Aurora engine filter: %v", engines)
		}
		return discoveryXML(200, `<DescribeDBInstancesResponse><DescribeDBInstancesResult><DBInstances>
 <DBInstance><Engine>aurora-postgresql</Engine><DBInstanceIdentifier>node</DBInstanceIdentifier><DBClusterIdentifier>app</DBClusterIdentifier><DBInstanceArn>arn:aws:rds:us-east-1:123456789012:db:node</DBInstanceArn><DBInstanceStatus>available</DBInstanceStatus><MasterUsername>private-response</MasterUsername><DBParameterGroups><DBParameterGroup><DBParameterGroupName>params</DBParameterGroupName></DBParameterGroup></DBParameterGroups></DBInstance>
 <DBInstance><Engine>mysql</Engine><DBClusterIdentifier>other</DBClusterIdentifier><DBInstanceIdentifier>multi-az</DBInstanceIdentifier></DBInstance>
 </DBInstances></DescribeDBInstancesResult></DescribeDBInstancesResponse>`)
	})
	if c.Status != "complete" || len(c.Resources) != 1 || c.Resources[0].Ownership != "account" || c.Resources[0].ID != "node" || !slices.Contains(c.Resources[0].Links, inventory.Link{Type: "aws_rds_cluster", Relation: "cluster", ID: "app"}) || !slices.Contains(c.Resources[0].Links, inventory.Link{Type: "aws_db_parameter_group", Relation: "parameter-group", ID: "params"}) {
		t.Fatal(c)
	}
}

func TestInventoryDataARNBoundaries(t *testing.T) {
	c := dataScan(t, "aws_db_parameter_group", func(*http.Request) (*http.Response, error) {
		return discoveryXML(200, `<DescribeDBParameterGroupsResponse><DescribeDBParameterGroupsResult><DBParameterGroups>
<DBParameterGroup><DBParameterGroupName>foreign</DBParameterGroupName><DBParameterGroupFamily>mysql8.0</DBParameterGroupFamily><DBParameterGroupArn>arn:aws:rds:us-east-1:222222222222:pg:foreign</DBParameterGroupArn></DBParameterGroup>
<DBParameterGroup><DBParameterGroupName>wrong</DBParameterGroupName><DBParameterGroupFamily>mysql8.0</DBParameterGroupFamily><DBParameterGroupArn>arn:aws-cn:rds:us-east-1:123456789012:pg:wrong</DBParameterGroupArn></DBParameterGroup>
</DBParameterGroups></DescribeDBParameterGroupsResult></DescribeDBParameterGroupsResponse>`)
	})
	if c.Status != inventory.Incomplete || len(c.Resources) != 1 || c.Resources[0].ID != "foreign" || c.Resources[0].OwnerAccount != "222222222222" {
		t.Fatal(c)
	}
}

func TestInventoryDataDetailFailurePreservesSiblings(t *testing.T) {
	for _, kind := range []string{"aws_opensearch_domain", "aws_dynamodb_table", "aws_s3_bucket_replication_configuration"} {
		t.Run(kind, func(t *testing.T) {
			calls := 0
			c := dataScan(t, kind, func(*http.Request) (*http.Response, error) {
				calls++
				if calls == 2 {
					if kind == "aws_s3_bucket_replication_configuration" {
						return discoveryXML(403, `<Error><Code>AccessDenied</Code><Message>private-response</Message></Error>`)
					}
					return discoveryXML(403, `{"__type":"AccessDeniedException","message":"private-response"}`)
				}
				switch kind {
				case "aws_opensearch_domain":
					if calls == 1 {
						return discoveryXML(200, `{"DomainNames":[{"DomainName":"denied"},{"DomainName":"app"}]}`)
					}
					return discoveryXML(200, `{"DomainStatus":{"DomainName":"app","ARN":"arn:aws:es:us-east-1:123456789012:domain/app","EngineVersion":"OpenSearch_2.13"}}`)
				case "aws_dynamodb_table":
					if calls == 1 {
						return discoveryXML(200, `{"TableNames":["denied","app"]}`)
					}
					return discoveryXML(200, `{"Table":{"TableName":"app","TableArn":"arn:aws:dynamodb:us-east-1:123456789012:table/app"}}`)
				default:
					if calls == 1 {
						return discoveryXML(200, `<ListAllMyBucketsResult><Buckets><Bucket><Name>denied</Name><BucketRegion>us-east-1</BucketRegion></Bucket><Bucket><Name>app</Name><BucketRegion>us-east-1</BucketRegion></Bucket></Buckets></ListAllMyBucketsResult>`)
					}
					return discoveryXML(200, `<ReplicationConfiguration><Rule><Status>Enabled</Status><Destination><Bucket>arn:aws:s3:::backup</Bucket></Destination></Rule></ReplicationConfiguration>`)
				}
			})
			if c.Status != inventory.Incomplete || c.Permission != "" || len(c.Resources) != 1 || c.Resources[0].Name != "app" {
				t.Fatal(c)
			}
		})
	}
}

func TestInventoryDataGroupPages(t *testing.T) {
	for _, mode := range []string{"success", "later-denied", "denied", "malformed"} {
		t.Run(mode, func(t *testing.T) {
			calls := 0
			c := dataScan(t, "aws_db_parameter_group", func(req *http.Request) (*http.Response, error) {
				calls++
				if err := req.ParseForm(); err != nil || req.Form.Get("Action") != "DescribeDBParameterGroups" || calls > 2 || calls == 2 && req.Form.Get("Marker") != "next" {
					t.Fatal("unexpected query")
				}
				if mode == "denied" || mode == "later-denied" && calls == 2 {
					return discoveryXML(403, `<ErrorResponse><Error><Code>AccessDenied</Code><Message>private-response</Message></Error></ErrorResponse>`)
				}
				if mode == "malformed" {
					return discoveryXML(200, `<DescribeDBParameterGroupsResponse><DescribeDBParameterGroupsResult/></DescribeDBParameterGroupsResponse>`)
				}
				if calls == 1 {
					return discoveryXML(200, `<DescribeDBParameterGroupsResponse><DescribeDBParameterGroupsResult><DBParameterGroups/><Marker>next</Marker></DescribeDBParameterGroupsResult></DescribeDBParameterGroupsResponse>`)
				}
				return discoveryXML(200, `<DescribeDBParameterGroupsResponse><DescribeDBParameterGroupsResult><DBParameterGroups>
 <DBParameterGroup><DBParameterGroupName>default.postgres16</DBParameterGroupName><DBParameterGroupArn>arn:aws:rds:us-east-1:123456789012:pg:default.postgres16</DBParameterGroupArn><DBParameterGroupFamily>postgres16</DBParameterGroupFamily></DBParameterGroup>
 <DBParameterGroup><DBParameterGroupName>foreign</DBParameterGroupName><DBParameterGroupArn>arn:aws:rds:us-east-1:222222222222:pg:foreign</DBParameterGroupArn><DBParameterGroupFamily>postgres16</DBParameterGroupFamily></DBParameterGroup>
 <DBParameterGroup><DBParameterGroupName>missing-owner</DBParameterGroupName><DBParameterGroupFamily>postgres16</DBParameterGroupFamily></DBParameterGroup>
 </DBParameterGroups></DescribeDBParameterGroupsResult></DescribeDBParameterGroupsResponse>`)
			})
			switch mode {
			case "success":
				if c.Status != "complete" || len(c.Resources) != 3 || c.Resources[0].Ownership == "account" || c.Resources[0].Config["default_group"] != "true" || c.Resources[1].Ownership != "external" || c.Resources[2].Ownership != "unknown" {
					t.Fatal(c)
				}
			case "denied":
				if c.Status != "denied" || c.Permission != "rds:DescribeDBParameterGroups" {
					t.Fatal(c)
				}
			default:
				if c.Status != "incomplete" {
					t.Fatal(c)
				}
			}
		})
	}
}

func TestInventoryDataS3Selection(t *testing.T) {
	for _, kind := range []string{"aws_s3_bucket", "aws_s3_bucket_replication_configuration"} {
		t.Run(kind, func(t *testing.T) {
			c := dataScan(t, kind, func(req *http.Request) (*http.Response, error) {
				if req.URL.Query().Has("replication") {
					if kind == "aws_s3_bucket" || req.Header.Get("X-Amz-Expected-Bucket-Owner") != "123456789012" {
						t.Fatal("unscoped replication call")
					}
					return discoveryXML(200, `<ReplicationConfiguration><Role>arn:aws:iam::123456789012:role/replicate</Role>
<Rule><Status>Enabled</Status><Prefix>private-response</Prefix><SourceSelectionCriteria><SseKmsEncryptedObjects><Status>Enabled</Status></SseKmsEncryptedObjects></SourceSelectionCriteria><Destination><Bucket>arn:aws:s3:::backup</Bucket><Account>222222222222</Account><EncryptionConfiguration><ReplicaKmsKeyID>arn:aws:kms:eu-west-1:222222222222:key/aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee</ReplicaKmsKeyID></EncryptionConfiguration></Destination></Rule>
<Rule><Status>Disabled</Status><Destination><Bucket>arn:aws:s3:::old-bucket</Bucket></Destination></Rule></ReplicationConfiguration>`)
				}
				if req.URL.Query().Get("bucket-region") != "us-east-1" {
					t.Fatal("unscoped bucket listing")
				}
				return discoveryXML(200, `<ListAllMyBucketsResult><Buckets><Bucket><Name>app-bucket</Name><BucketRegion>us-east-1</BucketRegion></Bucket></Buckets></ListAllMyBucketsResult>`)
			})
			if c.Status != "complete" || len(c.Resources) != 1 || c.Resources[0].ID != "app-bucket" {
				t.Fatal(c)
			}
			if fields := c.Resources[0].Config; kind != "aws_s3_bucket" && (fields["rule_count"] != "2" || fields["enabled_rule_count"] != "1" || fields["kms_source_rule_count"] != "1") {
				t.Fatal(c)
			}
			if kind != "aws_s3_bucket" && !slices.Contains(c.Resources[0].Dependencies, "arn:aws:s3:::backup,222222222222") {
				t.Fatal(c)
			}
			if kind != "aws_s3_bucket" && !slices.Contains(c.Resources[0].Links, inventory.Link{Type: "aws_kms_key", Relation: "replica-key", ID: "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee", Account: "222222222222", Region: "eu-west-1"}) {
				t.Fatal(c)
			}
		})
	}
}

func TestInventoryDataReplicationAbsence(t *testing.T) {
	for _, tc := range []struct {
		code, status string
		httpStatus   int
	}{
		{"ReplicationConfigurationNotFoundError", "complete", 404},
		{"NoSuchBucket", "incomplete", 404},
		{"AccessDenied", "incomplete", 403},
	} {
		t.Run(tc.code, func(t *testing.T) {
			c := dataScan(t, "aws_s3_bucket_replication_configuration", func(req *http.Request) (*http.Response, error) {
				if req.URL.Query().Has("replication") {
					return discoveryXML(tc.httpStatus, `<Error><Code>`+tc.code+`</Code><Message>private-response</Message></Error>`)
				}
				return discoveryXML(200, `<ListAllMyBucketsResult><Buckets><Bucket><Name>app-bucket</Name><BucketRegion>us-east-1</BucketRegion></Bucket></Buckets></ListAllMyBucketsResult>`)
			})
			if c.Status != tc.status || len(c.Resources) != 0 {
				t.Fatal(c)
			}
		})
	}
}

func TestInventoryDataRegionalTables(t *testing.T) {
	for _, mode := range []string{"success", "denied", "duplicate"} {
		t.Run(mode, func(t *testing.T) {
			calls := 0
			svc := func(req *http.Request) (*http.Response, error) {
				calls++
				switch req.Header.Get("X-Amz-Target") {
				case "DynamoDB_20120810.ListTables":
					if calls == 1 {
						return discoveryXML(200, `{"TableNames":["app"],"LastEvaluatedTableName":"app"}`)
					}
					body, err := io.ReadAll(req.Body)
					if err != nil || calls != 3 || !strings.Contains(string(body), `"ExclusiveStartTableName":"app"`) {
						t.Fatal("missing table continuation")
					}
					if mode == "denied" {
						return discoveryXML(200, `{"TableNames":["other"]}`)
					}
					if mode == "duplicate" {
						return discoveryXML(200, `{"TableNames":["app"]}`)
					}
					return discoveryXML(200, `{"TableNames":[]}`)
				case "DynamoDB_20120810.DescribeTable":
					if mode == "denied" {
						if calls == 4 {
							return discoveryXML(200, `{"Table":{"TableName":"other","TableArn":"arn:aws:dynamodb:us-east-1:123456789012:table/other"}}`)
						}
						return discoveryXML(403, `{"__type":"AccessDeniedException","message":"private-response"}`)
					}
					return discoveryXML(200, `{"Table":{"TableName":"app","TableStatus":"ACTIVE","TableArn":"arn:aws:dynamodb:us-east-1:123456789012:table/app","DeletionProtectionEnabled":false,"Replicas":[{"RegionName":"eu-west-1"}],"AttributeDefinitions":[{"AttributeName":"private-response","AttributeType":"S"}]}}`)
				default:
					t.Fatal("unexpected DynamoDB call")
					return nil, nil
				}
			}
			if mode == "duplicate" {
				cfg := inventoryConfig(func(req *http.Request) (*http.Response, error) {
					if strings.HasPrefix(req.URL.Host, "sts.") {
						return discoveryXML(200, inventoryIdentity)
					}
					return svc(req)
				})
				if _, err := scanInventory(t.Context(), cfg, cfg.Region, []string{"aws_dynamodb_table"}); err == nil {
					t.Fatal("duplicate table accepted")
				}
				return
			}
			c := dataScan(t, "aws_dynamodb_table", svc)
			if mode == "denied" {
				if c.Status != "incomplete" || c.Permission != "" || len(c.Resources) != 1 || c.Resources[0].ID != "other" {
					t.Fatal(c)
				}
				return
			}
			if c.Status != "complete" || len(c.Resources) != 1 || c.Resources[0].Ownership != "unknown" || c.Resources[0].Config["deletion_protection_enabled"] != "false" {
				t.Fatal(c)
			}
		})
	}
}

func TestInventoryDataSearchDomainStateIdentity(t *testing.T) {
	c := dataScan(t, "aws_opensearch_domain", func(req *http.Request) (*http.Response, error) {
		if req.URL.Query().Has("engineType") {
			t.Fatal("engine filter would hide legacy domains")
		}
		if strings.HasSuffix(req.URL.Path, "/domain") {
			return discoveryXML(200, `{"DomainNames":[{"DomainName":"app","EngineType":"OpenSearch"},{"DomainName":"legacy","EngineType":"Elasticsearch"}]}`)
		}
		if strings.HasSuffix(req.URL.Path, "/legacy") {
			return discoveryXML(200, `{"DomainStatus":{"DomainName":"legacy","ARN":"arn:aws:es:us-east-1:123456789012:domain/legacy","Created":true,"EngineVersion":"Elasticsearch_7.10","AccessPolicies":"private-response"}}`)
		}
		if !strings.HasSuffix(req.URL.Path, "/app") {
			t.Fatal("unexpected search read")
		}
		return discoveryXML(200, `{"DomainStatus":{"DomainName":"app","ARN":"arn:aws:es:us-east-1:123456789012:domain/app","Created":true,"EngineVersion":"OpenSearch_2.13","AccessPolicies":"private-response","VPCOptions":{"VPCId":"vpc-12345678"}}}`)
	})
	if c.Status != "complete" || len(c.Resources) != 2 || c.Resources[1].Ownership != "unknown" || c.Resources[1].Config["engine_version"] != "Elasticsearch_7.10" || c.Resources[0].Ownership != "account" || c.Resources[0].ID != "arn:aws:es:us-east-1:123456789012:domain/app" || !slices.Contains(c.Resources[0].Links, inventory.Link{Relation: "vpc", Type: "aws_vpc", ID: "vpc-12345678", Inferred: true}) {
		t.Fatal(c)
	}
}

func TestInventoryDataMetadataOnly(t *testing.T) {
	for _, tc := range []struct{ kind, action, body, ownership, status string }{
		{"aws_db_proxy", "DescribeDBProxies", `<DescribeDBProxiesResponse><DescribeDBProxiesResult><DBProxies><member><DBProxyName>app</DBProxyName><DBProxyArn>arn:aws:rds:us-east-1:123456789012:db-proxy:prx-123</DBProxyArn><Status>available</Status><Auth><member><SecretArn>private-response</SecretArn></member></Auth><RequireTLS>true</RequireTLS></member></DBProxies></DescribeDBProxiesResult></DescribeDBProxiesResponse>`, "account", "complete"},
		{"aws_rds_cluster_parameter_group", "DescribeDBClusterParameterGroups", `<DescribeDBClusterParameterGroupsResponse><DescribeDBClusterParameterGroupsResult><DBClusterParameterGroups><DBClusterParameterGroup><DBClusterParameterGroupName>app</DBClusterParameterGroupName><DBClusterParameterGroupArn>arn:aws:rds:us-east-1:123456789012:cluster-pg:app</DBClusterParameterGroupArn><DBParameterGroupFamily>aurora-postgresql16</DBParameterGroupFamily><Description>private-response</Description></DBClusterParameterGroup></DBClusterParameterGroups></DescribeDBClusterParameterGroupsResult></DescribeDBClusterParameterGroupsResponse>`, "account", "complete"},
		{"aws_db_subnet_group", "DescribeDBSubnetGroups", `<DescribeDBSubnetGroupsResponse><DescribeDBSubnetGroupsResult><DBSubnetGroups><DBSubnetGroup><DBSubnetGroupName>app</DBSubnetGroupName><DBSubnetGroupArn>arn:aws:rds:us-east-1:123456789012:subgrp:app</DBSubnetGroupArn><SubnetGroupStatus>Complete</SubnetGroupStatus></DBSubnetGroup></DBSubnetGroups></DescribeDBSubnetGroupsResult></DescribeDBSubnetGroupsResponse>`, "account", "complete"},
		{"aws_elasticache_replication_group", "DescribeReplicationGroups", `<DescribeReplicationGroupsResponse><DescribeReplicationGroupsResult><ReplicationGroups><ReplicationGroup><ReplicationGroupId>cache</ReplicationGroupId><ARN>arn:aws:elasticache:us-east-1:123456789012:replicationgroup:cache</ARN><Status>deleting</Status><AtRestEncryptionEnabled>false</AtRestEncryptionEnabled><StorageEncryptionType>sse-elasticache</StorageEncryptionType><Description>private-response</Description></ReplicationGroup></ReplicationGroups></DescribeReplicationGroupsResult></DescribeReplicationGroupsResponse>`, "unknown", "complete"},
		{"aws_dms_replication_config", "DescribeReplications", `{"Replications":[{"ReplicationConfigIdentifier":"app","ReplicationConfigArn":"arn:aws:dms:us-east-1:123456789012:replication-config:ABCDE","ReplicationType":"cdc","FailureMessages":["private-response"],"RecoveryCheckpoint":"private-response","StopReason":"private-response","CdcStartPosition":"private-response","CdcStopPosition":"private-response"}]}`, "unknown", "incomplete"},
		{"aws_dms_replication_instance", "DescribeReplicationInstances", `{"ReplicationInstances":[{"ReplicationInstanceIdentifier":"app","ReplicationInstanceArn":"arn:aws:dms:us-east-1:123456789012:rep:ABCDE","ReplicationInstanceStatus":"available","KerberosAuthenticationSettings":{"Krb5FileContents":"private-response","KeyCacheSecretId":"private-response","KeyCacheSecretIamArn":"private-response"},"ReplicationSubnetGroup":{"ReplicationSubnetGroupIdentifier":"app-nets"}}]}`, "account", "complete"},
		{"aws_dms_replication_subnet_group", "DescribeReplicationSubnetGroups", `{"ReplicationSubnetGroups":[{"ReplicationSubnetGroupIdentifier":"app_nets.v2","IsReadOnly":true,"ReplicationSubnetGroupDescription":"private-response"}]}`, "external", "complete"},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			c := dataScan(t, tc.kind, func(req *http.Request) (*http.Response, error) {
				if strings.HasPrefix(tc.kind, "aws_dms_") {
					if !strings.HasSuffix(req.Header.Get("X-Amz-Target"), "."+tc.action) {
						t.Fatal("unexpected DMS read")
					}
				} else if err := req.ParseForm(); err != nil || req.Form.Get("Action") != tc.action {
					t.Fatal("unexpected metadata read")
				}
				return discoveryXML(200, tc.body)
			})
			if c.Status != tc.status || len(c.Resources) != 1 || c.Resources[0].Ownership != tc.ownership {
				t.Fatal(c)
			}
			if tc.kind == "aws_elasticache_replication_group" && (c.Resources[0].Config["storage_encryption_type"] != "sse-elasticache" || c.Resources[0].Config["at_rest_encryption_enabled"] != "false") {
				t.Fatal(c)
			}
		})
	}
}

func TestInventoryDataManagedReplication(t *testing.T) {
	c := dataScan(t, "aws_dms_replication_config", func(req *http.Request) (*http.Response, error) {
		if !strings.HasSuffix(req.Header.Get("X-Amz-Target"), ".DescribeReplications") {
			t.Fatal("unexpected DMS detail request")
		}
		return discoveryXML(200, `{"Replications":[{"ReplicationConfigIdentifier":"app","ReplicationConfigArn":"arn:aws:dms:us-east-1:123456789012:replication-config:ABC","IsReadOnly":true,"ReplicationType":"cdc","SourceEndpointArn":"arn:aws:dms:us-east-1:123456789012:endpoint:SRC","TargetEndpointArn":"arn:aws:dms:us-east-1:123456789012:endpoint:DST"}]}`)
	})
	if c.Status != "incomplete" || len(c.Resources) != 1 || c.Resources[0].Ownership != "external" || len(c.Resources[0].Dependencies) != 2 {
		t.Fatal(c)
	}
}

func TestInventoryDataNoTaskPayloadRead(t *testing.T) {
	svc := discoveryService(func(*http.Request) (*http.Response, error) {
		t.Error("task detail must not be retrieved")
		return discoveryXML(200, `{"ReplicationTasks":[{"TableMappings":"private-response","TaskData":"private-response","ReplicationTaskSettings":"private-response","LastFailureMessage":"private-response"}]}`)
	})
	cfg, err := svc.generateConfig()
	if err != nil {
		t.Fatal(err)
	}
	c := inventory.Collection{Type: "aws_dms_replication_task"}
	if inventoryDataDMS(t.Context(), cfg, "123456789012", &c) == nil || len(c.Resources) != 0 {
		t.Fatal("task coverage must not imply safe discovery")
	}
}
