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

const (
	topologyRole     = "arn:aws:iam::123456789012:role/data/import"
	topologyCluster  = `<DBClusterIdentifier>orders</DBClusterIdentifier><DBClusterArn>` + groupRDS + `cluster:orders</DBClusterArn>`
	topologyInstance = `<DBInstanceIdentifier>app</DBInstanceIdentifier><DBInstanceArn>` + groupRDS + `db:app</DBInstanceArn><MasterUsername>private-response</MasterUsername>`
)

var topologyLists = map[string]struct{ op, list, member, token string }{
	"aws_rds_cluster_role_association": {"DescribeDBClusters", "DBClusters", "DBCluster", "Marker"},
	"aws_db_instance_role_association": {"DescribeDBInstances", "DBInstances", "DBInstance", "Marker"},
	"aws_db_proxy_endpoint":            {"DescribeDBProxyEndpoints", "DBProxyEndpoints", "member", "Marker"},
	"aws_db_event_subscription":        {"DescribeEventSubscriptions", "EventSubscriptionsList", "EventSubscription", "Marker"},
	"aws_elasticache_serverless_cache": {"DescribeServerlessCaches", "ServerlessCaches", "member", "NextToken"},
	"aws_elasticache_user":             {"DescribeUsers", "Users", "member", "Marker"},
	"aws_elasticache_user_group":       {"DescribeUserGroups", "UserGroups", "member", "Marker"},
}

func topologyPage(kind, token string, members ...string) string {
	l := topologyLists[kind]
	var b strings.Builder
	for _, body := range members {
		b.WriteString("<" + l.member + ">" + body + "</" + l.member + ">")
	}
	return "<" + l.op + "Response><" + l.op + "Result><" + l.list + ">" + b.String() + "</" + l.list + "><" + l.token + ">" + token + "</" + l.token + "></" + l.op + "Result></" + l.op + "Response>"
}

func topologyScan(t *testing.T, kind string, members ...string) inventory.Collection {
	t.Helper()
	return dataScan(t, kind, func(r *http.Request) (*http.Response, error) {
		return inventoryResponse(t, map[string]string{topologyLists[kind].op: topologyPage(kind, "", members...)}, r)
	})
}

func topologyRoles(tag, role, rest string) string {
	return "<AssociatedRoles><" + tag + "><RoleArn>" + role + "</RoleArn>" + rest + "</" + tag + "></AssociatedRoles>"
}

