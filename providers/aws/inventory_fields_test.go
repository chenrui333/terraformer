// SPDX-License-Identifier: Apache-2.0

//go:build !tfm_select || !tfm_aws || !tfm_aws_core

package aws

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	cbor "github.com/chenrui333/terraformer/internal/cbortest"
	"github.com/chenrui333/terraformer/internal/comparison"
	"github.com/chenrui333/terraformer/internal/inventory"
)

type fieldRow struct {
	body string
	want map[string]string // An empty value means the key must be absent.
}

// The first two rows are the two sides of a migration and must differ in every
// field. Later rows cover settings that are absent or do not apply.
func checkFieldRows(t *testing.T, kind string, rows []fieldRow, scan func(string) inventory.Collection) {
	t.Helper()
	sides := make([]inventory.Snapshot, len(rows))
	for i, row := range rows {
		c := scan(row.body)
		if c.Status != inventory.Complete || len(c.Resources) != 1 {
			t.Fatalf("row %d: %+v", i, c)
		}
		checkOptional(t, c.Resources[0], row.want)
		// Only the settings matter here, not ownership or relationships.
		r := &c.Resources[0]
		r.Ownership, r.OwnerAccount, r.Links, r.Dependencies = "account", "", nil, nil
		spec, _ := inventory.Lookup(kind)
		region := "us-east-1"
		if spec.Global {
			region = "global"
		}
		sides[i] = inventory.Snapshot{Version: inventory.Version, Provider: "aws", Account: "123456789012", Region: region, Collections: []inventory.Collection{c}}
	}
	report, err := comparison.CompareSnapshots(sides[0], sides[1], nil)
	if err != nil {
		t.Fatal(err)
	}
	for field := range rows[0].want {
		if !slices.ContainsFunc(report.Findings, func(f comparison.Finding) bool { return f.Field == field && f.Kind == "drift" }) {
			t.Errorf("no drift reported for %s: %+v", field, report.Findings)
		}
	}
}

