// SPDX-License-Identifier: Apache-2.0

//go:build !tfm_select || !tfm_aws || !tfm_aws_core

package aws

import (
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"

	cbor "github.com/chenrui333/terraformer/internal/cbortest"
	"github.com/chenrui333/terraformer/internal/inventory"
)

type estateCase struct {
	kind, id, owner string
	// Bodies by operation, or by path. A body can depend on its request.
	list  map[string]string
	cbor  cbor.Map
	empty string // The answer of the first operation without objects.
	want  map[string]string
	links []string
	// Edits of the bodies that make the object another manager's or unusable.
	external, unknown []string
}

const estateNotSet = inventory.NotSet

func estateCases() []estateCase {
	const (
		scoped = ":us-east-1:123456789012:"
		tag    = `<tagSet><item><key>team</key><value>private-response</value></item></tagSet>`
		stack  = `<tagSet><item><key>aws:cloudformation:stack-name</key><value>private-response</value></item></tagSet>`
		kms    = "11111111-2222-3333-4444-555555555555"
		key    = "arn:aws:kms" + scoped + "key/" + kms
		topic  = "arn:aws:sns" + scoped + "alerts"
		trail  = "arn:aws:cloudtrail" + scoped + "trail/audit"
		stream = "arn:aws:kinesis" + scoped + "stream/orders"
	)
	ec2 := func(action, set, item string) map[string]string {
		return map[string]string{action: "<" + action + "Response><" + set + "><item>" + item + "</item></" + set + "></" + action + "Response>"}
	}
	query := func(action, body string) map[string]string {
		return map[string]string{action: "<" + action + "Response><" + action + "Result>" + body + "</" + action + "Result></" + action + "Response>"}
	}
	database := func(engine string) estateCase {
		return estateCase{kind: "aws_" + engine + "_cluster", id: "graph", owner: "account",
			list: query("DescribeDBClusters", `<DBClusters><DBCluster><DBClusterIdentifier>graph</DBClusterIdentifier><DBClusterArn>arn:aws:rds`+scoped+`cluster:graph</DBClusterArn><Status>available</Status>
				<Engine>`+engine+`</Engine><EngineVersion>5.0.0</EngineVersion><DBClusterParameterGroup>tuned</DBClusterParameterGroup><StorageType>iopt1</StorageType><NetworkType>IPV4</NetworkType>
				<EnabledCloudwatchLogsExports><member>audit</member></EnabledCloudwatchLogsExports><StorageEncrypted>true</StorageEncrypted><DeletionProtection>true</DeletionProtection><Port>8182</Port><BackupRetentionPeriod>7</BackupRetentionPeriod>
				<IAMDatabaseAuthenticationEnabled>true</IAMDatabaseAuthenticationEnabled><CopyTagsToSnapshot>false</CopyTagsToSnapshot><KmsKeyId>`+key+`</KmsKeyId>
				<DBClusterMembers><DBClusterMember><DBInstanceIdentifier>node</DBInstanceIdentifier></DBClusterMember></DBClusterMembers><MasterUsername>private-response</MasterUsername><TagList/></DBCluster></DBClusters>`),
			empty: query("DescribeDBClusters", `<DBClusters/>`)["DescribeDBClusters"],
			want: map[string]string{"engine_version": "5.0.0", "encrypted": "true", "port": "8182", "parameter_group": "tuned", "backup_retention_period": "7", "deletion_protection": "true",
				"storage_type": "iopt1", "network_type": "IPV4", "enabled_log_exports": "audit", "serverless_min_capacity": estateNotSet, "serverless_max_capacity": estateNotSet},
			links:    []string{"aws_kms_key/" + kms, "aws_" + engine + "_cluster_instance/node"},
			external: []string{"<TagList/>", `<TagList><Tag><Key>aws:cloudformation:stack-id</Key><Value>x</Value></Tag></TagList>`},
			unknown:  []string{"available", "modifying"}}
	}
	instance := func(engine string) estateCase {
		return estateCase{kind: "aws_" + engine + "_cluster_instance", id: "node", owner: "account",
			list: query("DescribeDBInstances", `<DBInstances><DBInstance><DBInstanceIdentifier>node</DBInstanceIdentifier><DBInstanceArn>arn:aws:rds`+scoped+`db:node</DBInstanceArn><DBInstanceStatus>available</DBInstanceStatus>
				<DBClusterIdentifier>graph</DBClusterIdentifier><Engine>`+engine+`</Engine><EngineVersion>5.0.0</EngineVersion><DBInstanceClass>db.r6g.large</DBInstanceClass><PromotionTier>0</PromotionTier><AutoMinorVersionUpgrade>false</AutoMinorVersionUpgrade>
				<CopyTagsToSnapshot>false</CopyTagsToSnapshot><PerformanceInsightsEnabled>true</PerformanceInsightsEnabled><PubliclyAccessible>false</PubliclyAccessible>
				<DBParameterGroups><DBParameterGroup><DBParameterGroupName>tuned</DBParameterGroupName></DBParameterGroup></DBParameterGroups><TagList/></DBInstance></DBInstances>`),
			empty:   query("DescribeDBInstances", `<DBInstances/>`)["DescribeDBInstances"],
			want:    map[string]string{"engine_version": "5.0.0", "instance_class": "db.r6g.large", "cluster_identifier": "graph", "promotion_tier": "0", "auto_minor_version_upgrade": "false"},
			links:   []string{"aws_" + engine + "_cluster/graph"},
			unknown: []string{"available", "modifying"}}
	}
	docdb, neptune, docdbNode, neptuneNode := database("docdb"), database("neptune"), instance("docdb"), instance("neptune")
	neptune.want["iam_database_authentication_enabled"], neptune.want["copy_tags_to_snapshot"] = "true", "false"
	docdbNode.want["copy_tags_to_snapshot"], docdbNode.want["performance_insights_enabled"] = "false", "true"
	neptuneNode.want["publicly_accessible"], neptuneNode.want["parameter_group"] = "false", "tuned"
	for _, node := range []*estateCase{&docdbNode, &neptuneNode} {
		node.external = []string{"db:node", "db:application-autoscaling-1", ">node<", ">application-autoscaling-1<"}
	}
	alarm := cbor.Map{"AlarmName": cbor.String("errors"), "AlarmArn": cbor.String("arn:aws:cloudwatch" + scoped + "alarm:errors"), "ActionsEnabled": cbor.Bool(true),
		"AlarmActions": cbor.List{cbor.String(topic), cbor.String("arn:aws:automate:us-east-1:ec2:stop")}, "OKActions": cbor.List{}, "InsufficientDataActions": cbor.List{}}
	metric := maps.Clone(alarm)
	maps.Copy(metric, cbor.Map{"ComparisonOperator": cbor.String("GreaterThanThreshold"), "EvaluationPeriods": cbor.Uint(3), "Period": cbor.Uint(60), "MetricName": cbor.String("5XX"), "Namespace": cbor.String("AWS/ELB"),
		"Statistic": cbor.String("Sum"), "Threshold": cbor.Float64(0.5), "AlarmDescription": cbor.String("private-response")})
	composite := maps.Clone(alarm)
	maps.Copy(composite, cbor.Map{"AlarmRule": cbor.String("private-response"), "ActionsSuppressor": cbor.String("deploys"), "ActionsSuppressorWaitPeriod": cbor.Uint(60), "ActionsSuppressorExtensionPeriod": cbor.Uint(0)})

	acl := `{"WebACL":{"Id":"` + kms + `","Name":"edge","ARN":"arn:aws:wafv2` + scoped + `SCOPE/webacl/edge/` + kms + `","DefaultAction":{"Block":{}},"Capacity":50,"ManagedByFirewallManager":false,"Rules":[{"Name":"private-response","Priority":1,"VisibilityConfig":{"SampledRequestsEnabled":true,"CloudWatchMetricsEnabled":true,"MetricName":"x"}}]}}`
	set := `{"IPSet":{"Id":"` + kms + `","Name":"offices","ARN":"arn:aws:wafv2` + scoped + `SCOPE/ipset/offices/` + kms + `","IPAddressVersion":"IPV4","Addresses":["203.0.113.0/24","198.51.100.7/32"]}}`

	return []estateCase{
		{kind: "aws_instance", id: "i-0123456789abcdef0", owner: "account", empty: `<DescribeInstancesResponse><reservationSet/></DescribeInstancesResponse>`,
			list: ec2("DescribeInstances", "reservationSet", `<ownerId>123456789012</ownerId><instancesSet><item><instanceId>i-0123456789abcdef0</instanceId><instanceState><name>running</name></instanceState><instanceType>m7g.large</instanceType>
				<ebsOptimized>true</ebsOptimized><sourceDestCheck>true</sourceDestCheck><monitoring><state>disabled</state></monitoring><placement><tenancy>default</tenancy><groupName>rack</groupName></placement>
				<hibernationOptions><configured>false</configured></hibernationOptions><cpuOptions><coreCount>2</coreCount><threadsPerCore>1</threadsPerCore></cpuOptions>
				<metadataOptions><httpEndpoint>enabled</httpEndpoint><httpTokens>required</httpTokens><httpPutResponseHopLimit>2</httpPutResponseHopLimit><instanceMetadataTags>disabled</instanceMetadataTags></metadataOptions>
				<subnetId>subnet-01234567</subnetId><dnsName>private-response</dnsName>`+tag+`</item></instancesSet>`),
			want: map[string]string{"instance_type": "m7g.large", "instance_lifecycle": estateNotSet, "tenancy": "default", "ebs_optimized": "true", "monitoring": "false", "source_dest_check": "true", "hibernation": "false",
				"cpu_core_count": "2", "cpu_threads_per_core": "1", "http_endpoint": "enabled", "http_tokens": "required", "http_put_response_hop_limit": "2", "instance_metadata_tags": "disabled"},
			links: []string{"aws_placement_group/rack", "aws_subnet/subnet-01234567"}, external: []string{"<key>team</key>", "<key>aws:autoscaling:groupName</key>"}, unknown: []string{"running", "shutting-down"}},
		{kind: "aws_ebs_volume", id: "vol-0123456789abcdef0", owner: "account", empty: `<DescribeVolumesResponse><volumeSet/></DescribeVolumesResponse>`,
			list: ec2("DescribeVolumes", "volumeSet", `<volumeId>vol-0123456789abcdef0</volumeId><ownerId>123456789012</ownerId><status>in-use</status><volumeType>gp3</volumeType><size>100</size><iops>3000</iops><throughput>125</throughput>
				<encrypted>true</encrypted><kmsKeyId>`+key+`</kmsKeyId><multiAttachEnabled>false</multiAttachEnabled><availabilityZone>us-east-1a</availabilityZone><availabilityZoneId>use1-az4</availabilityZoneId><snapshotId>snap-01234567</snapshotId>`+tag),
			want:  map[string]string{"type": "gp3", "size": "100", "iops": "3000", "throughput": "125", "encrypted": "true", "multi_attach_enabled": "false", "availability_zone_id": "use1-az4"},
			links: []string{"aws_ebs_snapshot/snap-01234567", "aws_kms_key/" + kms}, external: []string{tag, stack}, unknown: []string{"in-use", "deleting"}},
		{kind: "aws_ebs_snapshot", id: "snap-0123456789abcdef0", owner: "account", empty: `<DescribeSnapshotsResponse><snapshotSet/></DescribeSnapshotsResponse>`,
			list: ec2("DescribeSnapshots", "snapshotSet", `<snapshotId>snap-0123456789abcdef0</snapshotId><ownerId>123456789012</ownerId><status>completed</status><volumeId>vol-01234567</volumeId><volumeSize>8</volumeSize><encrypted>false</encrypted><storageTier>standard</storageTier><description>private-response</description>`+tag),
			want: map[string]string{"volume_size": "8", "encrypted": "false", "storage_tier": "standard"}, links: []string{"aws_ebs_volume/vol-01234567"}, external: []string{"<key>team</key>", "<key>aws:dlm:lifecycle-policy-id</key>"}, unknown: []string{"completed", "pending"}},
		{kind: "aws_network_interface", id: "eni-0123456789abcdef0", owner: "account", empty: `<DescribeNetworkInterfacesResponse><networkInterfaceSet/></DescribeNetworkInterfacesResponse>`,
			list: ec2("DescribeNetworkInterfaces", "networkInterfaceSet", `<networkInterfaceId>eni-0123456789abcdef0</networkInterfaceId><ownerId>123456789012</ownerId><requesterManaged>false</requesterManaged><interfaceType>interface</interfaceType><sourceDestCheck>true</sourceDestCheck>
				<privateIpAddressesSet><item><privateIpAddress>10.0.0.7</privateIpAddress></item></privateIpAddressesSet><groupSet><item><groupId>sg-01234567</groupId></item></groupSet><description>private-response</description>`+tag),
			want: map[string]string{"interface_type": "interface", "source_dest_check": "true", "private_ip_count": "1", "ipv6_address_count": "0"}, links: []string{"aws_security_group/sg-01234567"},
			external: []string{"<requesterManaged>false", "<requesterManaged>true"}},
		{kind: "aws_placement_group", id: "rack", owner: "account", empty: `<DescribePlacementGroupsResponse><placementGroupSet/></DescribePlacementGroupsResponse>`,
			list: ec2("DescribePlacementGroups", "placementGroupSet", `<groupName>rack</groupName><groupArn>arn:aws:ec2`+scoped+`placement-group/rack</groupArn><state>available</state><strategy>partition</strategy><partitionCount>3</partitionCount>`+tag),
			want: map[string]string{"strategy": "partition", "partition_count": "3", "spread_level": estateNotSet}, external: []string{"123456789012:placement", "210987654321:placement"}, unknown: []string{"available", "deleting"}},
		{kind: "aws_launch_configuration", id: "web", owner: "account", empty: query("DescribeLaunchConfigurations", "<LaunchConfigurations/>")["DescribeLaunchConfigurations"],
			list: query("DescribeLaunchConfigurations", `<LaunchConfigurations><member><LaunchConfigurationName>web</LaunchConfigurationName><LaunchConfigurationARN>arn:aws:autoscaling`+scoped+`launchConfiguration:`+kms+`:launchConfigurationName/web</LaunchConfigurationARN>
				<InstanceType>t3.micro</InstanceType><EbsOptimized>false</EbsOptimized><InstanceMonitoring><Enabled>true</Enabled></InstanceMonitoring><UserData>private-response</UserData><SecurityGroups><member>sg-01234567</member></SecurityGroups>
				<MetadataOptions><HttpTokens>required</HttpTokens><HttpEndpoint>enabled</HttpEndpoint><HttpPutResponseHopLimit>1</HttpPutResponseHopLimit></MetadataOptions></member></LaunchConfigurations>`),
			want:  map[string]string{"instance_type": "t3.micro", "ebs_optimized": "false", "associate_public_ip_address": estateNotSet, "enable_monitoring": "true", "placement_tenancy": estateNotSet, "spot_price": estateNotSet, "http_endpoint": "enabled", "http_tokens": "required", "http_put_response_hop_limit": "1"},
			links: []string{"aws_security_group/sg-01234567"}},
		docdb, neptune, docdbNode, neptuneNode,
		{kind: "aws_redshift_cluster", id: "warehouse", owner: "account", empty: query("DescribeClusters", "<Clusters/>")["DescribeClusters"],
			list: query("DescribeClusters", `<Clusters><Cluster><ClusterIdentifier>warehouse</ClusterIdentifier><ClusterNamespaceArn>arn:aws:redshift`+scoped+`namespace:`+kms+`</ClusterNamespaceArn><ClusterStatus>available</ClusterStatus><NodeType>ra3.xlplus</NodeType><NumberOfNodes>2</NumberOfNodes>
				<Encrypted>true</Encrypted><KmsKeyId>`+key+`</KmsKeyId><PubliclyAccessible>false</PubliclyAccessible><EnhancedVpcRouting>true</EnhancedVpcRouting><AllowVersionUpgrade>true</AllowVersionUpgrade><ClusterVersion>1.0</ClusterVersion><MultiAZ>Disabled</MultiAZ>
				<ClusterParameterGroups><ClusterParameterGroup><ParameterGroupName>tuned</ParameterGroupName></ClusterParameterGroup></ClusterParameterGroups><Endpoint><Port>5439</Port><Address>private-response</Address></Endpoint>
				<AutomatedSnapshotRetentionPeriod>1</AutomatedSnapshotRetentionPeriod><ManualSnapshotRetentionPeriod>-1</ManualSnapshotRetentionPeriod><MaintenanceTrackName>current</MaintenanceTrackName><MasterUsername>private-response</MasterUsername><Tags/></Cluster></Clusters>`),
			want: map[string]string{"node_type": "ra3.xlplus", "number_of_nodes": "2", "encrypted": "true", "publicly_accessible": "false", "enhanced_vpc_routing": "true", "allow_version_upgrade": "true", "cluster_version": "1.0", "parameter_group": "tuned", "port": "5439",
				"multi_az": "Disabled", "automated_snapshot_retention_period": "1", "manual_snapshot_retention_period": "-1", "maintenance_track_name": "current"},
			links: []string{"aws_kms_key/" + kms}, external: []string{"<Tags/>", `<Tags><Tag><Key>aws:cloudformation:stack-id</Key><Value>x</Value></Tag></Tags>`}, unknown: []string{">available<", ">resizing<"}},
		{kind: "aws_elb", id: "legacy", owner: "account", empty: query("DescribeLoadBalancers", "<LoadBalancerDescriptions/>")["DescribeLoadBalancers"],
			list: query("DescribeLoadBalancers", `<LoadBalancerDescriptions><member><LoadBalancerName>legacy</LoadBalancerName><Scheme>internal</Scheme><DNSName>private-response</DNSName><ListenerDescriptions><member/><member/></ListenerDescriptions>
				<HealthCheck><Target>HTTP:80/private-response</Target><Interval>30</Interval><Timeout>5</Timeout><HealthyThreshold>10</HealthyThreshold><UnhealthyThreshold>2</UnhealthyThreshold></HealthCheck><Subnets><member>subnet-01234567</member></Subnets></member></LoadBalancerDescriptions>`),
			want: map[string]string{"internal": "true", "listener_count": "2", "healthy_threshold": "10", "unhealthy_threshold": "2", "health_check_interval": "30", "health_check_timeout": "5"}, links: []string{"aws_subnet/subnet-01234567"}},
		{kind: "aws_cloudwatch_metric_alarm", id: "errors", owner: "account", cbor: cbor.Map{"MetricAlarms": cbor.List{metric}, "CompositeAlarms": cbor.List{}},
			want: map[string]string{"comparison_operator": "GreaterThanThreshold", "evaluation_periods": "3", "datapoints_to_alarm": estateNotSet, "metric_name": "5XX", "namespace": "AWS/ELB", "period": "60", "statistic": "Sum", "extended_statistic": estateNotSet, "threshold": "0.5",
				"treat_missing_data": estateNotSet, "unit": estateNotSet, "metric_query_count": "0", "actions_enabled": "true", "alarm_action_count": "2", "ok_action_count": "0", "insufficient_data_action_count": "0"}, links: []string{"aws_sns_topic/" + topic}},
		{kind: "aws_cloudwatch_composite_alarm", id: "errors", owner: "account", cbor: cbor.Map{"CompositeAlarms": cbor.List{composite}, "MetricAlarms": cbor.List{}},
			want:  map[string]string{"actions_enabled": "true", "alarm_action_count": "2", "ok_action_count": "0", "insufficient_data_action_count": "0", "suppressor_wait_period": "60", "suppressor_extension_period": "0"},
			links: []string{"aws_sns_topic/" + topic}},
		{kind: "aws_cloudtrail", id: trail, owner: "account", empty: `{"trailList":[]}`,
			list: map[string]string{"DescribeTrails": `{"trailList":[{"Name":"audit","TrailARN":"` + trail + `","HomeRegion":"us-east-1","IsMultiRegionTrail":true,"IsOrganizationTrail":false,"IncludeGlobalServiceEvents":true,"LogFileValidationEnabled":true,"KmsKeyId":"` + key + `","S3BucketName":"private-response"}]}`},
			want: map[string]string{"is_multi_region_trail": "true", "is_organization_trail": "false", "include_global_service_events": "true", "enable_log_file_validation": "true", "cloudwatch_logs_configured": "false"}, links: []string{"aws_kms_key/" + kms}},
		{kind: "aws_kinesis_stream", id: stream, owner: "account", empty: `{"StreamNames":[],"HasMoreStreams":false}`,
			list: map[string]string{"ListStreams": `{"StreamNames":["orders"],"HasMoreStreams":false}`, "DescribeStreamSummary": `{"StreamDescriptionSummary":{"StreamName":"orders","StreamARN":"` + stream + `","StreamStatus":"ACTIVE","OpenShardCount":4,"RetentionPeriodHours":24,"EnhancedMonitoring":[],"StreamCreationTimestamp":1700000000,"EncryptionType":"NONE","MaxRecordSizeInKiB":1024,"StreamModeDetails":{"StreamMode":"PROVISIONED"}}}`},
			want: map[string]string{"shard_count": "4", "retention_period": "24", "encryption_type": "NONE", "stream_mode": "PROVISIONED", "max_record_size_in_kib": "1024"}, unknown: []string{"ACTIVE", "CREATING"}},
		{kind: "aws_sfn_state_machine", id: "arn:aws:states" + scoped + "stateMachine:orders", owner: "account", empty: `{"stateMachines":[]}`,
			list: map[string]string{"ListStateMachines": `{"stateMachines":[{"stateMachineArn":"arn:aws:states` + scoped + `stateMachine:orders","name":"orders","type":"STANDARD","creationDate":1700000000}]}`}, want: map[string]string{"type": "STANDARD"}},
		{kind: "aws_api_gateway_rest_api", id: "abcdef1234", owner: "account", empty: `{"item":[]}`, unknown: []string{"AVAILABLE", "FAILED"}, list: map[string]string{"/restapis": `{"item":[{"id":"abcdef1234","name":"orders","apiStatus":"AVAILABLE","apiKeySource":"HEADER","disableExecuteApiEndpoint":false,"endpointConfiguration":{"types":["PRIVATE"],"ipAddressType":"dualstack","vpcEndpointIds":["vpce-01234567"]},"policy":"private-response","tags":{}}]}`},
			want:  map[string]string{"api_key_source": "HEADER", "endpoint_types": "PRIVATE", "ip_address_type": "dualstack", "disable_execute_api_endpoint": "false", "minimum_compression_size": estateNotSet, "binary_media_type_count": "0"},
			links: []string{"aws_vpc_endpoint/vpce-01234567"}, external: []string{`"tags":{}`, `"tags":{"aws:cloudformation:stack-id":"x"}`}},
		{kind: "aws_apigatewayv2_api", id: "abcdef1234", owner: "account", empty: `{"items":[]}`, list: map[string]string{"/v2/apis": `{"items":[{"apiId":"abcdef1234","name":"orders","protocolType":"HTTP","ipAddressType":"ipv4","routeSelectionExpression":"$request.method","apiKeySelectionExpression":"$request.header.x-api-key","disableExecuteApiEndpoint":true,"corsConfiguration":{"allowOrigins":["https://private-response"]}}]}`},
			want:     map[string]string{"protocol_type": "HTTP", "ip_address_type": "ipv4", "disable_execute_api_endpoint": "true", "route_selection_expression": "$request.method", "api_key_selection_expression": "$request.header.x-api-key", "cors_configured": "true"},
			external: []string{`"name":"orders"`, `"name":"orders","apiGatewayManaged":true`}},
		{kind: "aws_wafv2_web_acl", id: kms, owner: "account", empty: `{"WebACLs":[]}`, list: map[string]string{"ListWebACLs": `{"WebACLs":[{"Id":"` + kms + `","Name":"edge"}]}`, "GetWebACL": acl},
			want: map[string]string{"scope": "REGIONAL", "default_action": "block", "rule_count": "1", "capacity": "50"}, external: []string{`"ManagedByFirewallManager":false`, `"ManagedByFirewallManager":true`}},
		{kind: "aws_wafv2_ip_set", id: kms, owner: "account", empty: `{"IPSets":[]}`, list: map[string]string{"ListIPSets": `{"IPSets":[{"Id":"` + kms + `","Name":"offices"}]}`, "GetIPSet": set},
			want: map[string]string{"scope": "REGIONAL", "ip_address_version": "IPV4", "address_count": "2"}, external: []string{"offices", "FMManagedOffices"}},
		{kind: "aws_iam_account_password_policy", id: "iam-account-password-policy", owner: "account",
			list: query("GetAccountPasswordPolicy", `<PasswordPolicy><MinimumPasswordLength>14</MinimumPasswordLength><AllowUsersToChangePassword>true</AllowUsersToChangePassword><RequireLowercaseCharacters>true</RequireLowercaseCharacters><RequireUppercaseCharacters>true</RequireUppercaseCharacters><RequireNumbers>false</RequireNumbers><RequireSymbols>false</RequireSymbols><HardExpiry>false</HardExpiry></PasswordPolicy>`),
			want: map[string]string{"minimum_password_length": "14", "max_password_age": estateNotSet, "password_reuse_prevention": estateNotSet, "hard_expiry": "false", "allow_users_to_change_password": "true", "require_lowercase_characters": "true", "require_uppercase_characters": "true", "require_numbers": "false", "require_symbols": "false"}},
	}
}

