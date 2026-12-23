// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/chenrui333/terraformer/terraformutils"
)

func TestScalingChildDenial(t *testing.T) {
	for _, tc := range []struct {
		name, action, kind, code string
		partial, optional        bool
	}{
		{"unsupported hook", "DescribeLifecycleHooks", "", "InvalidAction", false, true},
		{"unfiltered denial", "DescribeLifecycleHooks", "", "AccessDenied", false, false},
		{"selected unsupported hook", "DescribeLifecycleHooks", "autoscaling_lifecycle_hook", "InvalidAction", false, false},
		{"selected hook", "DescribeLifecycleHooks", "autoscaling_lifecycle_hook", "AccessDenied", false, false},
		{"selected schedule", "DescribeScheduledActions", "autoscaling_schedule", "AccessDenied", false, false},
		{"selected policy", "DescribePolicies", "autoscaling_policy", "AccessDenied", false, false},
		{"partial schedule", "DescribeScheduledActions", "", "InvalidAction", true, false},
		{"partial policy", "DescribePolicies", "", "AccessDenied", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := AutoScalingGenerator{AWSService: discoveryService(func(req *http.Request) (*http.Response, error) {
				action, fields := queryAction(t, req)
				var body string
				switch action {
				case "DescribeAutoScalingGroups":
					body = "<AutoScalingGroups><member><AutoScalingGroupName>blue</AutoScalingGroupName></member></AutoScalingGroups>"
				case tc.action:
					if !tc.partial || fields.Get("NextToken") == "more" {
						status := http.StatusBadRequest
						if tc.code == "AccessDenied" {
							status = http.StatusForbidden
						}
						return discoveryXML(status, "<ErrorResponse><Error><Code>"+tc.code+"</Code></Error></ErrorResponse>")
					}
					body = "<NextToken>more</NextToken>"
				case "DescribePolicies":
					body = "<ScalingPolicies><member><PolicyName>cpu</PolicyName></member></ScalingPolicies>"
				case "DescribeLaunchTemplates":
					return discoveryXML(200, "<DescribeLaunchTemplatesResponse/>")
				}
				return discoveryXML(200, fmt.Sprintf("<%[1]sResponse><%[1]sResult>%[2]s</%[1]sResult></%[1]sResponse>", action, body))
			})}
			if tc.kind != "" {
				if err := g.ParseFilters([]string{tc.kind + "=blue/child"}); err != nil {
					t.Fatal(err)
				}
			}
			err := g.InitResources()
			if !tc.optional {
				if err == nil || !strings.Contains(err.Error(), tc.code) {
					t.Fatalf("lost %s %s: %v", tc.action, tc.code, err)
				}
				return
			}
			if err != nil || len(g.Resources) != 2 || g.Resources[0].InstanceState.ID != "blue/cpu" || g.Resources[1].InstanceState.ID != "blue" {
				t.Fatalf("unrelated group or policy lost: %v, %v", err, g.Resources)
			}
		})
	}
}