func TestInventoryComparisonFields(t *testing.T) {
	const account = "123456789012"
	const regional = ":us-east-1:" + account + ":"
	const role = "arn:aws:iam::" + account + ":role/node"
	const none = inventory.NotSet
	type fields = map[string]string
	query := func(op, list, member, body string) map[string]string {
		return map[string]string{op: "<" + op + "Response><" + op + "Result><" + list + "><" + member + ">" + body + "%s</" + member + "></" + list + "></" + op + "Result></" + op + "Response>"}
	}
	ec2 := func(op, set, body string) map[string]string {
		return map[string]string{op: "<" + set + "><item>" + body + "%s</item></" + set + ">"}
	}
	list := func(tag string, values ...string) string {
		return "<" + tag + "><member>" + strings.Join(values, "</member><member>") + "</member></" + tag + ">"
	}
	ranges := func(values ...string) string {
		out := "<cidrBlockAssociationSet>"
		for _, v := range values {
			out += "<item><cidrBlock>" + v + "</cidrBlock><cidrBlockState><state>associated</state></cidrBlockState></item>"
		}
		return out + "</cidrBlockAssociationSet>"
	}
	zones := func(names ...string) string {
		out := "<Subnets>"
		for _, name := range names {
			out += "<Subnet><SubnetIdentifier>subnet-12345678</SubnetIdentifier><SubnetAvailabilityZone><Name>private-response-" + name + "</Name></SubnetAvailabilityZone></Subnet>"
		}
		return out + "</Subnets>"
	}
	balancers := "<DescribeLoadBalancersResponse><DescribeLoadBalancersResult>" + testELBLBs + "</DescribeLoadBalancersResult></DescribeLoadBalancersResponse>"

	for _, tc := range []struct {
		kind      string
		responses map[string]string // %s takes the body of a row.
		rows      []fieldRow
	}{
		{"aws_vpc", ec2("DescribeVpcs", "vpcSet", `<vpcId>vpc-12345678</vpcId><ownerId>`+account+`</ownerId><cidrBlock>10.0.0.0/16</cidrBlock>`), []fieldRow{
			{ranges("10.0.0.0/16", "10.2.0.0/16", "10.1.0.0/16"), fields{"secondary_cidrs": "10.1.0.0/16,10.2.0.0/16"}},
			{ranges("10.0.0.0/16", "10.1.0.0/16"), fields{"secondary_cidrs": "10.1.0.0/16"}},
			{ranges("10.0.0.0/16"), fields{"secondary_cidrs": none}},
			{"", fields{"secondary_cidrs": ""}},
		}},
		{"aws_subnet", ec2("DescribeSubnets", "subnetSet", `<subnetId>subnet-12345678</subnetId><ownerId>`+account+`</ownerId>`), []fieldRow{
			{`<mapPublicIpOnLaunch>true</mapPublicIpOnLaunch>`, fields{"public_ip_on_launch": "true"}},
			{`<mapPublicIpOnLaunch>false</mapPublicIpOnLaunch>`, fields{"public_ip_on_launch": "false"}},
			{"", fields{"public_ip_on_launch": ""}},
		}},
		{"aws_subnet", ec2("DescribeSubnets", "subnetSet", `<subnetId>subnet-12345678</subnetId><ownerId>`+account+`</ownerId>`), []fieldRow{
			{`<assignIpv6AddressOnCreation>true</assignIpv6AddressOnCreation><enableDns64>true</enableDns64><ipv6Native>true</ipv6Native>`, fields{"assign_ipv6_address_on_creation": "true", "enable_dns64": "true", "ipv6_native": "true"}},
			{`<assignIpv6AddressOnCreation>false</assignIpv6AddressOnCreation><enableDns64>false</enableDns64><ipv6Native>false</ipv6Native>`, fields{"assign_ipv6_address_on_creation": "false", "enable_dns64": "false", "ipv6_native": "false"}},
			{"", fields{"assign_ipv6_address_on_creation": "", "enable_dns64": "", "ipv6_native": ""}},
		}},
		{"aws_security_group", ec2("DescribeSecurityGroups", "securityGroupInfo", `<groupId>sg-12345678</groupId><groupName>app</groupName><ownerId>`+account+`</ownerId>`), []fieldRow{
			{`<ipPermissions><item><ipRanges><item><cidrIp>10.0.0.0/8</cidrIp><description>private-response</description></item></ipRanges><ipv6Ranges><item><cidrIpv6>::/0</cidrIpv6></item></ipv6Ranges><groups><item><groupId>sg-22222222</groupId></item></groups></item></ipPermissions><ipPermissionsEgress/>`, fields{"ingress_rule_count": "3", "egress_rule_count": "0", "public_ingress": "true"}},
			{`<ipPermissions><item><ipRanges><item><cidrIp>10.0.0.0/8</cidrIp></item></ipRanges></item></ipPermissions><ipPermissionsEgress><item><ipRanges><item><cidrIp>0.0.0.0/0</cidrIp></item></ipRanges></item></ipPermissionsEgress>`, fields{"ingress_rule_count": "1", "egress_rule_count": "1", "public_ingress": "false"}},
			{"", fields{"ingress_rule_count": "", "egress_rule_count": "", "public_ingress": ""}},
		}},
		{"aws_iam_role", map[string]string{"ListRoles": `<ListRolesResponse><ListRolesResult><Roles><member><RoleName>app</RoleName><Arn>arn:aws:iam::` + account + `:role/app</Arn><Path>/</Path><AssumeRolePolicyDocument>{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Action":"sts:AssumeRole","Principal":{"Service":"ec2.amazonaws.com"}}]}</AssumeRolePolicyDocument>%s</member></Roles><IsTruncated>false</IsTruncated></ListRolesResult></ListRolesResponse>`}, []fieldRow{
			{`<MaxSessionDuration>3600</MaxSessionDuration>`, fields{"max_session_seconds": "3600"}},
			{`<MaxSessionDuration>7200</MaxSessionDuration>`, fields{"max_session_seconds": "7200"}},
			{"", fields{"max_session_seconds": ""}},
		}},
		{"aws_db_instance", query("DescribeDBInstances", "DBInstances", "DBInstance", `<DBInstanceIdentifier>app</DBInstanceIdentifier><DBInstanceArn>arn:aws:rds`+regional+`db:app</DBInstanceArn><DbiResourceId>db-ABCDEFGHIJKLMNOPQRSTUVWXYZ</DbiResourceId><Engine>postgres</Engine><MasterUsername>private-response</MasterUsername>`), []fieldRow{
			{`<MultiAZ>true</MultiAZ><StorageEncrypted>true</StorageEncrypted><AllocatedStorage>100</AllocatedStorage>`, fields{"multi_az": "true", "encrypted": "true", "allocated_storage": "100"}},
			{`<MultiAZ>false</MultiAZ><StorageEncrypted>false</StorageEncrypted><AllocatedStorage>200</AllocatedStorage>`, fields{"multi_az": "false", "encrypted": "false", "allocated_storage": "200"}},
			{"", fields{"multi_az": "", "encrypted": ""}},
		}},
		{"aws_db_instance", query("DescribeDBInstances", "DBInstances", "DBInstance", `<DBInstanceIdentifier>app</DBInstanceIdentifier><DBInstanceArn>arn:aws:rds`+regional+`db:app</DBInstanceArn><DbiResourceId>db-ABCDEFGHIJKLMNOPQRSTUVWXYZ</DbiResourceId><Engine>postgres</Engine><MasterUsername>private-response</MasterUsername>`), []fieldRow{
			{`<BackupRetentionPeriod>0</BackupRetentionPeriod><DeletionProtection>true</DeletionProtection><PubliclyAccessible>true</PubliclyAccessible><AutoMinorVersionUpgrade>true</AutoMinorVersionUpgrade><IAMDatabaseAuthenticationEnabled>true</IAMDatabaseAuthenticationEnabled><AllocatedStorage>100</AllocatedStorage><MaxAllocatedStorage>500</MaxAllocatedStorage><StorageType>gp3</StorageType><Iops>3000</Iops><NetworkType>IPV4</NetworkType>` + list("EnabledCloudwatchLogsExports", "upgrade", "postgresql"),
				fields{"backup_retention_period": "0", "deletion_protection": "true", "publicly_accessible": "true", "auto_minor_version_upgrade": "true", "iam_database_authentication_enabled": "true", "allocated_storage": none, "max_allocated_storage": "500", "iops": "3000", "network_type": "IPV4", "enabled_log_exports": "postgresql,upgrade"}},
			{`<BackupRetentionPeriod>7</BackupRetentionPeriod><DeletionProtection>false</DeletionProtection><PubliclyAccessible>false</PubliclyAccessible><AutoMinorVersionUpgrade>false</AutoMinorVersionUpgrade><IAMDatabaseAuthenticationEnabled>false</IAMDatabaseAuthenticationEnabled><AllocatedStorage>200</AllocatedStorage><StorageType>gp2</StorageType><NetworkType>DUAL</NetworkType>`,
				fields{"backup_retention_period": "7", "deletion_protection": "false", "publicly_accessible": "false", "auto_minor_version_upgrade": "false", "iam_database_authentication_enabled": "false", "allocated_storage": "200", "max_allocated_storage": none, "iops": none, "network_type": "DUAL", "enabled_log_exports": none}},
			{`<StorageType>io2</StorageType>`, fields{"backup_retention_period": "", "deletion_protection": "", "publicly_accessible": "", "auto_minor_version_upgrade": "", "iam_database_authentication_enabled": "", "allocated_storage": "", "iops": "", "network_type": ""}},
		}},
		{"aws_rds_cluster", query("DescribeDBClusters", "DBClusters", "DBCluster", `<DBClusterIdentifier>app</DBClusterIdentifier><DBClusterArn>arn:aws:rds`+regional+`cluster:app</DBClusterArn><MasterUsername>private-response</MasterUsername>`), []fieldRow{
			{`<Engine>aurora-mysql</Engine><StorageEncrypted>true</StorageEncrypted><Port>3306</Port><BackupRetentionPeriod>7</BackupRetentionPeriod><DeletionProtection>true</DeletionProtection><IAMDatabaseAuthenticationEnabled>true</IAMDatabaseAuthenticationEnabled><EngineMode>provisioned</EngineMode><StorageType>aurora-iopt1</StorageType><ServerlessV2ScalingConfiguration><MinCapacity>0.5</MinCapacity><MaxCapacity>16.0</MaxCapacity></ServerlessV2ScalingConfiguration>` + list("EnabledCloudwatchLogsExports", "error", "audit"),
				fields{"encrypted": "true", "port": "3306", "backup_retention_period": "7", "deletion_protection": "true", "iam_database_authentication_enabled": "true", "engine_mode": "provisioned", "storage_type": "aurora-iopt1", "serverless_min_capacity": "0.5", "serverless_max_capacity": "16", "enabled_log_exports": "audit,error"}},
			{`<Engine>aurora-mysql</Engine><StorageEncrypted>false</StorageEncrypted><Port>3307</Port><BackupRetentionPeriod>1</BackupRetentionPeriod><DeletionProtection>false</DeletionProtection><IAMDatabaseAuthenticationEnabled>false</IAMDatabaseAuthenticationEnabled><EngineMode>serverless</EngineMode>`,
				fields{"encrypted": "false", "port": "3307", "backup_retention_period": "1", "deletion_protection": "false", "iam_database_authentication_enabled": "false", "engine_mode": "serverless", "storage_type": none, "serverless_min_capacity": none, "serverless_max_capacity": none, "enabled_log_exports": none}},
			{`<Engine>mysql</Engine>`, fields{"encrypted": "", "port": "", "backup_retention_period": "", "deletion_protection": "", "iam_database_authentication_enabled": "", "engine_mode": "", "storage_type": ""}},
		}},
		{"aws_rds_cluster_instance", query("DescribeDBInstances", "DBInstances", "DBInstance", `<DBInstanceIdentifier>node</DBInstanceIdentifier><DBClusterIdentifier>app</DBClusterIdentifier><DBInstanceArn>arn:aws:rds`+regional+`db:node</DBInstanceArn><Engine>aurora-mysql</Engine>`), []fieldRow{
			{`<PubliclyAccessible>true</PubliclyAccessible><PromotionTier>0</PromotionTier>`, fields{"publicly_accessible": "true", "promotion_tier": "0"}},
			{`<PubliclyAccessible>false</PubliclyAccessible><PromotionTier>1</PromotionTier>`, fields{"publicly_accessible": "false", "promotion_tier": "1"}},
			{"", fields{"publicly_accessible": "", "promotion_tier": ""}},
		}},
		{"aws_db_proxy", query("DescribeDBProxies", "DBProxies", "member", `<DBProxyName>app</DBProxyName><DBProxyArn>arn:aws:rds`+regional+`db-proxy:prx-123</DBProxyArn><Endpoint>private-response</Endpoint>`), []fieldRow{
			{`<IdleClientTimeout>1800</IdleClientTimeout>`, fields{"idle_client_timeout": "1800"}},
			{`<IdleClientTimeout>60</IdleClientTimeout>`, fields{"idle_client_timeout": "60"}},
			{"", fields{"idle_client_timeout": ""}},
		}},
		{"aws_db_subnet_group", query("DescribeDBSubnetGroups", "DBSubnetGroups", "DBSubnetGroup", `<DBSubnetGroupName>app</DBSubnetGroupName><DBSubnetGroupArn>arn:aws:rds`+regional+`subgrp:app</DBSubnetGroupArn>`), []fieldRow{
			{list("SupportedNetworkTypes", "IPV4", "DUAL") + zones("b", "a", "a"), fields{"supported_network_types": "DUAL,IPV4", "availability_zone_count": "2"}},
			{list("SupportedNetworkTypes", "IPV4") + zones("a", "b", "c"), fields{"supported_network_types": "IPV4", "availability_zone_count": "3"}},
			{`<Subnets><Subnet><SubnetIdentifier>subnet-12345678</SubnetIdentifier></Subnet></Subnets>`, fields{"supported_network_types": "", "availability_zone_count": ""}},
		}},
		{"aws_dms_replication_subnet_group", map[string]string{"DescribeReplicationSubnetGroups": `{"ReplicationSubnetGroups":[{"ReplicationSubnetGroupIdentifier":"nets"%s}]}`}, []fieldRow{
			{`,"SupportedNetworkTypes":["IPV4","DUAL"],"Subnets":[{"SubnetAvailabilityZone":{"Name":"private-response-a"}},{"SubnetAvailabilityZone":{"Name":"private-response-b"}}]`, fields{"supported_network_types": "DUAL,IPV4", "availability_zone_count": "2"}},
			{`,"SupportedNetworkTypes":["IPV4"],"Subnets":[{"SubnetAvailabilityZone":{"Name":"private-response-a"}}]`, fields{"supported_network_types": "IPV4", "availability_zone_count": "1"}},
			{"", fields{"supported_network_types": "", "availability_zone_count": ""}},
		}},
		{"aws_dms_replication_instance", map[string]string{"DescribeReplicationInstances": `{"ReplicationInstances":[{"ReplicationInstanceIdentifier":"app","ReplicationInstanceArn":"arn:aws:dms` + regional + `rep:ABC"%s}]}`}, []fieldRow{
			{`,"AllocatedStorage":50,"PubliclyAccessible":true,"MultiAZ":true`, fields{"allocated_storage": "50", "publicly_accessible": "true", "multi_az": "true"}},
			{`,"AllocatedStorage":100,"PubliclyAccessible":false,"MultiAZ":false`, fields{"allocated_storage": "100", "publicly_accessible": "false", "multi_az": "false"}},
			// A pending change has a member of the same name.
			{`,"PendingModifiedValues":{"MultiAZ":false}`, fields{"allocated_storage": "", "publicly_accessible": "", "multi_az": ""}},
		}},
		{"aws_dms_event_subscription", map[string]string{"DescribeEventSubscriptions": `{"EventSubscriptionsList":[{"CustSubscriptionId":"app","CustomerAwsId":"` + account + `"%s}]}`}, []fieldRow{
			{`,"Enabled":true`, fields{"enabled": "true"}},
			{`,"Enabled":false`, fields{"enabled": "false"}},
			{"", fields{"enabled": ""}},
		}},
		{"aws_dynamodb_table", map[string]string{"ListTables": `{"TableNames":["app"]}`, "DescribeTable": `{"Table":{"TableName":"app","TableArn":"arn:aws:dynamodb` + regional + `table/app"%s}}`}, []fieldRow{
			{`,"SSEDescription":{"SSEType":"KMS"},"StreamSpecification":{"StreamEnabled":true,"StreamViewType":"KEYS_ONLY"},"TableClassSummary":{"TableClass":"STANDARD_INFREQUENT_ACCESS"},"GlobalSecondaryIndexes":[{"IndexName":"private-response"}]`, fields{"sse_type": "KMS", "stream_view_type": "KEYS_ONLY", "table_class": "STANDARD_INFREQUENT_ACCESS", "global_secondary_index_count": "1"}},
			{"", fields{"sse_type": none, "stream_view_type": none, "table_class": "STANDARD", "global_secondary_index_count": "0"}},
			{`,"SSEDescription":{"Status":"UPDATING"},"StreamSpecification":{"StreamEnabled":true}`, fields{"sse_type": "", "stream_view_type": ""}},
			{`,"StreamSpecification":{"StreamEnabled":false}`, fields{"stream_view_type": none}},
		}},
		{"aws_dynamodb_global_table", map[string]string{"ListGlobalTables": `{"GlobalTables":[{"GlobalTableName":"app","ReplicationGroup":[{"RegionName":"us-east-1"}%s]}]}`}, []fieldRow{
			{`,{"RegionName":"us-west-2"}`, fields{"replica_count": "2"}},
			{"", fields{"replica_count": "1"}},
		}},
		{"aws_elasticache_replication_group", query("DescribeReplicationGroups", "ReplicationGroups", "ReplicationGroup", `<ReplicationGroupId>app</ReplicationGroupId><ARN>arn:aws:elasticache`+regional+`replicationgroup:app</ARN>`), []fieldRow{
			{`<AuthTokenEnabled>true</AuthTokenEnabled><SnapshotRetentionLimit>5</SnapshotRetentionLimit><NetworkType>ipv4</NetworkType>`, fields{"auth_token_enabled": "true", "snapshot_retention_limit": "5", "network_type": "ipv4"}},
			{`<AuthTokenEnabled>false</AuthTokenEnabled><SnapshotRetentionLimit>0</SnapshotRetentionLimit><NetworkType>dual_stack</NetworkType>`, fields{"auth_token_enabled": "false", "snapshot_retention_limit": "0", "network_type": "dual_stack"}},
			{"", fields{"auth_token_enabled": "", "snapshot_retention_limit": "", "network_type": ""}},
		}},
		{"aws_elasticache_cluster", query("DescribeCacheClusters", "CacheClusters", "CacheCluster", `<CacheClusterId>app</CacheClusterId><ARN>arn:aws:elasticache`+regional+`cluster:app</ARN>`), []fieldRow{
			{`<Engine>redis</Engine><AtRestEncryptionEnabled>true</AtRestEncryptionEnabled><NumCacheNodes>1</NumCacheNodes><SnapshotRetentionLimit>3</SnapshotRetentionLimit>`, fields{"at_rest_encryption_enabled": "true", "num_cache_nodes": "1", "snapshot_retention_limit": "3"}},
			{`<Engine>memcached</Engine><AtRestEncryptionEnabled>false</AtRestEncryptionEnabled><NumCacheNodes>3</NumCacheNodes>`, fields{"at_rest_encryption_enabled": "false", "num_cache_nodes": "3", "snapshot_retention_limit": none}},
			{`<Engine>redis</Engine>`, fields{"at_rest_encryption_enabled": "", "num_cache_nodes": "", "snapshot_retention_limit": ""}},
		}},
		{"aws_opensearch_domain", map[string]string{"/2021-01-01/domain": `{"DomainNames":[{"DomainName":"app"}]}`, "/2021-01-01/opensearch/domain/app": `{"DomainStatus":{"DomainName":"app","ARN":"arn:aws:es` + regional + `domain/app","EngineVersion":"OpenSearch_2.13"%s}}`}, []fieldRow{
			{`,"EBSOptions":{"EBSEnabled":true,"VolumeType":"gp3","VolumeSize":100,"Iops":3000},"AdvancedSecurityOptions":{"Enabled":true},"LogPublishingOptions":{"INDEX_SLOW_LOGS":{"Enabled":true},"AUDIT_LOGS":{"Enabled":true,"CloudWatchLogsLogGroupArn":"private-response"},"ES_APPLICATION_LOGS":{"Enabled":false}}`,
				fields{"ebs_volume_type": "gp3", "ebs_volume_size": "100", "ebs_iops": "3000", "advanced_security_enabled": "true", "enabled_log_types": "AUDIT_LOGS,INDEX_SLOW_LOGS"}},
			{`,"EBSOptions":{"EBSEnabled":true,"VolumeType":"gp2","VolumeSize":50},"AdvancedSecurityOptions":{"Enabled":false}`,
				fields{"ebs_volume_type": "gp2", "ebs_volume_size": "50", "ebs_iops": none, "advanced_security_enabled": "false", "enabled_log_types": none}},
			{`,"EBSOptions":{"EBSEnabled":false}`, fields{"ebs_volume_type": none, "ebs_volume_size": none, "ebs_iops": none, "advanced_security_enabled": ""}},
			{`,"LogPublishingOptions":{"INDEX_SLOW_LOGS":{"Enabled":true},"AUDIT_LOGS":{}}`, fields{"ebs_volume_type": "", "ebs_volume_size": "", "ebs_iops": "", "enabled_log_types": ""}},
		}},
		{efsFileSystemResourceType, map[string]string{"/2015-02-01/file-systems": `{"FileSystems":[{"FileSystemId":"fs-12345678"%s}]}`}, []fieldRow{
			{`,"Encrypted":true,"PerformanceMode":"generalPurpose","ThroughputMode":"provisioned","ProvisionedThroughputInMibps":12.5,"AvailabilityZoneName":"private-response"`, fields{"encrypted": "true", "performance_mode": "generalPurpose", "throughput_mode": "provisioned", "provisioned_throughput_mibps": "12.5", "one_zone": "true"}},
			{`,"Encrypted":false,"PerformanceMode":"maxIO","ThroughputMode":"elastic"`, fields{"encrypted": "false", "performance_mode": "maxIO", "throughput_mode": "elastic", "provisioned_throughput_mibps": none, "one_zone": "false"}},
			{"", fields{"encrypted": "", "performance_mode": "", "throughput_mode": "", "provisioned_throughput_mibps": ""}},
		}},
		{efsAccessPointResourceType, map[string]string{"/2015-02-01/access-points": `{"AccessPoints":[{"AccessPointId":"fsap-11111111","FileSystemId":"fs-12345678"%s}]}`}, []fieldRow{
			{`,"PosixUser":{"Uid":7654321,"Gid":7654321},"RootDirectory":{"Path":"/private-response"}`, fields{"posix_user_enforced": "true", "root_directory_restricted": "true"}},
			{`,"RootDirectory":{"Path":"/"}`, fields{"posix_user_enforced": "false", "root_directory_restricted": "false"}},
			{"", fields{"root_directory_restricted": ""}},
		}},
		{efsMountTargetResourceType, map[string]string{
			"/2015-02-01/file-systems":  `{"FileSystems":[{"FileSystemId":"fs-12345678","OwnerId":"` + account + `"}]}`,
			"/2015-02-01/mount-targets": `{"MountTargets":[{"MountTargetId":"fsmt-12345678","FileSystemId":"fs-12345678","SubnetId":"subnet-12345678"%s}]}`}, []fieldRow{
			{`,"IpAddress":"private-response","Ipv6Address":"private-response"`, fields{"ip_address_type": "DUAL_STACK"}},
			{`,"IpAddress":"private-response"`, fields{"ip_address_type": "IPV4_ONLY"}},
			{`,"Ipv6Address":"private-response"`, fields{"ip_address_type": "IPV6_ONLY"}},
			{"", fields{"ip_address_type": ""}},
		}},
		{efsReplicationConfigurationResourceType, map[string]string{"/2015-02-01/file-systems/replication-configurations": `{"Replications":[{"SourceFileSystemId":"fs-11111111","SourceFileSystemArn":"arn:aws:elasticfilesystem` + regional + `file-system/fs-11111111","SourceFileSystemRegion":"us-east-1","Destinations":[{"FileSystemId":"fs-22222222",%s}]}]}`}, []fieldRow{
			{`"Region":"us-west-2","OwnerId":"222222222222"`, fields{"cross_region": "true", "cross_account": "true"}},
			{`"Region":"us-east-1","OwnerId":"` + account + `"`, fields{"cross_region": "false", "cross_account": "false"}},
		}},
		{"aws_internet_gateway", ec2("DescribeInternetGateways", "internetGatewaySet", `<internetGatewayId>igw-12345678</internetGatewayId><ownerId>`+account+`</ownerId>`), []fieldRow{
			{`<attachmentSet><item><vpcId>vpc-12345678</vpcId></item></attachmentSet>`, fields{"attached": "true"}},
			{`<attachmentSet/>`, fields{"attached": "false"}},
			{"", fields{"attached": ""}},
		}},
		{"aws_egress_only_internet_gateway", ec2("DescribeEgressOnlyInternetGateways", "egressOnlyInternetGatewaySet", `<egressOnlyInternetGatewayId>eigw-12345678</egressOnlyInternetGatewayId>`), []fieldRow{
			{`<attachmentSet><item><vpcId>vpc-12345678</vpcId></item></attachmentSet>`, fields{"attached": "true"}},
			{`<attachmentSet/>`, fields{"attached": "false"}},
			{"", fields{"attached": ""}},
		}},
		{"aws_vpc_endpoint", ec2("DescribeVpcEndpoints", "vpcEndpointSet", `<vpcEndpointId>vpce-12345678</vpcEndpointId>`), []fieldRow{
			{`<serviceName>com.amazonaws.us-east-1.ecr.dkr</serviceName><ipAddressType>ipv4</ipAddressType>`, fields{"service": "com.amazonaws.ecr.dkr", "ip_address_type": "ipv4"}},
			{`<serviceName>com.amazonaws.us-west-2.s3</serviceName><serviceRegion>us-west-2</serviceRegion><ipAddressType>dualstack</ipAddressType>`, fields{"service": "com.amazonaws.s3", "ip_address_type": "dualstack"}},
			{`<serviceName>com.amazonaws.vpce.us-east-1.vpce-svc-12345678</serviceName>`, fields{"service": none, "ip_address_type": ""}},
			{`<vpcEndpointType>ServiceNetwork</vpcEndpointType>`, fields{"service": none}},
			{`<vpcEndpointType>Interface</vpcEndpointType>`, fields{"service": ""}},
		}},
		{"aws_vpc_endpoint_service", ec2("DescribeVpcEndpointServiceConfigurations", "serviceConfigurationSet", `<serviceId>vpce-svc-12345678</serviceId><privateDnsName>private-response</privateDnsName>`), []fieldRow{
			{`<supportedIpAddressTypeSet><item>ipv6</item><item>ipv4</item></supportedIpAddressTypeSet>`, fields{"supported_ip_address_types": "ipv4,ipv6"}},
			{`<supportedIpAddressTypeSet><item>ipv4</item></supportedIpAddressTypeSet>`, fields{"supported_ip_address_types": "ipv4"}},
			{"", fields{"supported_ip_address_types": ""}},
		}},
		{"aws_ec2_transit_gateway", ec2("DescribeTransitGateways", "transitGatewaySet", `<transitGatewayId>tgw-12345678</transitGatewayId><description>private-response</description>`), []fieldRow{
			{`<options><amazonSideAsn>4200000000</amazonSideAsn><autoAcceptSharedAttachments>enable</autoAcceptSharedAttachments><defaultRouteTableAssociation>enable</defaultRouteTableAssociation><defaultRouteTablePropagation>enable</defaultRouteTablePropagation><dnsSupport>enable</dnsSupport><securityGroupReferencingSupport>enable</securityGroupReferencingSupport><vpnEcmpSupport>enable</vpnEcmpSupport></options>`,
				fields{"amazon_side_asn": "4200000000", "auto_accept_shared_attachments": "enable", "default_route_table_association": "enable", "default_route_table_propagation": "enable", "dns_support": "enable", "security_group_referencing_support": "enable", "vpn_ecmp_support": "enable"}},
			{`<options><amazonSideAsn>64512</amazonSideAsn><autoAcceptSharedAttachments>disable</autoAcceptSharedAttachments><defaultRouteTableAssociation>disable</defaultRouteTableAssociation><defaultRouteTablePropagation>disable</defaultRouteTablePropagation><dnsSupport>disable</dnsSupport><securityGroupReferencingSupport>disable</securityGroupReferencingSupport><vpnEcmpSupport>disable</vpnEcmpSupport></options>`,
				fields{"amazon_side_asn": "64512", "auto_accept_shared_attachments": "disable", "default_route_table_association": "disable", "default_route_table_propagation": "disable", "dns_support": "disable", "security_group_referencing_support": "disable", "vpn_ecmp_support": "disable"}},
			{`<options/>`, fields{"amazon_side_asn": "", "dns_support": ""}},
			{"", fields{"amazon_side_asn": "", "vpn_ecmp_support": ""}},
		}},
		{"aws_vpn_gateway", ec2("DescribeVpnGateways", "vpnGatewaySet", `<vpnGatewayId>vgw-12345678</vpnGatewayId>`), []fieldRow{
			{`<amazonSideAsn>64512</amazonSideAsn>`, fields{"amazon_side_asn": "64512"}},
			{`<amazonSideAsn>65000</amazonSideAsn>`, fields{"amazon_side_asn": "65000"}},
			{"", fields{"amazon_side_asn": ""}},
		}},
		{"aws_customer_gateway", ec2("DescribeCustomerGateways", "customerGatewaySet", `<customerGatewayId>cgw-12345678</customerGatewayId><ipAddress>private-response</ipAddress>`), []fieldRow{
			{`<bgpAsn>65000</bgpAsn>`, fields{"bgp_asn": "65000"}},
			{`<bgpAsnExtended>4200000000</bgpAsnExtended>`, fields{"bgp_asn": "4200000000"}},
			{"", fields{"bgp_asn": ""}},
		}},
		{"aws_route53_zone", map[string]string{"/2013-04-01/hostedzone": `<ListHostedZonesResponse><HostedZones><HostedZone><Id>Z123</Id><Name>example.org.</Name>%s</HostedZone></HostedZones><IsTruncated>false</IsTruncated></ListHostedZonesResponse>`}, []fieldRow{
			{`<Config><PrivateZone>true</PrivateZone></Config>`, fields{"private": "true"}},
			{`<Config><PrivateZone>false</PrivateZone></Config>`, fields{"private": "false"}},
			{`<Config><Comment>private-response</Comment></Config>`, fields{"private": ""}},
		}},
		{route53HealthCheckResourceType, map[string]string{"/2013-04-01/healthcheck": `<ListHealthChecksResponse><HealthChecks><HealthCheck><Id>12345678-1234-1234-1234-123456789012</Id><HealthCheckConfig><SearchString>private-response</SearchString>%s</HealthCheckConfig></HealthCheck></HealthChecks><IsTruncated>false</IsTruncated></ListHealthChecksResponse>`}, []fieldRow{
			{`<Type>HTTPS</Type><FailureThreshold>3</FailureThreshold><RequestInterval>30</RequestInterval><Port>443</Port><Inverted>false</Inverted>`, fields{"failure_threshold": "3", "request_interval": "30", "port": "443", "inverted": "false"}},
			{`<Type>HTTPS</Type><FailureThreshold>5</FailureThreshold><RequestInterval>10</RequestInterval><Port>8443</Port><Inverted>true</Inverted>`, fields{"failure_threshold": "5", "request_interval": "10", "port": "8443", "inverted": "true"}},
			{`<Type>CALCULATED</Type>`, fields{"failure_threshold": none, "request_interval": none, "port": none, "inverted": ""}},
			{`<Type>HTTPS</Type>`, fields{"failure_threshold": "", "request_interval": "", "port": ""}},
		}},
		{"aws_route53_record", map[string]string{
			"/2013-04-01/hostedzone":            `<ListHostedZonesResponse><HostedZones><HostedZone><Id>Z123</Id><Name>example.org.</Name></HostedZone></HostedZones><IsTruncated>false</IsTruncated></ListHostedZonesResponse>`,
			"/2013-04-01/hostedzone/Z123/rrset": `<ListResourceRecordSetsResponse><ResourceRecordSets><ResourceRecordSet><Name>www.example.org.</Name><Type>A</Type><SetIdentifier>private-response</SetIdentifier>%s</ResourceRecordSet></ResourceRecordSets><IsTruncated>false</IsTruncated></ListResourceRecordSetsResponse>`}, []fieldRow{
			{`<Weight>0</Weight><TTL>60</TTL>`, fields{"routing_policy": "weighted", "weight": "0", "failover": none, "evaluate_target_health": none}},
			{`<Failover>PRIMARY</Failover><AliasTarget><DNSName>private-response</DNSName><EvaluateTargetHealth>true</EvaluateTargetHealth></AliasTarget>`, fields{"routing_policy": "failover", "weight": none, "failover": "PRIMARY", "evaluate_target_health": "true"}},
			{`<Region>us-west-2</Region>`, fields{"routing_policy": "latency"}},
			{`<MultiValueAnswer>true</MultiValueAnswer>`, fields{"routing_policy": "multivalue"}},
			{"", fields{"routing_policy": ""}},
		}},
		{"aws_lb_target_group", query("DescribeTargetGroups", "TargetGroups", "member", `<TargetGroupArn>`+testELBGroup+`</TargetGroupArn><HealthCheckPath>/private-response</HealthCheckPath>`), []fieldRow{
			{`<TargetType>ip</TargetType><HealthCheckEnabled>true</HealthCheckEnabled><HealthCheckProtocol>HTTP</HealthCheckProtocol><HealthCheckPort>traffic-port</HealthCheckPort><HealthCheckIntervalSeconds>30</HealthCheckIntervalSeconds><HealthCheckTimeoutSeconds>5</HealthCheckTimeoutSeconds><HealthyThresholdCount>5</HealthyThresholdCount><UnhealthyThresholdCount>2</UnhealthyThresholdCount><Matcher><HttpCode>200-299</HttpCode></Matcher>`,
				fields{"health_check_enabled": "true", "health_check_protocol": "HTTP", "health_check_port": "traffic-port", "health_check_interval": "30", "health_check_timeout": "5", "healthy_threshold": "5", "unhealthy_threshold": "2", "health_check_matcher": "200-299"}},
			{`<TargetType>lambda</TargetType><HealthCheckEnabled>false</HealthCheckEnabled><HealthCheckIntervalSeconds>35</HealthCheckIntervalSeconds><HealthCheckTimeoutSeconds>30</HealthCheckTimeoutSeconds><HealthyThresholdCount>3</HealthyThresholdCount><UnhealthyThresholdCount>3</UnhealthyThresholdCount><Matcher><HttpCode>200</HttpCode></Matcher>`,
				fields{"health_check_enabled": "false", "health_check_protocol": none, "health_check_port": none, "health_check_interval": "35", "health_check_timeout": "30", "healthy_threshold": "3", "unhealthy_threshold": "3", "health_check_matcher": "200"}},
			{`<TargetType>instance</TargetType><HealthCheckProtocol>TCP</HealthCheckProtocol>`, fields{"health_check_matcher": none, "health_check_interval": "", "healthy_threshold": ""}},
			{`<TargetType>ip</TargetType><HealthCheckProtocol>HTTP</HealthCheckProtocol><ProtocolVersion>GRPC</ProtocolVersion><Matcher><GrpcCode>0-99</GrpcCode></Matcher>`, fields{"health_check_matcher": "0-99", "health_check_enabled": "", "health_check_port": ""}},
		}},
		{"aws_lb_listener", map[string]string{"DescribeLoadBalancers": balancers, "DescribeListeners": `<DescribeListenersResponse><DescribeListenersResult><Listeners><member><LoadBalancerArn>` + testELB + `</LoadBalancerArn><ListenerArn>` + testELBListener + `</ListenerArn>%s</member></Listeners></DescribeListenersResult></DescribeListenersResponse>`}, []fieldRow{
			{`<Protocol>HTTPS</Protocol><Certificates><member><CertificateArn>` + testELBCert + `</CertificateArn></member></Certificates><MutualAuthentication><Mode>verify</Mode><TrustStoreArn>private-response</TrustStoreArn></MutualAuthentication><DefaultActions>` + testELBActions + `</DefaultActions>`,
				fields{"mutual_authentication_mode": "verify", "default_action_types": "authenticate-oidc,forward"}},
			{`<Protocol>HTTP</Protocol><DefaultActions><member><Type>redirect</Type><RedirectConfig><Host>private-response</Host></RedirectConfig></member></DefaultActions>`, fields{"mutual_authentication_mode": none, "default_action_types": "redirect"}},
			{`<Protocol>HTTPS</Protocol><Certificates><member><CertificateArn>` + testELBCert + `</CertificateArn></member></Certificates><DefaultActions>` + testELBActions + `</DefaultActions>`, fields{"mutual_authentication_mode": "off"}},
		}},
		{"aws_lb_listener_rule", map[string]string{"DescribeLoadBalancers": balancers, "DescribeListeners": "<DescribeListenersResponse><DescribeListenersResult>" + testELBListeners + "</DescribeListenersResult></DescribeListenersResponse>",
			"DescribeRules": `<DescribeRulesResponse><DescribeRulesResult><Rules><member><RuleArn>` + testELBRule + `</RuleArn><IsDefault>false</IsDefault><Priority>1</Priority>%s</member></Rules></DescribeRulesResult></DescribeRulesResponse>`}, []fieldRow{
			{`<Actions><member><Type>fixed-response</Type><FixedResponseConfig><MessageBody>private-response</MessageBody></FixedResponseConfig></member></Actions><Conditions><member><Field>path-pattern</Field><Values><member>/private-response</member></Values></member><member><Field>host-header</Field></member></Conditions>`, fields{"action_types": "fixed-response", "condition_fields": "host-header,path-pattern"}},
			{`<Actions>` + testELBActions + `</Actions><Conditions><member><Field>source-ip</Field></member></Conditions>`, fields{"action_types": "authenticate-oidc,forward", "condition_fields": "source-ip"}},
			{`<Actions>` + testELBActions + `</Actions>`, fields{"condition_fields": ""}},
		}},
		{"aws_autoscaling_group", query("DescribeAutoScalingGroups", "AutoScalingGroups", "member", `<AutoScalingGroupName>pool</AutoScalingGroupName><AutoScalingGroupARN>arn:aws:autoscaling`+regional+`autoScalingGroup:uuid:autoScalingGroupName/pool</AutoScalingGroupARN><MinSize>0</MinSize><MaxSize>1</MaxSize><DesiredCapacity>0</DesiredCapacity>`), []fieldRow{
			{`<HealthCheckType>ELB,EBS</HealthCheckType><HealthCheckGracePeriod>300</HealthCheckGracePeriod><MaxInstanceLifetime>604800</MaxInstanceLifetime><MixedInstancesPolicy><InstancesDistribution><OnDemandPercentageAboveBaseCapacity>0</OnDemandPercentageAboveBaseCapacity></InstancesDistribution></MixedInstancesPolicy>`,
				fields{"health_check_type": "EBS,ELB", "health_check_grace_period": "300", "max_instance_lifetime": "604800", "on_demand_percentage": "0"}},
			{`<HealthCheckType>EC2</HealthCheckType><HealthCheckGracePeriod>0</HealthCheckGracePeriod><MaxInstanceLifetime>0</MaxInstanceLifetime>`, fields{"health_check_type": "EC2", "health_check_grace_period": "0", "max_instance_lifetime": none, "on_demand_percentage": none}},
			{`<MixedInstancesPolicy/>`, fields{"health_check_type": "", "health_check_grace_period": "", "on_demand_percentage": ""}},
		}},
		{"aws_autoscaling_policy", query("DescribePolicies", "ScalingPolicies", "member", `<PolicyARN>arn:aws:autoscaling`+regional+`scalingPolicy:uuid:autoScalingGroupName/pool:policyName/cpu</PolicyARN><PolicyName>cpu</PolicyName><AutoScalingGroupName>pool</AutoScalingGroupName>`), []fieldRow{
			{`<PolicyType>TargetTrackingScaling</PolicyType><TargetTrackingConfiguration><TargetValue>62.5</TargetValue></TargetTrackingConfiguration>`, fields{"adjustment_type": none, "target_value": "62.5"}},
			{`<PolicyType>StepScaling</PolicyType><AdjustmentType>ChangeInCapacity</AdjustmentType>`, fields{"adjustment_type": "ChangeInCapacity", "target_value": none}},
			{"", fields{"adjustment_type": "", "target_value": ""}},
		}},
		{"aws_ecs_capacity_provider", map[string]string{"ListClusters": `{"clusterArns":[]}`, "DescribeCapacityProviders": `{"capacityProviders":[{"name":"pool","capacityProviderArn":"arn:aws:ecs` + regional + `capacity-provider/pool","status":"ACTIVE",%s}]}`}, []fieldRow{
			{`"autoScalingGroupProvider":{"autoScalingGroupArn":"arn:aws:autoscaling` + regional + `autoScalingGroup:uuid:autoScalingGroupName/pool","managedTerminationProtection":"ENABLED","managedScaling":{"status":"ENABLED","targetCapacity":90}}`, fields{"managed_termination_protection": "ENABLED", "managed_scaling": "ENABLED", "managed_scaling_target_capacity": "90"}},
			{`"autoScalingGroupProvider":{"autoScalingGroupArn":"arn:aws:autoscaling` + regional + `autoScalingGroup:uuid:autoScalingGroupName/pool","managedTerminationProtection":"DISABLED","managedScaling":{"status":"DISABLED"}}`, fields{"managed_termination_protection": "DISABLED", "managed_scaling": "DISABLED", "managed_scaling_target_capacity": none}},
			{`"managedInstancesProvider":{"infrastructureRoleArn":"` + role + `","instanceLaunchTemplate":{"ec2InstanceProfileArn":"arn:aws:iam::` + account + `:instance-profile/worker"}}`, fields{"managed_termination_protection": none, "managed_scaling": none, "managed_scaling_target_capacity": none}},
			{`"autoScalingGroupProvider":{"autoScalingGroupArn":"arn:aws:autoscaling` + regional + `autoScalingGroup:uuid:autoScalingGroupName/pool"}`, fields{"managed_termination_protection": "", "managed_scaling": "", "managed_scaling_target_capacity": ""}},
		}},
		{"aws_eks_cluster", map[string]string{"/clusters": `{"clusters":["dev"]}`, "/clusters/dev": `{"cluster":{"name":"dev","status":"ACTIVE","arn":"arn:aws:eks` + regional + `cluster/dev","roleArn":"` + role + `"%s}}`}, []fieldRow{
			{`,"deletionProtection":true,"upgradePolicy":{"supportType":"EXTENDED"},"kubernetesNetworkConfig":{"ipFamily":"ipv6"},"resourcesVpcConfig":{"endpointPrivateAccess":false,"endpointPublicAccess":true,"publicAccessCidrs":["203.0.113.0/24","198.51.100.0/24"]},"logging":{"clusterLogging":[{"types":["scheduler"],"enabled":false},{"types":["audit","api"],"enabled":true}]},"encryptionConfig":[{"provider":{"keyArn":"arn:aws:kms` + regional + `key/` + identityKeyID + `"}}]`,
				fields{"endpoint_private_access": "false", "endpoint_public_access": "true", "deletion_protection": "true", "support_type": "EXTENDED", "ip_family": "ipv6", "public_access_cidrs": "198.51.100.0/24,203.0.113.0/24", "enabled_log_types": "api,audit", "secrets_kms_encryption": "true"}},
			{`,"deletionProtection":false,"upgradePolicy":{"supportType":"STANDARD"},"kubernetesNetworkConfig":{"ipFamily":"ipv4"},"resourcesVpcConfig":{"endpointPrivateAccess":true,"endpointPublicAccess":false,"publicAccessCidrs":[]},"logging":{"clusterLogging":[{"types":["api"],"enabled":false}]}`,
				fields{"endpoint_private_access": "true", "endpoint_public_access": "false", "deletion_protection": "false", "support_type": "STANDARD", "ip_family": "ipv4", "public_access_cidrs": none, "enabled_log_types": none, "secrets_kms_encryption": "false"}},
			{`,"resourcesVpcConfig":{"endpointPublicAccess":true}`, fields{"endpoint_private_access": "", "deletion_protection": "", "support_type": "", "ip_family": "", "public_access_cidrs": "", "enabled_log_types": ""}},
			{`,"resourcesVpcConfig":{},"logging":{"clusterLogging":[{"types":["audit"],"enabled":true},{"types":["api"]}]}`, fields{"endpoint_public_access": "", "public_access_cidrs": "", "enabled_log_types": ""}},
			{`,"logging":{"clusterLogging":[{"enabled":true}]}`, fields{"enabled_log_types": ""}},
			{`,"logging":{}`, fields{"enabled_log_types": ""}},
		}},
		{"aws_eks_node_group", map[string]string{"/clusters": `{"clusters":["dev"]}`, "/clusters/dev/node-groups": `{"nodegroups":["blue"]}`, "/clusters/dev/node-groups/blue": `{"nodegroup":{"clusterName":"dev","nodegroupName":"blue","nodegroupArn":"arn:aws:eks` + regional + `nodegroup/dev/blue/uuid","nodeRole":"` + role + `"%s}}`}, []fieldRow{
			{`,"scalingConfig":{"minSize":0,"maxSize":4,"desiredSize":2},"diskSize":20,"instanceTypes":["m7g.large","m6g.large"]`, fields{"min_size": "0", "max_size": "4", "disk_size": "20", "instance_types": "m7g.large,m6g.large"}},
			{`,"scalingConfig":{"minSize":1,"maxSize":6,"desiredSize":2},"launchTemplate":{"id":"lt-1234567890abcdef0"}`, fields{"min_size": "1", "max_size": "6", "disk_size": none, "instance_types": none}},
			{"", fields{"min_size": "", "max_size": "", "disk_size": "", "instance_types": ""}},
		}},
		{"aws_eks_fargate_profile", map[string]string{"/clusters": `{"clusters":["dev"]}`, "/clusters/dev/fargate-profiles": `{"fargateProfileNames":["jobs"]}`, "/clusters/dev/fargate-profiles/jobs": `{"fargateProfile":{"clusterName":"dev","fargateProfileName":"jobs","fargateProfileArn":"arn:aws:eks` + regional + `fargateprofile/dev/jobs/uuid","podExecutionRoleArn":"` + role + `"%s}}`}, []fieldRow{
			{`,"selectors":[{"namespace":"web","labels":{"app":"private-response"}},{"namespace":"batch-*"},{"namespace":"web"}]`, fields{"namespaces": "batch-*,web"}},
			{`,"selectors":[{"namespace":"web"}]`, fields{"namespaces": "web"}},
			{`,"selectors":[{"labels":{"app":"private-response"}}]`, fields{"namespaces": ""}},
			{"", fields{"namespaces": ""}},
		}},
		{"aws_eks_access_entry", map[string]string{"/clusters": `{"clusters":["dev"]}`, "/clusters/dev/access-entries": `{"accessEntries":["` + role + `"]}`, "/clusters/dev/access-entries/" + role: `{"accessEntry":{"clusterName":"dev","principalArn":"` + role + `","accessEntryArn":"arn:aws:eks` + regional + `access-entry/dev/role/` + account + `/node/id","type":"STANDARD","username":"private-response"%s}}`}, []fieldRow{
			{`,"kubernetesGroups":["viewers","admins"]`, fields{"kubernetes_groups": "admins,viewers"}},
			{`,"kubernetesGroups":[]`, fields{"kubernetes_groups": none}},
			{`,"kubernetesGroups":["a,b"]`, fields{"kubernetes_groups": ""}},
			{"", fields{"kubernetes_groups": ""}},
		}},
		{"aws_sqs_queue", map[string]string{"ListQueues": `{"QueueUrls":["https://sqs.us-east-1.amazonaws.com/` + account + `/app"]}`, "GetQueueAttributes": `{"Attributes":{"QueueArn":"arn:aws:sqs` + regional + `app"%s}}`}, []fieldRow{
			{`,"VisibilityTimeout":"30","MessageRetentionPeriod":"345600","DelaySeconds":"0","MaximumMessageSize":"262144","ReceiveMessageWaitTimeSeconds":"20","KmsMasterKeyId":"private-response","SqsManagedSseEnabled":"false"`,
				fields{"visibility_timeout_seconds": "30", "message_retention_seconds": "345600", "delay_seconds": "0", "max_message_size": "262144", "receive_wait_time_seconds": "20", "encryption": "SSE-KMS"}},
			{`,"VisibilityTimeout":"60","MessageRetentionPeriod":"60","DelaySeconds":"5","MaximumMessageSize":"1024","ReceiveMessageWaitTimeSeconds":"0","SqsManagedSseEnabled":"true"`,
				fields{"visibility_timeout_seconds": "60", "message_retention_seconds": "60", "delay_seconds": "5", "max_message_size": "1024", "receive_wait_time_seconds": "0", "encryption": "SSE-SQS"}},
			{`,"SqsManagedSseEnabled":"false"`, fields{"encryption": none, "content_based_deduplication": none}},
			{"", fields{"visibility_timeout_seconds": "", "message_retention_seconds": "", "delay_seconds": "", "max_message_size": "", "receive_wait_time_seconds": "", "encryption": ""}},
		}},
		{"aws_sqs_queue", map[string]string{"ListQueues": `{"QueueUrls":["https://sqs.us-east-1.amazonaws.com/` + account + `/app.fifo"]}`, "GetQueueAttributes": `{"Attributes":{"QueueArn":"arn:aws:sqs` + regional + `app.fifo"%s}}`}, []fieldRow{
			{`,"ContentBasedDeduplication":"true"`, fields{"content_based_deduplication": "true"}},
			{`,"ContentBasedDeduplication":"false"`, fields{"content_based_deduplication": "false"}},
			{"", fields{"content_based_deduplication": ""}},
		}},
		{"aws_cloudwatch_event_bus", map[string]string{"ListEventBuses": `{"EventBuses":[{"Name":"sales","Arn":"` + msgEvents + `event-bus/sales"%s}]}`}, []fieldRow{
			{`,"Policy":"private-response"`, fields{"policy_attached": "true"}},
			{"", fields{"policy_attached": "false"}},
		}},
		{"aws_cloudwatch_event_rule", map[string]string{"ListEventBuses": `{"EventBuses":[{"Name":"default","Arn":"` + msgEvents + `event-bus/default"}]}`, "ListRules": `{"Rules":[{"Name":"daily","Arn":"` + msgEvents + `rule/daily","State":"ENABLED"%s}]}`}, []fieldRow{
			{`,"ScheduleExpression":"cron(0 20 * * ? *)"`, fields{"schedule_expression": "cron(0 20 * * ? *)"}},
			{`,"ScheduleExpression":"rate(5 minutes)","EventPattern":"private-response"`, fields{"schedule_expression": "rate(5 minutes)"}},
			{`,"EventPattern":"private-response"`, fields{"schedule_expression": none}},
			{"", fields{"schedule_expression": ""}},
		}},
		{"aws_secretsmanager_secret", map[string]string{"ListSecrets": `{"SecretList":[{"Name":"app","ARN":"arn:aws:secretsmanager` + regional + `secret:app-Ab12Cd"%s}]}`}, []fieldRow{
			{`,"RotationRules":{"ScheduleExpression":"rate(10 days)","AutomaticallyAfterDays":10}`, fields{"rotation_schedule": "rate(10 days)"}},
			{`,"RotationRules":{"AutomaticallyAfterDays":30}`, fields{"rotation_schedule": "every 30 days"}},
			{"", fields{"rotation_schedule": none}},
			{`,"RotationRules":{}`, fields{"rotation_schedule": ""}},
			{`,"RotationLambdaARN":"arn:aws:lambda` + regional + `function:rotate"`, fields{"rotation_schedule": ""}},
			{`,"RotationEnabled":true`, fields{"rotation_enabled": "true", "rotation_schedule": ""}},
			{`,"RotationEnabled":false`, fields{"rotation_enabled": "false", "rotation_schedule": none}},
			{`,"LastRotatedDate":1700000000`, fields{"rotation_enabled": "", "rotation_schedule": ""}},
			{`,"NextRotationDate":1700000000`, fields{"rotation_enabled": "", "rotation_schedule": ""}},
		}},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			scan := dataScan
			switch {
			case strings.HasPrefix(tc.kind, "aws_route53_"):
				scan = scanNetworkFixture
			case strings.HasPrefix(tc.kind, "aws_iam_"):
				scan = identityFixture
			}
			checkFieldRows(t, tc.kind, tc.rows, func(body string) inventory.Collection {
				return scan(t, tc.kind, func(r *http.Request) (*http.Response, error) {
					// Tag reads must echo the exact ARN of each parent and child.
					if r.FormValue("Action") == "DescribeTags" {
						return snsQueryResponse("DescribeTags", testELBTags(r.FormValue("ResourceArns.member.1"), ""))
					}
					responses := make(map[string]string, len(tc.responses))
					for op, response := range tc.responses {
						responses[op] = strings.Replace(response, "%s", body, 1)
					}
					return inventoryResponse(t, responses, r)
				})
			})
		})
	}
}