// scan serves the bodies, or one body for the first request of every page set.
func (tc estateCase) scan(t *testing.T, edits []string, first string) inventory.Collection {
	t.Helper()
	spec, _ := inventory.Lookup(tc.kind)
	cfg := inventoryConfig(func(r *http.Request) (*http.Response, error) {
		if strings.HasPrefix(r.URL.Host, "sts.") {
			return discoveryXML(200, inventoryIdentity)
		}
		if tc.cbor != nil {
			if first != "" {
				return routingCBOR(cbor.Map{})
			}
			return routingCBOR(tc.cbor)
		}
		name, scope := strings.TrimSuffix(r.URL.Path, "/"), "REGIONAL"
		if r.Method == http.MethodPost {
			body, err := io.ReadAll(r.Body)
			if err != nil {
				t.Fatal(err)
			}
			if _, operation, ok := strings.Cut(r.Header.Get("X-Amz-Target"), "."); ok {
				var in struct{ Scope string }
				if err := json.Unmarshal(body, &in); err != nil {
					t.Fatal(err)
				}
				name, scope = operation, in.Scope
			} else {
				_, rest, _ := strings.Cut(string(body), "Action=")
				name, _, _ = strings.Cut(rest, "&")
				// EC2 hides managed resources from these lists by default.
				hidden := name == "DescribeInstances" || name == "DescribeVolumes" || name == "DescribeNetworkInterfaces"
				if hidden && !strings.Contains(string(body), "IncludeManagedResources=true") {
					t.Fatalf("%s does not ask for managed resources", name)
				}
			}
		}
		if first != "" {
			return discoveryXML(200, first)
		}
		// CloudFront objects have their own ID in a real account.
		if scope == "CLOUDFRONT" {
			return discoveryXML(200, tc.empty)
		}
		body, ok := tc.list[name]
		if !ok {
			t.Fatalf("unexpected request %s", name)
		}
		return discoveryXML(200, strings.NewReplacer(append([]string{"SCOPE", "regional"}, edits...)...).Replace(body))
	})
	region := cfg.Region
	if spec.Global {
		region = "global"
	}
	s, err := scanInventoryVersion(t.Context(), cfg, region, []string{tc.kind}, inventory.Version, nil)
	if err != nil {
		t.Fatal(err)
	}
	if raw, err := json.Marshal(s); err != nil || strings.Contains(string(raw), "private-response") {
		t.Fatalf("exported private data: %s, %v", raw, err)
	}
	return s.Collections[0]
}