func TestScalingChildScopeAndOwnership(t *testing.T) {
	g := AutoScalingGenerator{}
	if err := g.ParseFilters([]string{"aws_autoscaling_policy=blue/cpu:green/cpu", "Type=autoscaling_policy;Name=autoscaling_group_name;Value=blue", "launch_template=lt-1"}); err != nil {
		t.Fatal(err)
	}
	scope := g.groupScope()
	groups := scope["autoscaling_policy"]
	if len(scope) != 1 || len(groups) != 1 || !groups["blue"] || !g.wantsScaling("launch_template") || g.wantsScaling("launch_configuration") {
		t.Fatalf("wrong mixed launch and scaling selection: %v", scope)
	}
	g.addChild("aws_autoscaling_policy", "blue", "cpu")
	g.addChild("aws_autoscaling_policy", "blue", "cpu/extra")
	g.addChild("aws_autoscaling_policy", "green", "cpu")
	g.InitialCleanup()
	if len(g.Resources) != 2 || g.Resources[0].ResourceName == g.Resources[1].ResourceName || g.Resources[0].InstanceState.Meta["import_id"] != "blue/cpu" {
		t.Fatalf("invalid child identities: %v", g.Resources)
	}
	for i, group := range []string{"blue", "green"} {
		g.Resources[i].InstanceState.ID = "cpu"
		g.Resources[i].InstanceState.Attributes["autoscaling_group_name"] = group
	}
	g.PostRefreshCleanup()
	if len(g.Resources) != 1 || g.Resources[0].InstanceState.Attributes["autoscaling_group_name"] != "blue" {
		t.Fatalf("wrong policy after refresh: %v", g.Resources)
	}
	parent := terraformutils.NewSimpleResource("blue", "blue", "aws_autoscaling_group", "aws", nil)
	parent.Item = map[string]any{"initial_lifecycle_hook": []any{map[string]any{"name": "drain"}}}
	g.Resources[0].Item = map[string]any{"autoscaling_group_name": "blue", "policy_type": "StepScaling", "scaling_adjustment": "0"}
	g.Resources = append(g.Resources, parent)
	if err := g.PostConvertHook(); err != nil {
		t.Fatal(err)
	}
	if parent.Item["initial_lifecycle_hook"] != nil || g.Resources[0].Item["autoscaling_group_name"] != "${aws_autoscaling_group.tfer--blue.name}" || g.Resources[0].Item["scaling_adjustment"] != nil {
		t.Fatalf("competing group ownership: %v", g.Resources)
	}
}

func TestScalingPolicyDefaults(t *testing.T) {
	absent, explicit := map[string]any{"period": "0"}, map[string]any{"period": "30"}
	custom := map[string]any{"period": "0", "metrics": []any{
		map[string]any{"metric_stat": []any{absent}}, map[string]any{"metric_stat": []any{explicit}},
	}}
	item := map[string]any{
		"policy_type": "TargetTrackingScaling", "min_adjustment_magnitude": "0",
		"target_tracking_configuration": []any{map[string]any{"customized_metric_specification": []any{custom}}},
	}
	scalingPolicyConfig(item)
	if item["min_adjustment_magnitude"] != nil || absent["period"] != nil || custom["period"] != nil || explicit["period"] != "30" {
		t.Fatalf("wrong metric defaults: %v", item)
	}
}

func TestScalingScheduleBoundaries(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		recurrence string
		offset     time.Duration
		keep       bool
	}{
		{"0 9 * * 1-5", -time.Second, false},
		{"0 9 * * 1-5", 0, false},
		{"0 9 * * 1-5", time.Second, true},
		{"", -time.Second, true},
	} {
		start := now.Add(tc.offset).Format(time.RFC3339)
		item := map[string]any{"recurrence": tc.recurrence, "start_time": start, "desired_capacity": "0"}
		scalingScheduleConfig(item, now)
		if (item["start_time"] == start) != tc.keep || item["desired_capacity"] != "0" {
			t.Fatalf("wrong schedule arguments for %+v: %v", tc, item)
		}
	}
}

func TestECRScopedPolicy(t *testing.T) {
	g := EcrGenerator{AWSService: discoveryAnswers(func(op, body string) (int, string) {
		switch op {
		case "DescribeRepositories":
			if body != `{"repositoryNames":["team/web"]}` {
				t.Fatalf("unscoped read: %s", body)
			}
			return 200, `{"repositories":[{"repositoryName":"team/web","registryId":"123456789012"}]}`
		case "GetLifecyclePolicy":
			return 200, `{"lifecyclePolicyText":"{}"}`
		default:
			t.Fatalf("unexpected sibling read: %s", op)
			return 0, ""
		}
	})}
	if err := g.ParseFilters([]string{"aws_ecr_lifecycle_policy=team/web"}); err != nil {
		t.Fatal(err)
	}
	if err := g.InitResources(); err != nil {
		t.Fatal(err)
	}
	if len(g.Resources) != 1 || g.Resources[0].InstanceInfo.Type != "aws_ecr_lifecycle_policy" || g.Resources[0].InstanceState.ID != "team/web" {
		t.Fatalf("wrong policy: %v", g.Resources)
	}
}

