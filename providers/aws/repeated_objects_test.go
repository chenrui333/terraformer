// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

// AWS can return an object twice while its state changes: on two pages, below a
// parent that is listed twice, or in two lists. Each case is another way in which
// readers collect and count objects.
func TestObjectsThatAWSReturnsTwice(t *testing.T) {
	const (
		provider = "arn:aws:ecs:us-east-1:123456789012:capacity-provider/workers"
		profile  = "arn:aws:sagemaker:us-east-1:123456789012:user-profile/d-1/ann"
		topic    = "arn:aws:sns:us-east-1:123456789012:events"
		none     = "none" // AWS does not have such a state
	)
	for _, tc := range []struct {
		name, kind, id       string
		service              func(AWSService) terraformutils.ServiceGenerator
		ready, pending, gone string
		list                 string            // the operation that returns the object twice
		answers              map[string]string // by operation, or by path for REST services
		unnamed              bool              // an ID filter cannot name the object before it is ready
		refused              bool              // an ID filter that names an object that is not ready is an error
	}{
		{
			name: "pages", kind: "aws_dms_replication_instance", id: "one",
			service: func(s AWSService) terraformutils.ServiceGenerator { return &DmsGenerator{AWSService: s} },
			ready:   "available", pending: "creating", gone: "deleting",
			list: "DescribeReplicationInstances",
			answers: map[string]string{
				"DescribeReplicationInstances": `{"ReplicationInstances":[{"ReplicationInstanceIdentifier":"one","ReplicationInstanceStatus":"STATE"}],"Marker":"NEXT"}`,
			},
		},
		{
			name: "collected pages", kind: "aws_vpc_endpoint", id: "vpce-1",
			service: func(s AWSService) terraformutils.ServiceGenerator { return &VpcEndpointGenerator{AWSService: s} },
			ready:   "available", pending: "pending", gone: "deleting",
			list: "DescribeVpcEndpoints",
			answers: map[string]string{
				"DescribeVpcEndpoints": `<vpcEndpointSet><item><vpcEndpointId>vpce-1</vpcEndpointId><state>STATE</state></item></vpcEndpointSet><nextToken>NEXT</nextToken>`,
			},
		},
		{
			name: "pages of a child", kind: "aws_ec2_transit_gateway_route_table_association", id: "tgw-rtb-1_tgw-attach-1",
			service: func(s AWSService) terraformutils.ServiceGenerator { return &TransitGatewayGenerator{AWSService: s} },
			ready:   "associated", pending: "associating", gone: "disassociating",
			list: "GetTransitGatewayRouteTableAssociations",
			answers: map[string]string{
				"DescribeTransitGateways":                 `<transitGatewaySet><item><transitGatewayId>tgw-1</transitGatewayId><ownerId>123456789012</ownerId><state>available</state></item></transitGatewaySet>`,
				"DescribeTransitGatewayRouteTables":       `<transitGatewayRouteTables><item><transitGatewayRouteTableId>tgw-rtb-1</transitGatewayRouteTableId><transitGatewayId>tgw-1</transitGatewayId><state>available</state></item></transitGatewayRouteTables>`,
				"GetTransitGatewayRouteTableAssociations": `<associations><item><transitGatewayAttachmentId>tgw-attach-1</transitGatewayAttachmentId><state>STATE</state></item></associations><nextToken>NEXT</nextToken>`,
			},
		},
		{
			name: "parent that is listed twice", kind: "aws_kendra_faq", id: "faq/index",
			service: func(s AWSService) terraformutils.ServiceGenerator { return &KendraGenerator{AWSService: s} },
			ready:   "ACTIVE", pending: "CREATING", gone: "DELETING",
			list: "ListFaqs",
			answers: map[string]string{
				"ListIndices": `{"IndexConfigurationSummaryItems":[{"Id":"index","Status":"ACTIVE"},{"Id":"index","Status":"ACTIVE"}]}`,
				"ListFaqs":    `{"FaqSummaryItems":[{"Id":"faq","Name":"faq","Status":"STATE"}]}`,
			},
		},
		{
			name: "two lists", kind: "aws_ecs_capacity_provider", id: provider,
			service: func(s AWSService) terraformutils.ServiceGenerator { return &EcsGenerator{AWSService: s} },
			ready:   "UPDATE_COMPLETE", pending: "UPDATE_IN_PROGRESS", gone: "DELETE_IN_PROGRESS",
			list: "DescribeCapacityProviders",
			answers: map[string]string{
				"ListClusters":              `{"clusterArns":["arn:aws:ecs:us-east-1:123456789012:cluster/team"]}`,
				"DescribeCapacityProviders": `{"capacityProviders":[{"capacityProviderArn":"` + provider + `","name":"workers","status":"ACTIVE","updateStatus":"STATE","autoScalingGroupProvider":{"autoScalingGroupArn":"group"}}]}`,
			},
		},
		{
			name: "list without import IDs", kind: "aws_sagemaker_user_profile", id: profile,
			service: func(s AWSService) terraformutils.ServiceGenerator { return &SageMakerGenerator{AWSService: s} },
			ready:   "InService", pending: "Pending", gone: "Deleting",
			list: "ListUserProfiles",
			answers: map[string]string{
				"ListUserProfiles":    `{"UserProfiles":[{"DomainId":"d-1","UserProfileName":"ann","Status":"STATE"}],"NextToken":"NEXT"}`,
				"DescribeUserProfile": `{"DomainId":"d-1","UserProfileName":"ann","UserProfileArn":"` + profile + `","Status":"STATE"}`,
			},
		},
		{
			name: "import ID that appears later", kind: "aws_sns_topic_subscription", id: topic + ":1",
			service: func(s AWSService) terraformutils.ServiceGenerator { return &SnsGenerator{AWSService: s} },
			ready:   topic + ":1", pending: "PendingConfirmation", gone: "Deleted",
			list: "ListSubscriptionsByTopic",
			answers: map[string]string{
				"ListTopics":               `<Topics><member><TopicArn>` + topic + `</TopicArn></member></Topics>`,
				"ListSubscriptionsByTopic": `<Subscriptions><member><SubscriptionArn>STATE</SubscriptionArn><Owner>123456789012</Owner><Protocol>sqs</Protocol><Endpoint>arn:aws:sqs:us-east-1:123456789012:queue</Endpoint></member></Subscriptions><NextToken>NEXT</NextToken>`,
			},
			unnamed: true,
		},
		{
			name: "refused by ID", kind: "aws_vpc_peering_connection", id: "pcx-1",
			service: func(s AWSService) terraformutils.ServiceGenerator {
				return &VpcPeeringConnectionGenerator{AWSService: s}
			},
			ready: "active", pending: "provisioning", gone: "deleting",
			list: "DescribeVpcPeeringConnections",
			answers: map[string]string{
				"DescribeVpcPeeringConnections": `<vpcPeeringConnectionSet><item><vpcPeeringConnectionId>pcx-1</vpcPeeringConnectionId><status><code>STATE</code></status>` +
					`<requesterVpcInfo><ownerId>123456789012</ownerId><region>us-east-1</region><vpcId>vpc-1</vpcId></requesterVpcInfo>` +
					`<accepterVpcInfo><ownerId>123456789012</ownerId><region>us-east-1</region><vpcId>vpc-2</vpcId></accepterVpcInfo></item></vpcPeeringConnectionSet><nextToken>NEXT</nextToken>`,
			},
			refused: true,
		},
		{
			// Discovery used a generator that did not report anything.
			name: "nested discovery", kind: "aws_lambda_event_source_mapping", id: "one",
			service: func(s AWSService) terraformutils.ServiceGenerator { return &LambdaGenerator{AWSService: s} },
			ready:   "Enabled", pending: "Creating", gone: "Deleting",
			list: "/2015-03-31/event-source-mappings",
			answers: map[string]string{
				"/2015-03-31/event-source-mappings": `{"EventSourceMappings":[{"UUID":"one","FunctionArn":"arn:aws:lambda:us-east-1:123456789012:function:f","EventSourceArn":"arn:aws:sqs:us-east-1:123456789012:queue","State":"STATE"}],"NextMarker":"NEXT"}`,
			},
		},
		{
			name: "state of another object", kind: egressKind, id: "eigw-1",
			service: func(s AWSService) terraformutils.ServiceGenerator { return &vpcNetworkGenerator{AWSService: s} },
			ready:   "available", pending: "pending", gone: none,
			list: "DescribeVpcs",
			answers: map[string]string{
				"DescribeVpcs": `<vpcSet><item><vpcId>vpc-0</vpcId><ownerId>123456789012</ownerId><state>available</state></item>` +
					`<item><vpcId>vpc-1</vpcId><ownerId>123456789012</ownerId><state>STATE</state></item></vpcSet><nextToken>NEXT</nextToken>`,
				"DescribeEgressOnlyInternetGateways": `<egressOnlyInternetGatewaySet><item><egressOnlyInternetGatewayId>eigw-1</egressOnlyInternetGatewayId><attachmentSet><item><vpcId>vpc-1</vpcId><state>attached</state></item></attachmentSet></item></egressOnlyInternetGatewaySet>`,
			},
		},
		{
			// The status is empty unless AWS deletes the group.
			name: "Auto Scaling group", kind: "aws_autoscaling_group", id: "workers",
			service: func(s AWSService) terraformutils.ServiceGenerator { return &AutoScalingGenerator{AWSService: s} },
			ready:   "", pending: none, gone: "Delete in progress",
			list: "DescribeAutoScalingGroups",
			answers: map[string]string{
				"DescribeAutoScalingGroups": `<AutoScalingGroups><member><AutoScalingGroupName>workers</AutoScalingGroupName><Status>STATE</Status></member></AutoScalingGroups><NextToken>NEXT</NextToken>`,
			},
			refused: true,
		},
		{
			name: "RDS global cluster", kind: "aws_rds_global_cluster", id: "orders",
			service: func(s AWSService) terraformutils.ServiceGenerator { return &RDSGenerator{AWSService: s} },
			ready:   "available", pending: "modifying", gone: "deleting",
			list: "DescribeGlobalClusters",
			answers: map[string]string{
				"DescribeGlobalClusters": `<GlobalClusters><GlobalClusterMember><GlobalClusterIdentifier>orders</GlobalClusterIdentifier><Engine>aurora-mysql</Engine><Status>STATE</Status>` +
					`<GlobalClusterMembers><GlobalClusterMember><DBClusterArn>arn:aws:rds:us-east-1:123456789012:cluster:orders</DBClusterArn><IsWriter>true</IsWriter></GlobalClusterMember></GlobalClusterMembers>` +
					`</GlobalClusterMember></GlobalClusters><Marker>NEXT</Marker>`,
			},
			refused: true,
		},
		{
			name: "ElastiCache global replication group", kind: "aws_elasticache_global_replication_group", id: "abcde-orders",
			service: func(s AWSService) terraformutils.ServiceGenerator { return &ElastiCacheGenerator{AWSService: s} },
			ready:   "available", pending: "modifying", gone: "deleting",
			list: "DescribeGlobalReplicationGroups",
			answers: map[string]string{
				"DescribeGlobalReplicationGroups": `<GlobalReplicationGroups><GlobalReplicationGroup><Status>STATE</Status><GlobalReplicationGroupId>abcde-orders</GlobalReplicationGroupId>` +
					`<Members><GlobalReplicationGroupMember><Role>PRIMARY</Role><ReplicationGroupRegion>us-east-1</ReplicationGroupRegion><Status>associated</Status>` +
					`<ReplicationGroupId>orders</ReplicationGroupId></GlobalReplicationGroupMember></Members></GlobalReplicationGroup></GlobalReplicationGroups><Marker>NEXT</Marker>`,
			},
			refused: true,
		},
		{
			name: "rejected VPC endpoint", kind: "aws_vpc_endpoint", id: "vpce-1",
			service: func(s AWSService) terraformutils.ServiceGenerator { return &VpcEndpointGenerator{AWSService: s} },
			ready:   "available", pending: "pendingAcceptance", gone: "rejected",
			list: "DescribeVpcEndpoints",
			answers: map[string]string{
				"DescribeVpcEndpoints": `<vpcEndpointSet><item><vpcEndpointId>vpce-1</vpcEndpointId><state>STATE</state></item></vpcEndpointSet><nextToken>NEXT</nextToken>`,
			},
		},
		{
			// A volume that is still mounted stays busy while it is detached.
			name: "volume attachment", kind: ebsVolumeAttachmentResourceType, id: (&EbsGenerator{}).volumeAttachmentID("/dev/sdf", "vol-1", "i-1"),
			service: func(s AWSService) terraformutils.ServiceGenerator { return &EbsGenerator{AWSService: s} },
			ready:   "attached", pending: "attaching", gone: "busy",
			list: "DescribeVolumes",
			answers: map[string]string{
				"DescribeVolumes": `<volumeSet><item><volumeId>vol-1</volumeId><attachmentSet><item><volumeId>vol-1</volumeId><instanceId>i-1</instanceId><device>/dev/sdf</device><status>STATE</status></item></attachmentSet></item></volumeSet><nextToken>NEXT</nextToken>`,
			},
		},
		{
			name: "snapshot in the Recycle Bin", kind: ebsSnapshotResourceType, id: "snap-1",
			service: func(s AWSService) terraformutils.ServiceGenerator { return &EbsGenerator{AWSService: s} },
			ready:   "completed", pending: "pending", gone: "recoverable",
			list: "DescribeSnapshots",
			answers: map[string]string{
				"DescribeSnapshots": `<snapshotSet><item><snapshotId>snap-1</snapshotId><volumeId>vol-1</volumeId><status>STATE</status></item></snapshotSet><nextToken>NEXT</nextToken>`,
			},
		},
		{
			name: "contributor insights", kind: "aws_dynamodb_contributor_insights", id: "name:orders/index:/123456789012",
			service: func(s AWSService) terraformutils.ServiceGenerator { return &DynamoDbGenerator{AWSService: s} },
			ready:   "ENABLED", pending: "ENABLING", gone: "DISABLING",
			list: "ListContributorInsights",
			answers: map[string]string{
				"ListContributorInsights": `{"ContributorInsightsSummaries":[{"TableName":"orders","ContributorInsightsStatus":"STATE"}],"NextToken":"NEXT"}`,
			},
		},
		{
			name: "DNSSEC validation", kind: "aws_route53_resolver_dnssec_config", id: "rdsc-1",
			service: func(s AWSService) terraformutils.ServiceGenerator { return &Route53ResolverGenerator{AWSService: s} },
			ready:   "ENABLED", pending: "ENABLING", gone: "DISABLING",
			list: "ListResolverDnssecConfigs",
			answers: map[string]string{
				"ListResolverDnssecConfigs": `{"ResolverDnssecConfigs":[{"Id":"rdsc-1","ResourceId":"vpc-1","ValidationStatus":"STATE"}],"NextToken":"NEXT"}`,
			},
		},
	} {
		for _, order := range [][2]string{{tc.ready, tc.ready}, {tc.pending, tc.ready}, {tc.ready, tc.pending}, {tc.ready, tc.gone}, {tc.gone, tc.ready}, {tc.pending, tc.pending}} {
			if slices.Contains(order[:], none) {
				continue
			}
			for _, named := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/%s then %s/named %t", tc.name, order[0], order[1], named), func(t *testing.T) {
					service := repeatedAnswers(t, tc.list, order, tc.answers)
					service.SetProviderName("aws")
					service.Args = map[string]any{"region": "us-east-1"}
					g := &AwsFacade{service: tc.service(service)}
					skips := &importreport.Skips{}
					g.CollectSkips(skips)
					kind := strings.TrimPrefix(tc.kind, "aws_")
					filter := "Type=" + kind + ";Name=tags.team;Value=a" // loads only this type
					if named {
						filter = kind + "='" + tc.id + "'"
					}
					if err := g.ParseFilters([]string{filter}); err != nil {
						t.Fatal(err)
					}
					err := g.InitResources()

					ids, reason := []string{tc.id}, importreport.Reason("")
					switch {
					case order == [2]string{tc.pending, tc.pending}:
						ids, reason = nil, importreport.ReasonNotReady
					case slices.Contains(order[:], tc.gone):
						reason = importreport.ReasonDeleted
					}
					var want []importreport.Skip
					switch {
					case reason != "" && named && tc.refused:
						if err == nil || !strings.Contains(err.Error(), tc.id) || importreport.ReasonFor(err, "") != reason {
							t.Errorf("error = %v, want a refusal of %s because of %s", err, tc.id, reason)
						}
					case err != nil:
						t.Fatal(err)
					case reason != "" && (!named || !tc.unnamed || ids != nil):
						want = []importreport.Skip{{Reason: reason, Type: tc.kind, Objects: 1, Requested: named}}
					}
					if got := awsResourceIDs(g.GetResources(), tc.kind); !slices.Equal(got, ids) {
						t.Errorf("imported %q, want %q", got, ids)
					}
					got := slices.DeleteFunc(skips.All(), func(skip importreport.Skip) bool { return skip.Type != tc.kind })
					if !slices.Equal(got, want) {
						t.Errorf("counted %+v, want %+v", got, want)
					}
				})
			}
		}
	}
}