func TestInventoryTopologyFields(t *testing.T) {
	const none = inventory.NotSet
	type fields = map[string]string
	const (
		endpoint     = `<DBProxyName>edge</DBProxyName><DBProxyEndpointName>read</DBProxyEndpointName><DBProxyEndpointArn>` + groupRDS + `db-proxy-endpoint:prx-endpoint-0123</DBProxyEndpointArn><Endpoint>private-response</Endpoint>`
		subscription = `<CustSubscriptionId>alerts</CustSubscriptionId><EventSubscriptionArn>` + groupRDS + `es:alerts</EventSubscriptionArn>`
		serverless   = `<ServerlessCacheName>cart</ServerlessCacheName><ARN>` + groupCache + `serverlesscache:cart</ARN><Description>private-response</Description><Endpoint><Address>private-response</Address></Endpoint>`
		user         = `<UserId>app</UserId><UserName>private-response</UserName><AccessString>private-response</AccessString><ARN>` + groupCache + `user:app</ARN>`
		users        = `<UserGroupId>team</UserGroupId><ARN>` + groupCache + `usergroup:team</ARN>`
	)
	for _, tc := range []struct {
		kind, identity string
		rows           []fieldRow
	}{
		{"aws_rds_cluster_role_association", topologyCluster, []fieldRow{
			{topologyRoles("DBClusterRole", topologyRole, `<FeatureName>s3Import</FeatureName><Status>ACTIVE</Status>`), fields{"feature_name": "s3Import", "status": "ACTIVE"}},
			{topologyRoles("DBClusterRole", topologyRole, `<Status>PENDING</Status>`), fields{"feature_name": none, "status": "PENDING"}},
			{topologyRoles("DBClusterRole", topologyRole, ``), fields{"status": ""}},
		}},
		{"aws_db_instance_role_association", topologyInstance, []fieldRow{
			{topologyRoles("DBInstanceRole", topologyRole, `<FeatureName>S3_INTEGRATION</FeatureName><Status>ACTIVE</Status>`), fields{"feature_name": "S3_INTEGRATION", "status": "ACTIVE"}},
			{topologyRoles("DBInstanceRole", topologyRole, `<FeatureName>Lambda</FeatureName><Status>INVALID</Status>`), fields{"feature_name": "Lambda", "status": "INVALID"}},
		}},
		{"aws_db_proxy_endpoint", endpoint, []fieldRow{
			{`<TargetRole>READ_ONLY</TargetRole><Status>available</Status><EndpointNetworkType>IPV4</EndpointNetworkType>`, fields{"target_role": "READ_ONLY", "status": "available", "endpoint_network_type": "IPV4"}},
			{`<TargetRole>READ_WRITE</TargetRole><Status>modifying</Status><EndpointNetworkType>DUAL</EndpointNetworkType>`, fields{"target_role": "READ_WRITE", "status": "modifying", "endpoint_network_type": "DUAL"}},
			{"", fields{"target_role": "", "status": "", "endpoint_network_type": ""}},
		}},
		{"aws_db_event_subscription", subscription, []fieldRow{
			{`<Enabled>true</Enabled><SourceType>db-cluster</SourceType><SourceIdsList><SourceId>orders</SourceId></SourceIdsList><EventCategoriesList><EventCategory>failover</EventCategory><EventCategory>failure</EventCategory></EventCategoriesList><Status>active</Status>`,
				fields{"enabled": "true", "source_type": "db-cluster", "event_categories": "failover,failure", "source_count": "1", "status": "active"}},
			{`<Enabled>false</Enabled><Status>topic-not-exist</Status>`, fields{"enabled": "false", "source_type": none, "event_categories": none, "source_count": "0", "status": "topic-not-exist"}},
			{"", fields{"enabled": "", "status": ""}},
		}},
		{"aws_elasticache_serverless_cache", serverless, []fieldRow{
			{`<Engine>valkey</Engine><MajorEngineVersion>8</MajorEngineVersion><Status>available</Status><NetworkType>ipv4</NetworkType><SnapshotRetentionLimit>7</SnapshotRetentionLimit><CacheUsageLimits><DataStorage><Unit>GB</Unit><Minimum>1</Minimum><Maximum>10</Maximum></DataStorage><ECPUPerSecond><Minimum>1000</Minimum><Maximum>5000</Maximum></ECPUPerSecond></CacheUsageLimits>`,
				fields{"engine": "valkey", "major_engine_version": "8", "status": "available", "network_type": "ipv4", "snapshot_retention_limit": "7", "data_storage_minimum": "1", "data_storage_maximum": "10", "ecpu_per_second_minimum": "1000", "ecpu_per_second_maximum": "5000"}},
			{`<Engine>memcached</Engine><MajorEngineVersion>1.6</MajorEngineVersion><Status>modifying</Status><NetworkType>dual_stack</NetworkType>`,
				fields{"engine": "memcached", "major_engine_version": "1.6", "status": "modifying", "network_type": "dual_stack", "snapshot_retention_limit": none, "data_storage_minimum": none, "data_storage_maximum": none, "ecpu_per_second_minimum": none, "ecpu_per_second_maximum": none}},
			{`<Engine>redis</Engine><CacheUsageLimits><DataStorage><Unit>TB</Unit><Maximum>1</Maximum></DataStorage></CacheUsageLimits>`, fields{"major_engine_version": "", "status": "", "network_type": "", "snapshot_retention_limit": "", "data_storage_maximum": ""}},
		}},
		{"aws_elasticache_user", user, []fieldRow{
			{`<Engine>redis</Engine><Status>active</Status><Authentication><Type>password</Type><PasswordCount>2</PasswordCount></Authentication>`, fields{"engine": "redis", "status": "active", "authentication_type": "password", "password_count": "2"}},
			{`<Engine>valkey</Engine><Status>modifying</Status><Authentication><Type>iam</Type></Authentication>`, fields{"engine": "valkey", "status": "modifying", "authentication_type": "iam", "password_count": none}},
			{`<Authentication><Type>password</Type></Authentication>`, fields{"engine": "", "status": "", "password_count": ""}},
			{"", fields{"authentication_type": "", "password_count": ""}},
		}},
		{"aws_elasticache_user_group", users, []fieldRow{
			{`<Engine>redis</Engine><Status>active</Status><UserIds><member>app</member><member>default</member></UserIds>`, fields{"engine": "redis", "status": "active", "user_count": "2"}},
			{`<Engine>valkey</Engine><Status>modifying</Status><UserIds/>`, fields{"engine": "valkey", "status": "modifying", "user_count": "0"}},
			{"", fields{"engine": "", "status": "", "user_count": ""}},
		}},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			checkFieldRows(t, tc.kind, tc.rows, func(body string) inventory.Collection { return topologyScan(t, tc.kind, tc.identity+body) })
		})
	}
}

