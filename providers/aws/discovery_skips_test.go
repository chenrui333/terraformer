// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/elasticloadbalancingv2"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

// A typed, non-ID filter exercises list discovery without selecting siblings.
// An exact import ID must report an error instead of an empty success.
func checkDiscoverySkip(t *testing.T, kind, id string, discover func(*testing.T, string) error) {
	t.Helper()
	checkDiscoverySkipAt(t, kind, id, id, discover)
}

func checkDiscoverySkipAt(t *testing.T, kind, id, listedID string, discover func(*testing.T, string) error) {
	t.Helper()
	for _, exact := range []bool{false, true} {
		t.Run(fmt.Sprintf("%s/exact=%t", id, exact), func(t *testing.T) {
			filter := "Type=" + kind + ";Name=name;Value=example"
			if exact {
				filter = kind + "='" + id + "'"
			}
			output := captureDiscoveryLog(t)
			err := discover(t, filter)
			if exact {
				if err == nil {
					t.Fatalf("wanted refusal identifying %s", id)
				}
				// The import command prints discovery errors in this form.
				if shown := importreport.ProviderFailure("resource discovery", err).Error(); !strings.Contains(shown, id) {
					t.Fatalf("wanted refusal identifying %s, users see %q", id, shown)
				}
			} else if err != nil || !strings.Contains(output.String(), listedID) {
				t.Fatalf("wanted diagnostic for %s, got %q, error %v", listedID, output, err)
			}
		})
	}
}

func TestScalingControllerOwnership(t *testing.T) {
	for _, tc := range []struct{ kind, id string }{
		{"autoscaling_group", "workers"},
		{"autoscaling_schedule", "workers/open"},
		{"autoscaling_lifecycle_hook", "blue/CodeDeploy-managed-automatic-launch"},
		{"autoscaling_policy", "blue/ECSManagedAutoScalingPolicy-web"},
		{"launch_template", "lt-karpenter"},
		{"launch_template", "lt-eks"},
	} {
		listedID := tc.id
		if tc.kind == "autoscaling_schedule" {
			// Discovery stops at the managed group before listing schedules.
			// Only an exact filter supplies the child's identity.
			listedID, _, _ = strings.Cut(tc.id, "/")
		}
		checkDiscoverySkipAt(t, tc.kind, tc.id, listedID, func(t *testing.T, filter string) error {
			g := AutoScalingGenerator{AWSService: discoveryService(func(r *http.Request) (*http.Response, error) {
				action, _ := queryAction(t, r)
				var body string
				switch action {
				case "DescribeAutoScalingGroups":
					group := "<AutoScalingGroupName>blue</AutoScalingGroupName>"
					if strings.HasPrefix(tc.id, "workers") {
						group = `<AutoScalingGroupName>workers</AutoScalingGroupName><Tags><member><Key>eks:nodegroup-name</Key><Value>pool</Value></member></Tags>`
					}
					body = "<AutoScalingGroups><member>" + group + "</member></AutoScalingGroups>"
				case "DescribeLifecycleHooks":
					body = `<LifecycleHooks><member><LifecycleHookName>CodeDeploy-managed-automatic-launch</LifecycleHookName></member></LifecycleHooks>`
				case "DescribePolicies":
					body = `<ScalingPolicies><member><PolicyName>ECSManagedAutoScalingPolicy-web</PolicyName></member></ScalingPolicies>`
				case "DescribeLaunchTemplates":
					return discoveryXML(200, `<DescribeLaunchTemplatesResponse><launchTemplates>
						<item><launchTemplateId>lt-karpenter</launchTemplateId><tagSet><item><key>karpenter.k8s.aws/ec2nodeclass</key><value>default</value></item></tagSet></item>
						<item><launchTemplateId>lt-eks</launchTemplateId><createdBy>arn:aws:sts::123456789012:assumed-role/AWSServiceRoleForAmazonEKSNodegroup/session</createdBy></item>
						<item><launchTemplateId>lt-user</launchTemplateId><tagSet><item><key>kubernetes.io/cluster/foo</key><value>owned</value></item></tagSet></item>
					</launchTemplates></DescribeLaunchTemplatesResponse>`)
				default:
					t.Fatalf("unexpected call %s", action)
				}
				return discoveryXML(200, fmt.Sprintf("<%[1]sResponse><%[1]sResult>%[2]s</%[1]sResult></%[1]sResponse>", action, body))
			})}
			if err := g.ParseFilters([]string{filter}); err != nil {
				t.Fatal(err)
			}
			err := g.InitResources()
			if tc.kind == "launch_template" && err == nil {
				assertResourceIDs(t, g.Resources, "aws_launch_template lt-user")
			} else if len(g.Resources) != 0 {
				t.Fatalf("claimed controller resources: %v", g.Resources)
			}
			return err
		})
	}
}

