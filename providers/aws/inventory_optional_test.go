// SPDX-License-Identifier: Apache-2.0

//go:build !tfm_select || !tfm_aws || !tfm_aws_core

package aws

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/internal/inventory"
)

// An optional setting is NotSet only when the response rules a value out. The
// contrasting response leaves it unrecorded, as older snapshots did.
func TestInventoryOptionalFields(t *testing.T) {
	const account = "123456789012"
	const regional = ":us-east-1:" + account + ":"
	const secret = `{"SecretList":[{"Name":"app","ARN":"arn:aws:secretsmanager` + regional + `secret:app-Ab12Cd"`
	const repository = `{"repositories":[{"registryId":"` + account + `","repositoryName":"app","repositoryArn":"arn:aws:ecr` + regional + `repository/app"`
	const principal = "arn:aws:iam::222222222222:role/node"
	one := func(op, body string) map[string]string { return map[string]string{op: body} }
	key := func(fields string) map[string]string {
		return map[string]string{
			"ListKeys":    `{"Keys":[{"KeyId":"` + identityKeyID + `","KeyArn":"arn:aws:kms` + regional + `key/` + identityKeyID + `"}]}`,
			"DescribeKey": `{"KeyMetadata":{"KeyId":"` + identityKeyID + `","Arn":"arn:aws:kms` + regional + `key/` + identityKeyID + `","AWSAccountId":"` + account + `","KeyManager":"CUSTOMER"` + fields + `}}`,
		}
	}
	table := func(fields string) map[string]string {
		return map[string]string{
			"ListTables":    `{"TableNames":["app"]}`,
			"DescribeTable": `{"Table":{"TableName":"app","TableStatus":"ACTIVE","TableArn":"arn:aws:dynamodb` + regional + `table/app"` + fields + `}}`,
		}
	}
	domain := func(fields string) map[string]string {
		return map[string]string{
			"/2021-01-01/domain":                `{"DomainNames":[{"DomainName":"app"}]}`,
			"/2021-01-01/opensearch/domain/app": `{"DomainStatus":{"DomainName":"app","ARN":"arn:aws:es` + regional + `domain/app","EngineVersion":"OpenSearch_2.13","ClusterConfig":{` + fields + `}}}`,
		}
	}
	rule := func(peer string) map[string]string {
		return map[string]string{"DescribeSecurityGroupRules": `<securityGroupRuleSet><item><securityGroupRuleId>sgr-12345678</securityGroupRuleId><groupId>sg-12345678</groupId><groupOwnerId>` + account + `</groupOwnerId><isEgress>false</isEgress><ipProtocol>tcp</ipProtocol>` + peer + `</item></securityGroupRuleSet>`}
	}
	attachment := func(owner, association string) map[string]string {
		return map[string]string{"DescribeTransitGatewayAttachments": `<transitGatewayAttachments><item><transitGatewayAttachmentId>tgw-attach-12345678</transitGatewayAttachmentId><state>available</state><resourceType>vpc</resourceType><resourceId>vpc-12345678</resourceId><resourceOwnerId>` + account + `</resourceOwnerId><transitGatewayId>tgw-12345678</transitGatewayId><transitGatewayOwnerId>` + owner + `</transitGatewayOwnerId>` + association + `</item></transitGatewayAttachments>`}
	}
	record := func(fields string) map[string]string {
		return map[string]string{
			"/2013-04-01/hostedzone":            `<ListHostedZonesResponse><HostedZones><HostedZone><Id>Z123</Id><Name>example.org.</Name></HostedZone></HostedZones><IsTruncated>false</IsTruncated></ListHostedZonesResponse>`,
			"/2013-04-01/hostedzone/Z123/rrset": `<ListResourceRecordSetsResponse><ResourceRecordSets><ResourceRecordSet><Name>www.example.org.</Name><Type>A</Type>` + fields + `</ResourceRecordSet></ResourceRecordSets><IsTruncated>false</IsTruncated></ListResourceRecordSetsResponse>`,
		}
	}
	flowLog := func(fields string) map[string]string {
		return map[string]string{"DescribeFlowLogs": `<flowLogSet><item><flowLogId>fl-12345678</flowLogId>` + fields + `</item></flowLogSet>`}
	}
	service := func(kind, principal string) map[string]string {
		return map[string]string{
			"DescribeVpcEndpointServiceConfigurations": `<serviceConfigurationSet><item><serviceId>vpce-svc-12345678</serviceId><serviceState>Available</serviceState></item></serviceConfigurationSet>`,
			"DescribeVpcEndpointServicePermissions":    `<allowedPrincipals><item><principalType>` + kind + `</principalType><principal>` + principal + `</principal></item></allowedPrincipals>`,
		}
	}
	policy := func(scope string) map[string]string {
		return map[string]string{
			"/clusters":                    `{"clusters":["dev"]}`,
			"/clusters/dev/access-entries": `{"accessEntries":["` + principal + `"]}`,
			"/clusters/dev/access-entries/" + principal + "/access-policies": `{"associatedAccessPolicies":[{"policyArn":"arn:aws:eks::aws:cluster-access-policy/AmazonEKSViewPolicy","accessScope":` + scope + `}]}`,
		}
	}
	const cacheGroup = `<DescribeReplicationGroupsResponse><DescribeReplicationGroupsResult><ReplicationGroups><ReplicationGroup><ReplicationGroupId>app</ReplicationGroupId><ARN>arn:aws:elasticache` + regional + `replicationgroup:app</ARN>`
	const cacheEnd = `</ReplicationGroup></ReplicationGroups></DescribeReplicationGroupsResult></DescribeReplicationGroupsResponse>`

	for _, tc := range []struct {
		name, kind string
		responses  map[string]string
		want       map[string]string // An empty value means the key must be absent.
	}{
		{"regional key", "aws_kms_key", key(`,"MultiRegion":false`), map[string]string{"multi_region_key_type": inventory.NotSet}},
		{"key without region evidence", "aws_kms_key", key(``), map[string]string{"multi_region_key_type": ""}},
		{"multi-region key without configuration", "aws_kms_key", key(`,"MultiRegion":true`), map[string]string{"multi_region_key_type": ""}},
		{"queue without redrive", "aws_sqs_queue", map[string]string{"ListQueues": `{"QueueUrls":["https://sqs.us-east-1.amazonaws.com/` + account + `/app"]}`, "GetQueueAttributes": `{"Attributes":{"QueueArn":"arn:aws:sqs` + regional + `app"}}`}, map[string]string{"max_receive_count": inventory.NotSet}},
		{"plain secret", "aws_secretsmanager_secret", one("ListSecrets", secret+`}]}`), map[string]string{"rotation_enabled": inventory.NotSet, "kms_key_id": inventory.NotSet}},
		{"secret with rotation rules only", "aws_secretsmanager_secret", one("ListSecrets", secret+`,"RotationRules":{"AutomaticallyAfterDays":30}}]}`), map[string]string{"rotation_enabled": ""}},
		{"plain parameter", "aws_ssm_parameter", one("DescribeParameters", `{"Parameters":[{"Name":"app","Type":"String"}]}`), map[string]string{"key_id": inventory.NotSet}},
		{"secure parameter without key", "aws_ssm_parameter", one("DescribeParameters", `{"Parameters":[{"Name":"app","Type":"SecureString"}]}`), map[string]string{"key_id": ""}},
		{"managed encryption", "aws_ecr_repository", one("DescribeRepositories", repository+`,"encryptionConfiguration":{"encryptionType":"AES256"}}]}`), map[string]string{"kms_key": inventory.NotSet}},
		{"unknown encryption", "aws_ecr_repository", one("DescribeRepositories", repository+`}]}`), map[string]string{"kms_key": "", "encryption_type": ""}},
		{"log group", "aws_cloudwatch_log_group", one("DescribeLogGroups", `{"logGroups":[{"logGroupName":"app","arn":"arn:aws:logs`+regional+`log-group:app:*"}]}`), map[string]string{"retention_in_days": inventory.NotSet, "kms_key_id": inventory.NotSet, "deletion_protection_enabled": ""}},
		{"unlocked vault", "aws_backup_vault", one("/backup-vaults", `{"BackupVaultList":[{"BackupVaultName":"app","BackupVaultArn":"arn:aws:backup`+regional+`backup-vault:app","VaultType":"BACKUP_VAULT"}]}`), map[string]string{"min_retention_days": inventory.NotSet, "max_retention_days": inventory.NotSet, "locked": "", "kms_key_arn": ""}},
		{"gateway flow log", "aws_flow_log", flowLog(`<resourceId>tgw-12345678</resourceId><logDestinationType>cloud-watch-logs</logDestinationType><logGroupName>app</logGroupName>`), map[string]string{"traffic_type": inventory.NotSet, "destination_bucket": inventory.NotSet}},
		{"network flow log", "aws_flow_log", flowLog(`<resourceId>vpc-12345678</resourceId><logGroupName>app</logGroupName>`), map[string]string{"traffic_type": "", "destination_bucket": ""}},
		{"cluster-wide policy", "aws_eks_access_policy_association", policy(`{"type":"cluster"}`), map[string]string{"namespaces": inventory.NotSet}},
		{"single group", "aws_elasticache_replication_group", one("DescribeReplicationGroups", cacheGroup+cacheEnd), map[string]string{"global_role": inventory.NotSet, "node_type": ""}},
		{"global group without role", "aws_elasticache_replication_group", one("DescribeReplicationGroups", cacheGroup+`<GlobalReplicationGroupInfo><GlobalReplicationGroupId>global</GlobalReplicationGroupId></GlobalReplicationGroupInfo>`+cacheEnd), map[string]string{"global_role": ""}},
		{"single-zone domain", "aws_opensearch_domain", domain(`"DedicatedMasterEnabled":false,"ZoneAwarenessEnabled":false`), map[string]string{"dedicated_master_count": inventory.NotSet, "availability_zone_count": inventory.NotSet}},
		{"domain without counts", "aws_opensearch_domain", domain(`"DedicatedMasterEnabled":true`), map[string]string{"dedicated_master_count": "", "availability_zone_count": ""}},
		{"provisioned table", "aws_dynamodb_table", table(`,"ProvisionedThroughput":{"ReadCapacityUnits":5,"WriteCapacityUnits":5}`), map[string]string{"billing_mode": "PROVISIONED"}},
		{"table without capacity", "aws_dynamodb_table", table(`,"ProvisionedThroughput":{"ReadCapacityUnits":0,"WriteCapacityUnits":0}`), map[string]string{"billing_mode": ""}},
		{"group rule", "aws_vpc_security_group_ingress_rule", rule(`<referencedGroupInfo><groupId>sg-22222222</groupId></referencedGroupInfo>`), map[string]string{"cidr_ipv4": inventory.NotSet, "cidr_ipv6": inventory.NotSet, "peering_status": inventory.NotSet}},
		{"address rule", "aws_vpc_security_group_ingress_rule", rule(`<cidrIpv4>10.0.0.0/8</cidrIpv4>`), map[string]string{"cidr_ipv4": "10.0.0.0/8", "cidr_ipv6": inventory.NotSet, "peering_status": inventory.NotSet}},
		{"peered rule without status", "aws_vpc_security_group_ingress_rule", rule(`<referencedGroupInfo><groupId>sg-22222222</groupId><vpcPeeringConnectionId>pcx-12345678</vpcPeeringConnectionId></referencedGroupInfo>`), map[string]string{"cidr_ipv4": inventory.NotSet, "peering_status": ""}},
		{"rule without a peer", "aws_vpc_security_group_ingress_rule", rule(``), map[string]string{"cidr_ipv4": "", "cidr_ipv6": "", "peering_status": ""}},
		{"local attachment", "aws_ec2_transit_gateway_vpc_attachment", attachment(account, ``), map[string]string{"association_state": inventory.NotSet}},
		{"shared attachment", "aws_ec2_transit_gateway_vpc_attachment", attachment("222222222222", ``), map[string]string{"association_state": ""}},
		{"alias record", "aws_route53_record", record(`<AliasTarget><DNSName>private-response</DNSName></AliasTarget>`), map[string]string{"ttl": inventory.NotSet}},
		{"record without TTL", "aws_route53_record", record(``), map[string]string{"ttl": ""}},
		{"service principal", "aws_vpc_endpoint_service_allowed_principal", service("Service", "private-response.amazonaws.com"), map[string]string{"principal_account": inventory.NotSet}},
		{"unreadable account principal", "aws_vpc_endpoint_service_allowed_principal", service("Account", "private-response"), map[string]string{"principal_account": ""}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			scan := dataScan
			if strings.HasPrefix(tc.kind, "aws_route53_") {
				scan = scanNetworkFixture
			}
			c := scan(t, tc.kind, func(r *http.Request) (*http.Response, error) {
				return inventoryResponse(t, tc.responses, r)
			})
			if c.Status != inventory.Complete || len(c.Resources) != 1 {
				t.Fatal(c)
			}
			checkOptional(t, c.Resources[0], tc.want)
		})
	}
}