// The children of an object that is on two pages are read twice, too.
func TestChildrenOfObjectsThatAWSReturnsTwice(t *testing.T) {
	for _, tc := range []struct {
		name, filter string
		service      func(AWSService) terraformutils.ServiceGenerator
		list         string
		states       [2]string
		answers      map[string]string
		kind         string
		ids          []string
		want         []importreport.Skip
		refused      string // the ID in the error
	}{
		{
			name: "API keys", filter: "Type=appsync_api_key;Name=tags.team;Value=a",
			service: func(s AWSService) terraformutils.ServiceGenerator { return &AppSyncGenerator{AWSService: s} },
			list:    "/v1/apis",
			answers: map[string]string{
				"/v1/apis":             `{"graphqlApis":[{"apiId":"api","name":"api"}],"nextToken":"NEXT"}`,
				"/v1/apis/api/apikeys": `{"apiKeys":[{"id":"key-1"},{"id":"key-2"}]}`,
			},
			kind: "aws_appsync_api_key",
			want: []importreport.Skip{{Reason: importreport.ReasonCredential, Type: "aws_appsync_api_key", Objects: 2}},
		},
		{
			name: "targets", filter: "Type=lb_target_group_attachment;Name=tags.team;Value=a",
			service: func(s AWSService) terraformutils.ServiceGenerator { return &AlbGenerator{AWSService: s} },
			list:    "DescribeTargetGroups",
			answers: map[string]string{
				"DescribeTargetGroups": `<TargetGroups><member><TargetGroupArn>tg/web</TargetGroupArn><TargetGroupName>web</TargetGroupName><TargetType>ip</TargetType></member></TargetGroups><NextMarker>NEXT</NextMarker>`,
				"DescribeTargetHealth": `<TargetHealthDescriptions><member><Target><Id>10.0.0.1</Id><Port>80</Port></Target></member><member><Target><Id>10.0.0.1</Id><Port>81</Port></Target></member></TargetHealthDescriptions>`,
				"DescribeTags":         `<TagDescriptions><member><ResourceArn>tg/web</ResourceArn></member></TagDescriptions>`,
				"ListClusters":         `{"clusterArns":["arn:aws:ecs:us-east-1:123456789012:cluster/team"]}`,
				"ListServices":         `{"serviceArns":["arn:aws:ecs:us-east-1:123456789012:service/team/web"]}`,
				"DescribeServices":     `{"services":[{"serviceName":"web","loadBalancers":[{"targetGroupArn":"tg/web"}]}]}`,
			},
			kind: "aws_lb_target_group_attachment",
			want: []importreport.Skip{{Reason: importreport.ReasonProviderManaged, Type: "aws_lb_target_group_attachment", Objects: 2}},
		},
		{
			name: "child of a group that is deleted", filter: "autoscaling_schedule=workers/open",
			service: func(s AWSService) terraformutils.ServiceGenerator { return &AutoScalingGenerator{AWSService: s} },
			list:    "DescribeAutoScalingGroups", states: [2]string{"", "Delete in progress"},
			answers: map[string]string{
				"DescribeAutoScalingGroups": `<AutoScalingGroups><member><AutoScalingGroupName>workers</AutoScalingGroupName><Status>STATE</Status></member></AutoScalingGroups><NextToken>NEXT</NextToken>`,
				"DescribeScheduledActions":  `<ScheduledUpdateGroupActions><member><ScheduledActionName>open</ScheduledActionName></member></ScheduledUpdateGroupActions>`,
			},
			kind: "aws_autoscaling_schedule", ids: []string{"workers/open"},
			want:    []importreport.Skip{{Reason: importreport.ReasonDeleted, Type: "aws_autoscaling_group", Objects: 1}},
			refused: "workers/open",
		},
		{
			// SNS masks the passwords. Only the confirmed one has an identity.
			name: "subscriptions with a masked password", filter: "Type=sns_topic_subscription;Name=tags.team;Value=a",
			service: func(s AWSService) terraformutils.ServiceGenerator { return &SnsGenerator{AWSService: s} },
			list:    "ListSubscriptionsByTopic", states: [2]string{"PendingConfirmation", "arn:aws:sns:us-east-1:123456789012:events:1"},
			answers: map[string]string{
				"ListTopics": `<Topics><member><TopicArn>arn:aws:sns:us-east-1:123456789012:events</TopicArn></member></Topics>`,
				"ListSubscriptionsByTopic": `<Subscriptions>` +
					`<member><SubscriptionArn>arn:aws:sns:us-east-1:123456789012:events:1</SubscriptionArn><Owner>123456789012</Owner><Protocol>https</Protocol><Endpoint>https://hook:****@example.com/</Endpoint></member>` +
					`<member><SubscriptionArn>STATE</SubscriptionArn><Owner>123456789012</Owner><Protocol>https</Protocol><Endpoint>https://hook:****@example.com/</Endpoint></member>` +
					`</Subscriptions><NextToken>NEXT</NextToken>`,
			},
			kind: "aws_sns_topic_subscription",
			want: []importreport.Skip{
				{Reason: importreport.ReasonCredential, Type: "aws_sns_topic_subscription", Objects: 1},
				{Reason: importreport.ReasonNotReady, Type: "aws_sns_topic_subscription", Objects: 1},
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			service := repeatedAnswers(t, tc.list, tc.states, tc.answers)
			service.SetProviderName("aws")
			g := &AwsFacade{service: tc.service(service)}
			skips := &importreport.Skips{}
			g.CollectSkips(skips)
			if err := g.ParseFilters([]string{tc.filter}); err != nil {
				t.Fatal(err)
			}
			if err := g.InitResources(); (err != nil) != (tc.refused != "") || err != nil && !strings.Contains(err.Error(), tc.refused) {
				t.Fatalf("error = %v, want a refusal of %q", err, tc.refused)
			}
			if got := awsResourceIDs(g.GetResources(), tc.kind); !slices.Equal(got, tc.ids) {
				t.Errorf("imported %q, want %q", got, tc.ids)
			}
			checkSkips(t, skips, tc.want...)
		})
	}
}