func TestInventoryEstate(t *testing.T) {
	for _, tc := range estateCases() {
		t.Run(tc.kind, func(t *testing.T) {
			spec, _ := inventory.Lookup(tc.kind)
			c := tc.scan(t, nil, "")
			if c.Status != inventory.Complete || len(c.Resources) != 1 {
				t.Fatalf("%+v", c)
			}
			r := c.Resources[0]
			if r.ID != tc.id || !spec.StateID.MatchString(r.ID) || r.Ownership != tc.owner || !maps.Equal(r.Config, tc.want) {
				t.Fatalf("got %+v, want %v", r, tc.want)
			}
			if got := slices.Sorted(maps.Keys(r.Config)); !slices.Equal(got, slices.Sorted(slices.Values(spec.Fields))) {
				t.Fatalf("fields %v do not cover %v", got, spec.Fields)
			}
			links := make([]string, len(r.Links))
			for i, link := range r.Links {
				links[i] = link.Type + "/" + link.ID
			}
			slices.Sort(links)
			if !slices.Equal(slices.Compact(links), slices.Sorted(slices.Values(tc.links))) {
				t.Fatalf("links %v, want %v", links, tc.links)
			}
			for ownership, edits := range map[string][]string{"external": tc.external, "unknown": tc.unknown} {
				if edits == nil {
					continue
				}
				if c := tc.scan(t, edits, ""); c.Status != inventory.Complete || len(c.Resources) != 1 || c.Resources[0].Ownership != ownership {
					t.Fatalf("not %s: %+v", ownership, c)
				}
			}
			if tc.empty != "" {
				if c := tc.scan(t, nil, tc.empty); c.Status != inventory.Complete || len(c.Resources) != 0 {
					t.Fatalf("empty list: %+v", c)
				}
				// A response of another shape is not proof that there are none.
				if c := tc.scan(t, nil, map[bool]string{true: "{}", false: "<Response/>"}[tc.empty[0] == '{']); c.Status == inventory.Complete {
					t.Fatalf("a missing list proved absence: %+v", c)
				}
			}
		})
	}
}