func TestIRSAExactPrincipalDependencies(t *testing.T) {
	const issuer = "arn:aws:iam::123456789012:oidc-provider/oidc.eks.us-west-2.amazonaws.com/id/EXAMPLE"
	const trust = `{"Statement":[{"Principal":{"Federated":["` + issuer + `","` + issuer + `-other"]}},{"Principal":{"Federated":"` + issuer + `"},"Condition":{"StringEquals":{"sub":"system:serviceaccount:team:web"}}}]}`
	g := IamGenerator{}
	provider := terraformutils.NewSimpleResource(issuer, "issuer", "aws_iam_openid_connect_provider", "aws", nil)
	role := terraformutils.NewSimpleResource("web", "web", "aws_iam_role", "aws", nil)
	role.Item = map[string]any{"assume_role_policy": trust}
	g.Resources = []terraformutils.Resource{role, provider}
	if err := g.PostConvertHook(); err != nil {
		t.Fatal(err)
	}
	deps, _ := role.Item["depends_on"].([]string)
	if !slices.Equal(deps, []string{provider.InstanceInfo.Id}) || !strings.Contains(role.Item["assume_role_policy"].(string), trust) {
		t.Fatalf("wrong trust: %v", role.Item)
	}
	if deps := iamTrustDependencies(`{"Statement":{"Condition":{"StringEquals":{"sub":"`+issuer+`"}}}}`, map[string]string{issuer: "unrelated"}); len(deps) != 0 {
		t.Fatalf("condition created a dependency: %v", deps)
	}
}

func TestEKSWorkloadConnections(t *testing.T) {
	const arn = "arn:aws:iam::123456789012:role/platform/workers"
	resources := map[string][]terraformutils.Resource{}
	add := func(service, kind, attr, value string) {
		resources[service] = append(resources[service], terraformutils.NewResource(value, "workers", "aws_"+kind, "aws", map[string]string{attr: value}, nil, nil))
	}
	add("iam", "iam_role", "arn", arn)
	add("auto_scaling", "launch_template", "id", "lt-1")
	add("subnet", "subnet", "id", "subnet-1")
	add("sg", "security_group", "id", "sg-1")
	template := map[string]any{"id": "lt-1", "name": "workers", "version": "2"}
	subnets := []any{"subnet-1", "subnet-external"}
	groups := []any{"sg-1"}
	node := map[string]any{"node_role_arn": arn, "launch_template": []any{template}, "subnet_ids": subnets}
	remote := map[string]any{"remote_access": []any{map[string]any{"source_security_group_ids": groups}}}
	pod := map[string]any{"role_arn": arn, "target_role_arn": arn + "-external"}
	entry := map[string]any{"principal_arn": arn}
	inline := map[string]any{"role_arn": arn}
	eksNodeGroupConfig(node)
	resources["eks"] = []terraformutils.Resource{{Item: node}, {Item: remote}, {Item: pod}, {Item: entry}, {Item: map[string]any{"pod_identity_association": []any{inline}}}}
	terraformutils.ConnectServices(resources, true, AWSProvider{}.GetResourceConnections())
	const role = "${data.terraform_remote_state.iam.outputs.aws_iam_role_tfer--workers_arn}"
	if node["node_role_arn"] != role || pod["role_arn"] != role || inline["role_arn"] != role || entry["principal_arn"] != role || pod["target_role_arn"] != arn+"-external" {
		t.Fatalf("incorrect role bindings: %v %v %v %v", node, pod, inline, entry)
	}
	if template["id"] != "${data.terraform_remote_state.auto_scaling.outputs.aws_launch_template_tfer--workers_id}" || template["version"] != "2" || template["name"] != nil ||
		subnets[0] != "${data.terraform_remote_state.subnet.outputs.aws_subnet_tfer--workers_id}" || subnets[1] != "subnet-external" || groups[0] != "${data.terraform_remote_state.sg.outputs.aws_security_group_tfer--workers_id}" {
		t.Fatalf("wrong node dependencies: %v %v", node, remote)
	}
}