// repeatedAnswers answers list once with each state. STATE stands for the state
// and NEXT for the token of the next page.
func repeatedAnswers(t *testing.T, list string, states [2]string, answers map[string]string) AWSService {
	calls := 0
	return discoveryService(func(r *http.Request) (*http.Response, error) {
		var body []byte
		if r.Body != nil {
			body, _ = io.ReadAll(r.Body)
		}
		_, operation, cbor := strings.Cut(r.URL.Path, "/operation/")
		if !cbor {
			operation = arnLastSegment(r.Header.Get("X-Amz-Target"), ".")
		}
		action, query := "", false
		if operation == "" {
			if _, action, query = strings.Cut(string(body), "Action="); query {
				operation, _, _ = strings.Cut(action, "&")
			} else {
				operation = strings.TrimSuffix(r.URL.Path, "/")
			}
		}
		if operation == "GetCallerIdentity" {
			return discoveryXML(200, discoveryIdentity)
		}
		if operation == list {
			if calls++; calls > len(states) {
				return nil, errors.New("too many calls of " + list)
			}
		}
		next := ""
		if calls == 1 {
			next = "more"
		}
		text := strings.NewReplacer("STATE", states[max(calls, 1)-1], "NEXT", next).Replace(answers[operation])
		switch {
		case query && strings.HasPrefix(r.URL.Host, "ec2."):
			return discoveryXML(200, fmt.Sprintf("<%[1]sResponse>%[2]s</%[1]sResponse>", operation, text))
		case query:
			return discoveryXML(200, fmt.Sprintf("<%[1]sResponse><%[1]sResult>%[2]s</%[1]sResult></%[1]sResponse>", operation, text))
		case text == "":
			text = "{}"
		}
		if cbor {
			return discoveryCBOR(t, text)
		}
		response, err := discoveryXML(200, text)
		response.Header.Set("Content-Type", "application/json")
		return response, err
	})
}