func TestInventoryTopologyIdentity(t *testing.T) {
	link := func(relation, kind, id string) inventory.Link {
		return inventory.Link{Relation: relation, Type: kind, ID: id}
	}
	role := inventory.Link{Relation: "role", Type: "aws_iam_role", ID: "import", Region: "global", Account: "123456789012"}
	proxy := func(name, arn, status, rest string) string {
		return `<DBProxyName>edge</DBProxyName><DBProxyEndpointName>` + name + `</DBProxyEndpointName><DBProxyEndpointArn>` + arn + `</DBProxyEndpointArn><Status>` + status + `</Status>` + rest
	}
	const endpoint = groupRDS + "db-proxy-endpoint:prx-endpoint-"
	for _, tc := range []struct {
		kind    string
		members []string
		status  string
		want    map[string]string // ownership by ID
		links   []inventory.Link  // of the first ID
		first   string
	}{
		{"aws_rds_cluster_role_association", []string{
			topologyCluster + `<Engine>aurora-postgresql</Engine>` + topologyRoles("DBClusterRole", topologyRole, ""),
			`<DBClusterIdentifier>paths</DBClusterIdentifier><DBClusterArn>` + groupRDS + `cluster:paths</DBClusterArn><Engine>neptune</Engine>` + topologyRoles("DBClusterRole", topologyRole, ""),
			`<DBClusterIdentifier>plain</DBClusterIdentifier><DBClusterArn>` + groupRDS + `cluster:plain</DBClusterArn>`,
		}, inventory.Complete, map[string]string{"orders," + topologyRole: "unknown", "paths," + topologyRole: "external"},
			[]inventory.Link{link("cluster", "aws_rds_cluster", "orders"), role}, "orders," + topologyRole},
		{"aws_rds_cluster_role_association", []string{
			topologyCluster + topologyRoles("DBClusterRole", "private-response", ""),
			`<DBClusterIdentifier>other</DBClusterIdentifier><DBClusterArn>arn:aws:rds:us-east-1:222222222222:cluster:other</DBClusterArn>` + topologyRoles("DBClusterRole", topologyRole, ""),
		}, inventory.Incomplete, map[string]string{}, nil, ""},
		{"aws_db_instance_role_association", []string{topologyInstance + topologyRoles("DBInstanceRole", topologyRole, "")},
			inventory.Complete, map[string]string{"app," + topologyRole: "unknown"}, []inventory.Link{role}, "app," + topologyRole},
		{"aws_db_proxy_endpoint", []string{
			proxy("read", endpoint+"1", "available", `<VpcId>vpc-12345678</VpcId><VpcSubnetIds><member>subnet-12345678</member></VpcSubnetIds>`),
			proxy("later", endpoint+"2", "creating", ""),
			proxy("default", endpoint+"3", "available", `<IsDefault>true</IsDefault>`),
		}, inventory.Complete, map[string]string{"edge/read": "account", "edge/later": "unknown"},
			[]inventory.Link{link("proxy", "aws_db_proxy", "edge"), {Relation: "subnet", Type: "aws_subnet", ID: "subnet-12345678", Inferred: true}}, "edge/read"},
		{"aws_db_proxy_endpoint", []string{proxy("read", endpoint+"1", "available", ""), proxy("read", endpoint+"1", "available", ""), proxy("bad", "arn:aws:rds:us-east-1:222222222222:db-proxy-endpoint:x", "available", "")},
			inventory.Incomplete, map[string]string{"edge/read": "account"}, nil, "edge/read"},
		{"aws_db_event_subscription", []string{`<CustSubscriptionId>alerts</CustSubscriptionId><EventSubscriptionArn>` + groupRDS + `es:alerts</EventSubscriptionArn><SnsTopicArn>arn:aws:sns:us-east-1:222222222222:ops</SnsTopicArn><SourceType>db-cluster</SourceType><SourceIdsList><SourceId>orders</SourceId></SourceIdsList>`},
			inventory.Complete, map[string]string{"alerts": "unknown"},
			[]inventory.Link{{Relation: "topic", Type: "aws_sns_topic", ID: "arn:aws:sns:us-east-1:222222222222:ops", Account: "222222222222", Region: "us-east-1"}, link("event-source", "aws_rds_cluster", "orders")}, "alerts"},
		{"aws_elasticache_serverless_cache", []string{
			`<ServerlessCacheName>cart</ServerlessCacheName><ARN>` + groupCache + `serverlesscache:cart</ARN><Status>available</Status><UserGroupId>team</UserGroupId><SecurityGroupIds><SecurityGroupId>sg-12345678</SecurityGroupId></SecurityGroupIds>`,
			`<ServerlessCacheName>new</ServerlessCacheName><ARN>` + groupCache + `serverlesscache:new</ARN><Status>creating</Status>`,
		}, inventory.Complete, map[string]string{"cart": "account", "new": "unknown"},
			[]inventory.Link{link("user-group", "aws_elasticache_user_group", "team"), {Relation: "security-group", Type: "aws_security_group", ID: "sg-12345678", Inferred: true}}, "cart"},
		{"aws_elasticache_user", []string{
			`<UserId>app</UserId><ARN>` + groupCache + `user:app</ARN><Status>active</Status><UserGroupIds><member>team</member></UserGroupIds>`,
			`<UserId>default</UserId><ARN>` + groupCache + `user:default</ARN><Status>active</Status>`,
			`<UserId>unproven</UserId><Status>active</Status>`,
		}, inventory.Complete, map[string]string{"app": "account", "default": "external", "unproven": "unknown"}, []inventory.Link{link("group", "aws_elasticache_user_group", "team")}, "app"},
		{"aws_elasticache_user_group", []string{`<UserGroupId>team</UserGroupId><ARN>` + groupCache + `usergroup:team</ARN><Status>active</Status><UserIds><member>app</member></UserIds><ReplicationGroups><member>cart</member></ReplicationGroups><ServerlessCaches><member>web</member></ServerlessCaches>`},
			inventory.Complete, map[string]string{"team": "account"},
			[]inventory.Link{link("user", "aws_elasticache_user", "app"), link("replication-group", "aws_elasticache_replication_group", "cart"), link("serverless-cache", "aws_elasticache_serverless_cache", "web")}, "team"},
	} {
		c := topologyScan(t, tc.kind, tc.members...)
		if c.Status != tc.status || len(c.Resources) != len(tc.want) {
			t.Errorf("%s: %+v", tc.kind, c)
			continue
		}
		for id, want := range tc.want {
			if r := groupRow(t, c, id); r.Ownership != want {
				t.Errorf("%s %s: want %s, got %+v", tc.kind, id, want, r)
			}
		}
		for _, want := range tc.links {
			if r := groupRow(t, c, tc.first); !slices.Contains(r.Links, want) {
				t.Errorf("%s: missing %+v in %+v", tc.kind, want, r.Links)
			}
		}
	}
}