func TestDiscoverySkipsWithoutLocalPrimary(t *testing.T) {
	checkDiscoverySkip(t, "rds_global_cluster", "orders", func(t *testing.T, filter string) error {
		g, svc := rdsTestDiscovery(t, map[string]string{"DescribeGlobalClusters": `<GlobalClusters><GlobalClusterMember>
			<GlobalClusterIdentifier>orders</GlobalClusterIdentifier><Status>available</Status></GlobalClusterMember></GlobalClusters>`})
		if err := g.ParseFilters([]string{filter}); err != nil {
			t.Fatal(err)
		}
		return g.loadRDSGlobalClusters(svc, "us-east-1")
	})
	checkDiscoverySkip(t, "elasticache_global_replication_group", "abcde-orders", func(t *testing.T, filter string) error {
		g, svc := elastiCacheTestDiscovery(t, func(string) (int, string) {
			return 200, `<GlobalReplicationGroups><GlobalReplicationGroup><Status>available</Status><GlobalReplicationGroupId>abcde-orders</GlobalReplicationGroupId>
				<Members><GlobalReplicationGroupMember><Role>PRIMARY</Role><ReplicationGroupRegion>us-west-2</ReplicationGroupRegion><Status>associated</Status>
				<ReplicationGroupId>orders</ReplicationGroupId></GlobalReplicationGroupMember></Members></GlobalReplicationGroup></GlobalReplicationGroups>`
		})
		if err := g.ParseFilters([]string{filter}); err != nil {
			t.Fatal(err)
		}
		return g.loadGlobalReplicationGroups(svc, "us-east-1")
	})
}

func TestNetworkDiscoverySkips(t *testing.T) {
	checkDiscoverySkip(t, "flow_log", "fl-subnet", func(t *testing.T, filter string) error {
		svc := transitGatewayTestReader(t, func(r *http.Request) (*http.Response, error) {
			if r.FormValue("Action") == "DescribeVpcs" {
				return discoveryXML(200, `<DescribeVpcsResponse><vpcSet><item><vpcId>vpc-one</vpcId><ownerId>123456789012</ownerId><state>available</state></item></vpcSet></DescribeVpcsResponse>`)
			}
			return discoveryXML(200, `<DescribeFlowLogsResponse><flowLogSet><item><flowLogId>fl-subnet</flowLogId><resourceId>subnet-1</resourceId>
				<flowLogStatus>ACTIVE</flowLogStatus><trafficType>ALL</trafficType><logDestination>arn:aws:s3:::logs</logDestination></item></flowLogSet></DescribeFlowLogsResponse>`)
		})
		var g vpcNetworkGenerator
		if err := g.ParseFilters([]string{filter}); err != nil {
			t.Fatal(err)
		}
		return g.discover(svc, networkTestAccount, "us-east-1")
	})
	checkDiscoverySkip(t, "vpc_peering_connection", "pcx-pending", func(t *testing.T, filter string) error {
		svc := transitGatewayTestReader(t, func(*http.Request) (*http.Response, error) {
			return discoveryXML(200, `<DescribeVpcPeeringConnectionsResponse><vpcPeeringConnectionSet><item><vpcPeeringConnectionId>pcx-pending</vpcPeeringConnectionId>
				<status><code>pending-acceptance</code></status></item></vpcPeeringConnectionSet></DescribeVpcPeeringConnectionsResponse>`)
		})
		var g VpcPeeringConnectionGenerator
		if err := g.ParseFilters([]string{filter}); err != nil {
			t.Fatal(err)
		}
		return g.loadPeerings(svc, networkTestAccount, "us-east-1")
	})
	checkDiscoverySkip(t, "lb_listener_rule", "rule-oidc", func(t *testing.T, filter string) error {
		g := AlbGenerator{AWSService: discoveryService(func(r *http.Request) (*http.Response, error) {
			action, fields := queryAction(t, r)
			body := `<Rules><member><RuleArn>rule-oidc</RuleArn><IsDefault>false</IsDefault><Actions><member><Type>authenticate-oidc</Type></member></Actions></member></Rules>`
			if action == "DescribeTags" {
				body = albTestTags(fields)
			}
			return discoveryXML(200, fmt.Sprintf("<%[1]sResponse><%[1]sResult>%[2]s</%[1]sResult></%[1]sResponse>", action, body))
		})}
		if err := g.ParseFilters([]string{filter}); err != nil {
			t.Fatal(err)
		}
		cfg, err := g.generateConfig()
		if err != nil {
			t.Fatal(err)
		}
		return g.loadLBListenerRule((*elasticloadbalancingv2SDKReader)(elasticloadbalancingv2.NewFromConfig(cfg)), aws.String("listener"))
	})
}