// Services create these objects, or report them in another account's name.
func TestInventoryEstateManaged(t *testing.T) {
	const topic, policy = "arn:aws:sns:us-east-1:123456789012:alerts", "arn:aws:autoscaling:us-east-1:123456789012:scalingPolicy:1:resource/dynamodb/table/x:policyName/reads"
	alarm := cbor.Map{"AlarmName": cbor.String("TargetTracking-table/x"), "AlarmArn": cbor.String("arn:aws:cloudwatch:us-east-1:123456789012:alarm:TargetTracking-table/x"),
		"AlarmDescription": cbor.String(targetTrackingAlarmDescription + " " + policy), "AlarmActions": cbor.List{cbor.String(policy)}}
	c := estateCase{kind: "aws_cloudwatch_metric_alarm", cbor: cbor.Map{"MetricAlarms": cbor.List{alarm}}}.scan(t, nil, "")
	if len(c.Resources) != 1 || c.Resources[0].Ownership != "external" || c.Resources[0].Config["threshold"] != "" {
		t.Fatalf("scaling policy alarm: %+v", c)
	}
	// Customers can use the prefix too, and no policy creates composite alarms.
	alarm["AlarmDescription"], alarm["AlarmActions"] = cbor.String(""), cbor.List{cbor.String(topic)}
	for kind, body := range map[string]cbor.Map{"aws_cloudwatch_metric_alarm": {"MetricAlarms": cbor.List{alarm}}, "aws_cloudwatch_composite_alarm": {"CompositeAlarms": cbor.List{alarm}}} {
		if c := (estateCase{kind: kind, cbor: body}).scan(t, nil, ""); len(c.Resources) != 1 || c.Resources[0].Ownership != "account" || len(c.Resources[0].Links) != 1 {
			t.Fatalf("customer alarm: %+v", c)
		}
	}
	for _, tc := range estateCases() {
		switch tc.kind {
		case "aws_cloudtrail":
			c := tc.scan(t, []string{":123456789012:trail/audit", ":210987654321:trail/audit"}, "")
			if len(c.Resources) != 1 || c.Resources[0].Ownership != "external" || c.Resources[0].OwnerAccount != "210987654321" {
				t.Fatalf("organization trail: %+v", c)
			}
		case "aws_instance":
			if c := tc.scan(t, []string{"running", "terminated"}, ""); c.Status != inventory.Complete || len(c.Resources) != 0 {
				t.Fatalf("terminated instance: %+v", c)
			}
			if c := tc.scan(t, nil, `<DescribeInstancesResponse><reservationSet><item><ownerId>123456789012</ownerId></item></reservationSet></DescribeInstancesResponse>`); c.Status == inventory.Complete {
				t.Fatalf("a reservation without its instances proved absence: %+v", c)
			}
		case "aws_kinesis_stream":
			if c := tc.scan(t, []string{"PROVISIONED", "ON_DEMAND"}, ""); c.Resources[0].Config["shard_count"] != estateNotSet {
				t.Fatalf("Kinesis chose the shards: %+v", c)
			}
		case "aws_ebs_volume":
			if c := tc.scan(t, []string{"gp3", "gp2"}, ""); c.Resources[0].Config["iops"] != estateNotSet {
				t.Fatalf("EC2 derived the IOPS: %+v", c)
			}
		}
	}
}

func TestInventoryDefaultPasswordPolicy(t *testing.T) {
	cfg := inventoryConfig(func(r *http.Request) (*http.Response, error) {
		if strings.HasPrefix(r.URL.Host, "sts.") {
			return discoveryXML(200, inventoryIdentity)
		}
		return discoveryXML(404, `<ErrorResponse><Error><Code>NoSuchEntity</Code></Error></ErrorResponse>`)
	})
	s, err := scanInventoryVersion(t.Context(), cfg, "global", []string{"aws_iam_account_password_policy"}, inventory.Version, nil)
	if err != nil || s.Collections[0].Status != inventory.Complete || len(s.Collections[0].Resources) != 0 {
		t.Fatalf("%+v, %v", s, err)
	}
}