func TestInventoryFirewallFields(t *testing.T) {
	const prefix = "arn:aws:network-firewall:us-east-1:123456789012:"
	const firewall, policy = prefix + "firewall/edge", prefix + "firewall-policy/policy"
	actions := func(values ...string) cbor.List {
		var out cbor.List
		for _, v := range values {
			out = append(out, cbor.String(v))
		}
		return out
	}
	unprotected := func() cbor.Map {
		return cbor.Map{"FirewallArn": cbor.String(firewall), "FirewallPolicyArn": cbor.String(policy), "TransitGatewayId": cbor.String("tgw-12345678")}
	}
	protected := func(on bool) cbor.Map {
		out := unprotected()
		for _, name := range []string{"DeleteProtection", "FirewallPolicyChangeProtection", "SubnetChangeProtection"} {
			out[name] = cbor.Bool(on)
		}
		return out
	}
	bodies := map[string]cbor.Map{
		"on": protected(true), "off": protected(false), "unreported": unprotected(),
		"strict": {"StatefulEngineOptions": cbor.Map{"RuleOrder": cbor.String("STRICT_ORDER")}, "StatefulDefaultActions": actions("aws:drop_strict", "aws:alert_strict"), "StatelessDefaultActions": actions("private-response", "aws:pass")},
		"action": {"StatelessDefaultActions": actions("aws:forward_to_sfe")},
		"bare":   {},
	}
	for kind, rows := range map[string][]fieldRow{
		nfwFirewall: {
			{"on", map[string]string{"delete_protection": "true", "firewall_policy_change_protection": "true", "subnet_change_protection": "true"}},
			{"off", map[string]string{"delete_protection": "false", "firewall_policy_change_protection": "false", "subnet_change_protection": "false"}},
			// New firewalls are protected, so a missing flag is not false.
			{"unreported", map[string]string{"delete_protection": "", "firewall_policy_change_protection": "", "subnet_change_protection": ""}},
		},
		nfwPolicy: {
			{"strict", map[string]string{"stateful_rule_order": "STRICT_ORDER", "stateful_default_actions": "aws:alert_strict,aws:drop_strict", "stateless_default_actions": "aws:pass,custom"}},
			{"action", map[string]string{"stateful_rule_order": "DEFAULT_ACTION_ORDER", "stateful_default_actions": inventory.NotSet, "stateless_default_actions": "aws:forward_to_sfe"}},
			{"bare", map[string]string{"stateless_default_actions": ""}},
		},
	} {
		t.Run(kind, func(t *testing.T) {
			checkFieldRows(t, kind, rows, func(body string) inventory.Collection {
				return scanNetworkFixture(t, kind, func(r *http.Request) (*http.Response, error) {
					switch strings.TrimPrefix(r.URL.Path, "/service/NetworkFirewall_20201112/operation/") {
					case "ListFirewalls":
						return routingCBOR(cbor.Map{"Firewalls": cbor.List{cbor.Map{"FirewallArn": cbor.String(firewall)}}})
					case "DescribeFirewall":
						return routingCBOR(cbor.Map{"Firewall": bodies[body], "FirewallStatus": cbor.Map{"Status": cbor.String("READY")}})
					case "ListFirewallPolicies":
						return routingCBOR(cbor.Map{"FirewallPolicies": cbor.List{cbor.Map{"Arn": cbor.String(policy)}}})
					case "DescribeFirewallPolicy":
						return routingCBOR(cbor.Map{"FirewallPolicyResponse": cbor.Map{"FirewallPolicyArn": cbor.String(policy), "FirewallPolicyStatus": cbor.String("ACTIVE")}, "FirewallPolicy": bodies[body]})
					}
					t.Fatal(r.URL.Path)
					return nil, nil
				})
			})
		})
	}
}