// inventoryResponse answers by operation name, or by path for REST services.
// EC2 bodies can omit the outer response element.
func inventoryResponse(t *testing.T, responses map[string]string, r *http.Request) (*http.Response, error) {
	t.Helper()
	op := arnLastSegment(r.Header.Get("X-Amz-Target"), ".")
	if op == "" && r.Method == http.MethodPost {
		op = r.FormValue("Action")
	}
	if op == "" {
		op = strings.TrimSuffix(r.URL.Path, "/")
	}
	body, ok := responses[op]
	if !ok {
		t.Fatalf("unexpected read %q", op)
	}
	if strings.HasPrefix(op, "Describe") && strings.HasPrefix(body, "<") && !strings.HasPrefix(body, "<Describe") {
		body = "<" + op + "Response>" + body + "</" + op + "Response>"
	}
	if strings.HasPrefix(body, "{") {
		return sqsDiscoveryResponse(200, body)
	}
	return discoveryXML(200, body)
}

func checkOptional(t *testing.T, r inventory.Resource, want map[string]string) {
	t.Helper()
	for field, value := range want {
		if got, ok := r.Config[field]; ok != (value != "") || got != value {
			t.Errorf("%s: want %q, got %q (recorded: %t)", field, value, got, ok)
		}
	}
}

