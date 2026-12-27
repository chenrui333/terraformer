// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	bedrockagenttypes "github.com/aws/aws-sdk-go-v2/service/bedrockagent/types"
	"github.com/aws/aws-sdk-go-v2/service/cloudfront"
	"github.com/aws/aws-sdk-go-v2/service/cloudtrail"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatchevents"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/ecs"
	"github.com/aws/aws-sdk-go-v2/service/elasticache"
	kendratypes "github.com/aws/aws-sdk-go-v2/service/kendra/types"
	lexv2types "github.com/aws/aws-sdk-go-v2/service/lexmodelsv2/types"
	"github.com/aws/aws-sdk-go-v2/service/rds"
	"github.com/aws/aws-sdk-go-v2/service/route53resolver"
	sagemakertypes "github.com/aws/aws-sdk-go-v2/service/sagemaker/types"
	"github.com/aws/aws-sdk-go-v2/service/scheduler"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

// Discovery decides in several places that an object stays out. Each object
// must still count once, or a report claims more than there is.
func TestObjectsCountOnce(t *testing.T) {
	const cluster = "arn:aws:ecs:us-east-1:123456789012:cluster/team"
	type scan struct {
		service AWSService
		cfg     aws.Config
		skips   *importreport.Skips
	}
	for _, tc := range []struct {
		kind    string
		objects int
		answers map[string]string // by operation, or by path for REST services
		load    func(scan) error
	}{
		{"aws_rds_cluster", 1, map[string]string{"DescribeDBClusters": `<DBClusters><DBCluster><DBClusterIdentifier>old</DBClusterIdentifier><Engine>aurora-mysql</Engine><Status>deleting</Status></DBCluster></DBClusters>`}, func(s scan) error {
			g := &RDSGenerator{}
			g.CollectSkips(s.skips)
			return g.loadDBClusters((*rdsSDKReader)(rds.NewFromConfig(s.cfg)))
		}},
		{"aws_db_instance", 1, map[string]string{"DescribeDBInstances": `<DBInstances><DBInstance><DBInstanceIdentifier>old</DBInstanceIdentifier><Engine>mysql</Engine><DBInstanceStatus>deleting</DBInstanceStatus></DBInstance></DBInstances>`}, func(s scan) error {
			g := &RDSGenerator{}
			g.CollectSkips(s.skips)
			return g.loadDBInstances((*rdsSDKReader)(rds.NewFromConfig(s.cfg)))
		}},
		{"aws_rds_cluster_instance", 1, map[string]string{"DescribeDBInstances": `<DBInstances><DBInstance><DBInstanceIdentifier>old</DBInstanceIdentifier><DBClusterIdentifier>c</DBClusterIdentifier><Engine>aurora-mysql</Engine><DBInstanceStatus>deleting</DBInstanceStatus></DBInstance></DBInstances>`}, func(s scan) error {
			g := &RDSGenerator{}
			g.CollectSkips(s.skips)
			return g.loadDBInstances((*rdsSDKReader)(rds.NewFromConfig(s.cfg)))
		}},
		{"aws_db_proxy", 1, map[string]string{"DescribeDBProxies": `<DBProxies><member><DBProxyName>old</DBProxyName><Status>deleting</Status></member></DBProxies>`}, func(s scan) error {
			g := &RDSGenerator{}
			g.CollectSkips(s.skips)
			return g.loadDBProxies((*rdsSDKReader)(rds.NewFromConfig(s.cfg)))
		}},
		{"aws_db_event_subscription", 1, map[string]string{"DescribeEventSubscriptions": `<EventSubscriptionsList><EventSubscription><CustSubscriptionId>old</CustSubscriptionId><Status>deleting</Status></EventSubscription></EventSubscriptionsList>`}, func(s scan) error {
			g := &RDSGenerator{}
			g.CollectSkips(s.skips)
			return g.loadEventSubscription((*rdsSDKReader)(rds.NewFromConfig(s.cfg)))
		}},
		{"aws_elasticache_replication_group", 1, map[string]string{"DescribeReplicationGroups": `<ReplicationGroups><ReplicationGroup><ReplicationGroupId>old</ReplicationGroupId><Status>deleting</Status></ReplicationGroup></ReplicationGroups>`}, func(s scan) error {
			g := &ElastiCacheGenerator{}
			g.CollectSkips(s.skips)
			return g.loadReplicationGroups((*elasticacheSDKReader)(elasticache.NewFromConfig(s.cfg)))
		}},
		{"aws_elasticache_serverless_cache", 1, map[string]string{"DescribeServerlessCaches": `<ServerlessCaches><member><ServerlessCacheName>old</ServerlessCacheName><Status>deleting</Status></member></ServerlessCaches>`}, func(s scan) error {
			g := &ElastiCacheGenerator{}
			g.CollectSkips(s.skips)
			return g.loadServerlessCaches((*elasticacheSDKReader)(elasticache.NewFromConfig(s.cfg)))
		}},
		{"aws_elasticache_user", 2, map[string]string{"DescribeUsers": `<Users><member><UserId>default</UserId><Status>modifying</Status></member><member><UserId>old</UserId><Status>deleting</Status></member></Users>`}, func(s scan) error {
			g := &ElastiCacheGenerator{}
			g.CollectSkips(s.skips)
			return g.loadUsers((*elasticacheSDKReader)(elasticache.NewFromConfig(s.cfg)))
		}},
		{"aws_elasticache_user_group", 1, map[string]string{"DescribeUserGroups": `<UserGroups><member><UserGroupId>old</UserGroupId><Status>deleting</Status></member></UserGroups>`}, func(s scan) error {
			g := &ElastiCacheGenerator{}
			g.CollectSkips(s.skips)
			return g.loadUserGroups((*elasticacheSDKReader)(elasticache.NewFromConfig(s.cfg)))
		}},
		{"aws_ecs_service", 1, map[string]string{
			"ListServices":     `{"serviceArns":["arn:aws:ecs:us-east-1:123456789012:service/team/old"]}`,
			"DescribeServices": `{"services":[{"serviceName":"old","status":"DRAINING"}]}`,
		}, func(s scan) error {
			g := &EcsGenerator{}
			g.CollectSkips(s.skips)
			return g.addECSServices((*ecsSDKReader)(ecs.NewFromConfig(s.cfg)), []ecsClusterReference{{arn: cluster, name: "team"}}, true, false)
		}},
		{"aws_secretsmanager_secret", 3, map[string]string{"ListSecrets": `{"SecretList":[
			{"ARN":"old","Name":"old","DeletedDate":1700000000},
			{"ARN":"managed","Name":"managed","OwningService":"rds"},
			{"ARN":"replica","Name":"replica","PrimaryRegion":"eu-west-1"}]}`}, func(s scan) error {
			g := &SecretsManagerGenerator{AWSService: s.service}
			g.CollectSkips(s.skips)
			return g.InitResources()
		}},
		{"aws_bedrockagent_agent", 1, nil, func(s scan) error {
			g := &BedrockAgentGenerator{}
			g.CollectSkips(s.skips)
			g.loadAgents([]bedrockagenttypes.AgentSummary{{AgentId: aws.String("old"), AgentStatus: bedrockagenttypes.AgentStatusDeleting}})
			return nil
		}},
		{"aws_bedrockagent_knowledge_base", 1, nil, func(s scan) error {
			g := &BedrockAgentGenerator{}
			g.CollectSkips(s.skips)
			return g.loadKnowledgeBases(nil, []bedrockagenttypes.KnowledgeBaseSummary{{KnowledgeBaseId: aws.String("old"), Status: bedrockagenttypes.KnowledgeBaseStatusDeleting}})
		}},
		{"aws_bedrockagent_flow", 1, nil, func(s scan) error {
			g := &BedrockAgentGenerator{}
			g.CollectSkips(s.skips)
			return g.loadFlows(nil, []bedrockagenttypes.FlowSummary{{Id: aws.String("new"), Status: bedrockagenttypes.FlowStatusPreparing}})
		}},
		{"aws_kendra_index", 1, nil, func(s scan) error {
			g := &KendraGenerator{}
			g.CollectSkips(s.skips)
			g.loadIndices([]kendratypes.IndexConfigurationSummary{{Id: aws.String("old"), Status: kendratypes.IndexStatusDeleting}})
			return nil
		}},
		{"aws_lexv2models_bot", 1, nil, func(s scan) error {
			g := &LexV2ModelsGenerator{}
			g.CollectSkips(s.skips)
			g.loadLexV2Bots([]lexv2types.BotSummary{{BotId: aws.String("old"), BotStatus: lexv2types.BotStatusDeleting}})
			return nil
		}},
		{"aws_sagemaker_image", 1, nil, func(s scan) error {
			g := &SageMakerGenerator{}
			g.CollectSkips(s.skips)
			g.loadImages([]sagemakertypes.Image{{ImageName: aws.String("old"), ImageStatus: sagemakertypes.ImageStatusDeleting}})
			return nil
		}},
		{"aws_sagemaker_model_package_group", 1, nil, func(s scan) error {
			g := &SageMakerGenerator{}
			g.CollectSkips(s.skips)
			g.loadModelPackageGroups([]sagemakertypes.ModelPackageGroupSummary{{ModelPackageGroupName: aws.String("old"), ModelPackageGroupStatus: sagemakertypes.ModelPackageGroupStatusDeleting}})
			return nil
		}},
		{"aws_cloudfront_vpc_origin", 1, map[string]string{"/2020-05-31/vpc-origin": `<VpcOriginList><IsTruncated>false</IsTruncated><Items><VpcOriginSummary><Id>new</Id><Status>Deploying</Status></VpcOriginSummary></Items></VpcOriginList>`}, func(s scan) error {
			g := &CloudFrontGenerator{}
			g.CollectSkips(s.skips)
			return g.loadVpcOrigins((*cloudfrontSDKReader)(cloudfront.NewFromConfig(s.cfg)))
		}},
		{"aws_cloudwatch_event_archive", 1, map[string]string{"ListArchives": `{"Archives":[{"ArchiveName":"new","State":"CREATING"}]}`}, func(s scan) error {
			g := &CloudWatchGenerator{}
			g.CollectSkips(s.skips)
			return g.createArchives(cloudwatchevents.NewFromConfig(s.cfg))
		}},
		{"aws_cloudtrail_event_data_store", 1, map[string]string{
			"ListEventDataStores": `{"EventDataStores":[{"EventDataStoreArn":"old"}]}`,
			"GetEventDataStore":   `{"EventDataStoreArn":"old","Status":"PENDING_DELETION"}`,
		}, func(s scan) error {
			g := &CloudTrailGenerator{}
			g.CollectSkips(s.skips)
			return g.addEventDataStores((*cloudtrailSDKReader)(cloudtrail.NewFromConfig(s.cfg)))
		}},
		{"aws_scheduler_schedule_group", 1, map[string]string{"/schedule-groups": `{"ScheduleGroups":[{"Name":"old","State":"DELETING"}]}`}, func(s scan) error {
			g := &SchedulerGenerator{}
			g.CollectSkips(s.skips)
			_, err := g.loadScheduleGroups(scheduler.NewFromConfig(s.cfg))
			return err
		}},
		{"aws_ec2_transit_gateway_vpc_attachment", 3, map[string]string{"DescribeTransitGatewayVpcAttachments": `<transitGatewayVpcAttachments>
			<item><transitGatewayAttachmentId>old</transitGatewayAttachmentId><vpcOwnerId>123456789012</vpcOwnerId><state>deleting</state></item>
			<item><transitGatewayAttachmentId>foreign</transitGatewayAttachmentId><vpcOwnerId>210987654321</vpcOwnerId><state>available</state></item>
			<item><transitGatewayAttachmentId>both</transitGatewayAttachmentId><vpcOwnerId>210987654321</vpcOwnerId><state>deleting</state></item></transitGatewayVpcAttachments>`}, func(s scan) error {
			g := &TransitGatewayGenerator{}
			g.CollectSkips(s.skips)
			return g.getTransitGatewayVpcAttachments((*ec2SDKReader)(ec2.NewFromConfig(s.cfg)), networkTestAccount)
		}},
		{"aws_ec2_transit_gateway_route_table", 3, map[string]string{"DescribeTransitGatewayRouteTables": `<transitGatewayRouteTables>
			<item><transitGatewayRouteTableId>old</transitGatewayRouteTableId><transitGatewayId>local</transitGatewayId><state>deleting</state></item>
			<item><transitGatewayRouteTableId>foreign</transitGatewayRouteTableId><transitGatewayId>other</transitGatewayId><state>available</state></item>
			<item><transitGatewayRouteTableId>both</transitGatewayRouteTableId><transitGatewayId>other</transitGatewayId><state>deleting</state></item></transitGatewayRouteTables>`}, func(s scan) error {
			g := &TransitGatewayGenerator{}
			g.CollectSkips(s.skips)
			return g.getTransitGatewayRouteTables((*ec2SDKReader)(ec2.NewFromConfig(s.cfg)), map[string]struct{}{"local": {}}, nil)
		}},
		{egressKind, 4, map[string]string{
			"DescribeVpcs": `<vpcSet><item><vpcId>vpc-one</vpcId><ownerId>123456789012</ownerId><state>available</state></item></vpcSet>`,
			"DescribeEgressOnlyInternetGateways": `<egressOnlyInternetGatewaySet>
				<item><egressOnlyInternetGatewayId>live</egressOnlyInternetGatewayId><attachmentSet><item><vpcId>vpc-one</vpcId><state>attached</state></item></attachmentSet></item>
				<item><egressOnlyInternetGatewayId>old</egressOnlyInternetGatewayId><attachmentSet><item><vpcId>vpc-one</vpcId><state>detaching</state></item></attachmentSet></item>
				<item><egressOnlyInternetGatewayId>loose</egressOnlyInternetGatewayId></item>
				<item><egressOnlyInternetGatewayId>foreign</egressOnlyInternetGatewayId><attachmentSet><item><vpcId>vpc-two</vpcId><state>attached</state></item></attachmentSet></item>
				<item><egressOnlyInternetGatewayId>both</egressOnlyInternetGatewayId><attachmentSet><item><vpcId>vpc-two</vpcId><state>detaching</state></item></attachmentSet></item></egressOnlyInternetGatewaySet>`,
		}, func(s scan) error {
			g := &vpcNetworkGenerator{}
			g.CollectSkips(s.skips)
			if err := g.ParseFilters([]string{"Type=egress_only_internet_gateway;Name=name;Value=any"}); err != nil {
				return err
			}
			return g.discover((*ec2SDKReader)(ec2.NewFromConfig(s.cfg)), networkTestAccount, s.cfg.Region)
		}},
		{"aws_route53_resolver_firewall_domain_list", 2, map[string]string{
			"ListFirewallDomainLists": `{"FirewallDomainLists":[{"Id":"managed","ManagedOwnerName":"aws"},{"Id":"old"}]}`,
			"GetFirewallDomainList":   `{"FirewallDomainList":{"Id":"old","Status":"DELETING"}}`,
			"ListFirewallDomains":     `{"Domains":[]}`,
		}, func(s scan) error {
			g := &Route53ResolverGenerator{}
			g.CollectSkips(s.skips)
			return g.loadFirewallDomainLists(route53resolver.NewFromConfig(s.cfg))
		}},
		{"aws_route53_resolver_firewall_rule_group", 2, map[string]string{
			"ListFirewallRuleGroups": `{"FirewallRuleGroups":[{"Id":"shared","ShareStatus":"SHARED_WITH_ME"},{"Id":"old"}]}`,
			"GetFirewallRuleGroup":   `{"FirewallRuleGroup":{"Id":"old","Status":"DELETING"}}`,
		}, func(s scan) error {
			g := &Route53ResolverGenerator{}
			g.CollectSkips(s.skips)
			return g.loadFirewallRuleGroups(route53resolver.NewFromConfig(s.cfg))
		}},
		{"aws_route53_resolver_firewall_rule_group_association", 2, map[string]string{
			"ListFirewallRuleGroupAssociations": `{"FirewallRuleGroupAssociations":[{"Id":"managed","ManagedOwnerName":"fms"},{"Id":"old"}]}`,
			"GetFirewallRuleGroupAssociation":   `{"FirewallRuleGroupAssociation":{"Id":"old","Status":"DELETING"}}`,
		}, func(s scan) error {
			g := &Route53ResolverGenerator{}
			g.CollectSkips(s.skips)
			return g.loadFirewallRuleGroupAssociations(route53resolver.NewFromConfig(s.cfg))
		}},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			service := discoveryService(func(r *http.Request) (*http.Response, error) {
				_, operation, _ := strings.Cut(r.Header.Get("X-Amz-Target"), ".")
				if operation == "" && r.Body != nil {
					body, err := io.ReadAll(r.Body)
					if err != nil {
						return nil, err
					}
					if form, err := url.ParseQuery(string(body)); err == nil {
						operation = form.Get("Action")
					}
				}
				if operation == "" {
					operation = r.URL.Path
				}
				answer, ok := tc.answers[operation]
				if !ok {
					t.Errorf("unexpected request %s", operation)
				}
				if !strings.HasPrefix(answer, "<") || strings.HasPrefix(operation, "/") {
					return discoveryXML(200, answer)
				}
				return discoveryXML(200, "<"+operation+"Response><"+operation+"Result>"+answer+"</"+operation+"Result>"+answer+"</"+operation+"Response>")
			})
			cfg, err := service.generateConfig()
			if err != nil {
				t.Fatal(err)
			}
			skips := &importreport.Skips{}
			if err := tc.load(scan{service, cfg, skips}); err != nil {
				t.Fatal(err)
			}
			objects := 0
			for _, skip := range skips.All() {
				if skip.Type != tc.kind || skip.Lists != 0 {
					t.Errorf("counted %+v", skip)
				}
				objects += skip.Objects
			}
			if objects != tc.objects {
				t.Errorf("counted %d objects, want %d: %v", objects, tc.objects, skips.All())
			}
		})
	}
}