func TestInventoryTopologyPages(t *testing.T) {
	for kind, l := range topologyLists {
		service := "rds"
		if strings.HasPrefix(kind, "aws_elasticache_") {
			service = "elasticache"
		}
		for mode, want := range map[string]string{"denied": inventory.Denied, "later-denied": inventory.Incomplete, "malformed": inventory.Incomplete, "repeated": inventory.Incomplete, "empty": inventory.Complete} {
			t.Run(kind+"/"+mode, func(t *testing.T) {
				calls := 0
				c := dataScan(t, kind, func(r *http.Request) (*http.Response, error) {
					calls++
					switch {
					case r.FormValue("Action") != l.op || calls > 2 || calls == 2 && r.FormValue(l.token) != "next":
						t.Fatal("unexpected query", r.Form)
					case mode == "denied" || mode == "later-denied" && calls == 2:
						return discoveryXML(403, groupDeny)
					case mode == "malformed":
						return discoveryXML(200, "<"+l.op+"Response><"+l.op+"Result/></"+l.op+"Response>")
					case mode == "empty":
						return discoveryXML(200, topologyPage(kind, ""))
					}
					return discoveryXML(200, topologyPage(kind, "next"))
				})
				if c.Status != want || len(c.Resources) != 0 || mode == "denied" && c.Permission != service+":"+l.op {
					t.Fatal(c)
				}
			})
		}
	}
}