func TestInventoryOptionalInstanceProfileRole(t *testing.T) {
	c := identityFixture(t, "aws_iam_instance_profile", func(*http.Request) (*http.Response, error) {
		return iamDiscoveryResponse("ListInstanceProfiles", `<InstanceProfiles><member><InstanceProfileName>app</InstanceProfileName><Arn>arn:aws:iam::123456789012:instance-profile/app</Arn><Path>/</Path><Roles/></member></InstanceProfiles>`)
	})
	if c.Status != inventory.Complete || len(c.Resources) != 1 || len(c.Resources[0].Links) != 0 {
		t.Fatal(c)
	}
	checkOptional(t, c.Resources[0], map[string]string{"role": inventory.NotSet})
}

func TestInventoryOptionalLoadBalancing(t *testing.T) {
	lambda := strings.NewReplacer("<TargetType>ip<", "<TargetType>lambda<", "<Protocol>HTTP</Protocol><Port>80</Port>", "").Replace(testELBGroups)
	network := strings.NewReplacer("app/", "net/", "<Type>application<", "<Type>network<").Replace(testELBLBs)
	grouped := strings.Replace(network, "<VpcId>", "<SecurityGroups><member>sg-12345678</member></SecurityGroups><VpcId>", 1)
	for _, tc := range []struct {
		name, kind, balancers, listeners, groups, id string
		want                                         map[string]string
	}{
		{"application", "aws_lb", testELBLBs, "", "", testELB, map[string]string{"private_link_inbound_rules": inventory.NotSet}},
		{"network", "aws_lb", network, "", "", "", map[string]string{"private_link_inbound_rules": inventory.NotSet}},
		{"network with groups", "aws_lb", grouped, "", "", "", map[string]string{"private_link_inbound_rules": ""}},
		{"plain listener", "aws_lb_listener", testELBLBs, strings.Replace(testELBListeners, ">HTTPS<", ">HTTP<", 1), "", "", map[string]string{"ssl_policy": inventory.NotSet}},
		{"secure listener without policy", "aws_lb_listener", testELBLBs, testELBListeners, "", "", map[string]string{"ssl_policy": ""}},
		{"function group", "aws_lb_target_group", "", "", lambda, "", map[string]string{"protocol": inventory.NotSet, "port": inventory.NotSet, "protocol_version": inventory.NotSet}},
		{"stream group", "aws_lb_target_group", "", "", strings.Replace(testELBGroups, ">HTTP<", ">TCP<", 1), "", map[string]string{"protocol": "TCP", "port": "80", "protocol_version": inventory.NotSet}},
		{"web group without version", "aws_lb_target_group", "", "", testELBGroups, "", map[string]string{"protocol_version": ""}},
		{"function target", "aws_lb_target_group_attachment", "", "", lambda, testELBGroup + ",function", map[string]string{"port": inventory.NotSet, "availability_zone": inventory.NotSet}},
		{"address target", "aws_lb_target_group_attachment", "", "", testELBGroups, testELBGroup + ",function", map[string]string{"port": "", "availability_zone": ""}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := scanTestELB(t, tc.kind, func(action string, v url.Values) string {
				return map[string]string{
					"DescribeLoadBalancers": tc.balancers, "DescribeListeners": tc.listeners, "DescribeTargetGroups": tc.groups,
					"DescribeTags":         testELBTags(v.Get("ResourceArns.member.1"), ""),
					"DescribeTargetHealth": `<TargetHealthDescriptions><member><Target><Id>function</Id></Target></member></TargetHealthDescriptions>`,
				}[action]
			})
			if c.Status != inventory.Complete || len(c.Resources) != 1 || tc.id != "" && c.Resources[0].ID != tc.id {
				t.Fatal(c)
			}
			checkOptional(t, c.Resources[0], tc.want)
		})
	}
}
