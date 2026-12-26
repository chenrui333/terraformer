// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ecs"
	ecstypes "github.com/aws/aws-sdk-go-v2/service/ecs/types"
	"github.com/chenrui333/terraformer/terraformutils"
)

func TestArnLastSegment(t *testing.T) {
	tests := []struct {
		name string
		s    string
		sep  string
		want string
	}{
		{"ecs cluster arn", "arn:aws:ecs:us-east-1:123456789012:cluster/my-cluster", "/", "my-cluster"},
		{"ecs service arn", "arn:aws:ecs:us-east-1:123456789012:service/my-cluster/my-service", "/", "my-service"},
		{"sns topic arn", "arn:aws:sns:us-east-1:123456789012:my-topic", ":", "my-topic"},
		{"sqs queue url", "https://sqs.us-east-1.amazonaws.com/123456789012/my-queue", "/", "my-queue"},
		{"sqs fifo url", "https://sqs.eu-west-1.amazonaws.com/987654321098/orders.fifo", "/", "orders.fifo"},
		{"no separator", "simple-string", "/", "simple-string"},
		{"empty string", "", "/", ""},
		{"trailing separator", "a/b/c/", "/", ""},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := arnLastSegment(tc.s, tc.sep); got != tc.want {
				t.Errorf("arnLastSegment(%q, %q) = %q, want %q", tc.s, tc.sep, got, tc.want)
			}
		})
	}
}

const ecsTestARN = "arn:aws:ecs:us-east-1:123456789012:"

func ecsDiscovery(t *testing.T, respond func(string, map[string]any) string, filters ...string) *EcsGenerator {
	t.Helper()
	service := discoveryService(func(r *http.Request) (*http.Response, error) {
		if r.FormValue("Action") == "GetCallerIdentity" {
			return discoveryXML(200, `<GetCallerIdentityResponse><GetCallerIdentityResult><Account>123456789012</Account></GetCallerIdentityResult></GetCallerIdentityResponse>`)
		}
		var payload map[string]any
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Fatal(err)
		}
		action := strings.TrimPrefix(r.Header.Get("X-Amz-Target"), "AmazonEC2ContainerServiceV20141113.")
		body := respond(action, payload)
		if body == "" {
			t.Fatalf("unexpected call %s %v", action, payload)
		}
		return &http.Response{
			StatusCode: 200,
			Header:     http.Header{"Content-Type": []string{"application/x-amz-json-1.1"}},
			Body:       io.NopCloser(strings.NewReader(body)),
		}, nil
	})
	g := &EcsGenerator{AWSService: service}
	if err := g.ParseFilters(filters); err != nil {
		t.Fatal(err)
	}
	return g
}

func TestEcsDiscoveryWithOtherServiceFilters(t *testing.T) {
	const task = ecsTestARN + "task-definition/worker:12"
	for _, tc := range []struct {
		name    string
		filters []string
	}{
		{"unrelated", []string{"aws_vpc=vpc-123"}},
		{"global", []string{"aws_vpc=vpc-123", "Name=family;Value=worker"}},
		{"scoped", []string{"aws_vpc=vpc-123", "Type=aws_ecs_task_definition;Name=family;Value=worker"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := ecsDiscovery(t, func(op string, _ map[string]any) string {
				switch op {
				case "ListClusters", "DescribeCapacityProviders":
					if tc.name == "scoped" {
						t.Fatalf("task definition filter triggered %s", op)
					}
					return `{}`
				case "ListTaskDefinitions":
					return `{"taskDefinitionArns":["` + task + `"]}`
				}
				return ""
			}, tc.filters...)
			if err := g.InitResources(); err != nil {
				t.Fatal(err)
			}
			g.InitialCleanup()
			g.PostRefreshCleanup()
			if len(g.Resources) != 1 || g.Resources[0].InstanceState.ID != task {
				t.Fatalf("expected task definition %s, got %+v", task, g.Resources)
			}
		})
	}
}

func TestEcsDaemonDiscovery(t *testing.T) {
	const id = ecsTestARN + "daemon/team/logs"
	const cluster = ecsTestARN + "cluster/team"
	for _, tc := range []struct {
		name   string
		filter string
	}{
		{"nested pages", "Type=ecs_daemon;Name=name;Value=logs"},
		{"direct", "Type=aws_ecs_daemon;Name=id;Value='" + id + "'"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := ecsDiscovery(t, func(op string, input map[string]any) string {
				switch op {
				case "ListClusters":
					if tc.name == "direct" {
						t.Fatal("exact ARN triggered cluster scan")
					}
					if input["nextToken"] == nil {
						return `{"nextToken":"clusters-2"}`
					}
					if input["nextToken"] == "clusters-2" {
						return `{"clusterArns":["` + cluster + `"]}`
					}
				case "ListDaemons":
					if input["clusterArn"] != cluster {
						t.Fatalf("unexpected cluster: %v", input)
					}
					if input["nextToken"] == nil {
						return `{"daemonSummariesList":[{"daemonArn":"` + id + `-other","status":"ACTIVE"},{"daemonArn":"` + id + `-gone","status":"DELETE_IN_PROGRESS"}],"nextToken":"daemons-2"}`
					}
					if input["nextToken"] == "daemons-2" {
						return `{"daemonSummariesList":[{"daemonArn":"` + id + `","status":"ACTIVE"}]}`
					}
				case "DescribeDaemon":
					if input["daemonArn"] == id {
						return `{"daemon":{"daemonArn":"` + id + `","clusterArn":"` + cluster + `","status":"ACTIVE","currentRevisions":[{"arn":"rev","capacityProviders":[{"arn":"capacity"}]}]}}`
					}
				case "DescribeDaemonRevisions":
					return `{"daemonRevisions":[{"daemonRevisionArn":"rev","daemonTaskDefinitionArn":"task","enableECSManagedTags":true,"enableExecuteCommand":false,"propagateTags":"DAEMON"}]}`
				}
				return ""
			}, tc.filter)
			if err := g.InitResources(); err != nil {
				t.Fatal(err)
			}
			g.InitialCleanup()
			if len(g.Resources) != 1 || g.Resources[0].InstanceInfo.Type != "aws_ecs_daemon" {
				t.Fatalf("wrong daemon inventory: %+v", g.Resources)
			}
			r := g.Resources[0]
			assertAwsFrameworkResourcePreserveIDAfterRefresh(t, r)
			a := r.InstanceState.Attributes
			if r.InstanceState.ID != id || a["arn"] != id || a["enable_execute_command"] != "false" ||
				a["enable_ecs_managed_tags"] != "true" || a["propagate_tags"] != "DAEMON" {
				t.Fatalf("lost daemon ID or revision options: %+v", r.InstanceState)
			}
		})
	}
}

func TestEcsDaemonRolloutAndForeignScope(t *testing.T) {
	const id = ecsTestARN + "daemon/team/logs"
	g := ecsDiscovery(t, func(op string, input map[string]any) string {
		if op == "DescribeDaemon" && input["daemonArn"] == id {
			return `{"daemon":{"daemonArn":"` + id + `","clusterArn":"` + ecsTestARN + `cluster/team","status":"ACTIVE","currentRevisions":[{"arn":"first"},{"arn":"second"}]}}`
		}
		return ""
	}, "ecs_daemon='"+id+"':'arn:aws:ecs:us-east-1:210987654321:daemon/team/logs'")
	if err := g.InitResources(); err != nil {
		t.Fatal(err)
	}
	if len(g.Resources) != 0 {
		t.Fatalf("unexpected daemon during rollout: %+v", g.Resources)
	}
}

func TestEcsRejectsPartialDiscovery(t *testing.T) {
	for _, tc := range []struct{ filter, operation, response, want string }{
		{"ecs_daemon", "ListDaemons", `{"nextToken":"same"}`, "repeated continuation token"},
		{"ecs_capacity_provider", "DescribeCapacityProviders", `{"failures":[{"reason":"DENIED"}]}`, "DENIED"},
		{"ecs_cluster_capacity_providers", "DescribeClusters", `{"failures":[{"reason":"DENIED"}]}`, "DENIED"},
	} {
		t.Run(tc.operation, func(t *testing.T) {
			calls := 0
			g := ecsDiscovery(t, func(op string, _ map[string]any) string {
				if op == "ListClusters" {
					return `{"clusterArns":["` + ecsTestARN + `cluster/team"]}`
				}
				calls++
				if op == tc.operation && calls <= 2 {
					return tc.response
				}
				return ""
			}, "Type="+tc.filter+";Name=name;Value=test")
			if err := g.InitResources(); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want %s", err, tc.want)
			}
		})
	}
}

func TestEcsServiceAndTaskSetFiltersScopeReadsIndependently(t *testing.T) {
	const blue = ecsTestARN + "cluster/blue"
	const green = ecsTestARN + "cluster/green"
	const web = ecsTestARN + "service/blue/web"
	for _, tc := range []struct {
		name    string
		filters []string
	}{
		{"attributes", []string{"Type=ecs_service;Name=cluster;Value=blue", "Type=ecs_service;Name=name;Value=web",
			"Type=ecs_task_set;Name=cluster;Value=green", "Type=ecs_task_set;Name=service;Value=worker"}},
		{"ids", []string{"ecs_service='" + web + "'", "aws_ecs_task_set=live,worker,green"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := ecsDiscovery(t, func(op string, input map[string]any) string {
				switch op {
				case "ListClusters":
					return `{"clusterArns":["` + ecsTestARN + `cluster/other","` + blue + `","` + green + `"]}`
				case "ListServices":
					switch input["cluster"] {
					case blue:
						return `{"serviceArns":["` + web + `","` + ecsTestARN + `service/blue/worker"]}`
					case green:
						return `{"serviceArns":["` + ecsTestARN + `service/green/web","` + ecsTestARN + `service/green/worker"]}`
					}
				case "DescribeServices":
					name := input["services"].([]any)[0]
					if (input["cluster"] == blue && name == "web") || (input["cluster"] == green && name == "worker") {
						return `{"services":[{"status":"ACTIVE","deploymentController":{"type":"EXTERNAL"}}]}`
					}
				case "DescribeTaskSets":
					if input["cluster"] == green && input["service"] == "worker" {
						return `{"taskSets":[{"id":"live","status":"PRIMARY","stabilityStatus":"STEADY_STATE","taskDefinition":"` + ecsTestARN + `task-definition/worker:2"}]}`
					}
				}
				return ""
			}, tc.filters...)
			if err := g.InitResources(); err != nil {
				t.Fatal(err)
			}
			g.InitialCleanup()
			g.PostRefreshCleanup()
			if len(g.Resources) != 2 || g.Resources[0].InstanceState.ID != web || g.Resources[1].InstanceState.ID != "live,worker,green" {
				t.Fatalf("wrong service and task set inventory: %+v", g.Resources)
			}
		})
	}
}

func TestEcsTaskSetsRequireStableExternalService(t *testing.T) {
	g := ecsDiscovery(t, func(op string, input map[string]any) string {
		switch op {
		case "ListClusters":
			return `{"clusterArns":["` + ecsTestARN + `cluster/team"]}`
		case "ListServices":
			return `{"serviceArns":["gone","ecs","external"]}`
		case "DescribeServices":
			switch input["services"].([]any)[0] {
			case "gone":
				return `{"failures":[{"arn":"gone","reason":"MISSING"}]}`
			case "ecs":
				return `{"services":[{"status":"ACTIVE","deploymentController":{"type":"ECS"}}]}`
			case "external":
				return `{"services":[{"status":"ACTIVE","deploymentController":{"type":"EXTERNAL"}}]}`
			}
		case "DescribeTaskSets":
			if input["service"] == "external" {
				return `{"taskSets":[
					{"id":"old","status":"DRAINING","stabilityStatus":"STEADY_STATE","taskDefinition":"worker:1"},
					{"id":"next","status":"ACTIVE","stabilityStatus":"STABILIZING","taskDefinition":"worker:3"},
					{"id":"missing","status":"PRIMARY","stabilityStatus":"STEADY_STATE"},
					{"id":"live","status":"PRIMARY","stabilityStatus":"STEADY_STATE","taskDefinition":"worker:2"}]}`
			}
		}
		return ""
	}, "Type=ecs_task_set;Name=service;Value=gone:ecs:external")
	if err := g.InitResources(); err != nil {
		t.Fatal(err)
	}
	if len(g.Resources) != 1 || g.Resources[0].InstanceState.ID != "live,external,team" {
		t.Fatalf("wrong task sets: %+v", g.Resources)
	}
}

func TestEcsTaskDefinitionDiscoveryUsesLatestRealFamily(t *testing.T) {
	g := ecsDiscovery(t, func(op string, input map[string]any) string {
		if op == "ListTaskDefinitions" && input["status"] == "ACTIVE" {
			return `{"taskDefinitionArns":["` + ecsTestARN + `task-definition/worker:12","` + ecsTestARN + `task-definition/worker:9"]}`
		}
		return ""
	}, "Type=ecs_task_definition;Name=family;Value=worker")
	if err := g.InitResources(); err != nil {
		t.Fatal(err)
	}
	if len(g.Resources) != 1 {
		t.Fatalf("wrong task definitions: %+v", g.Resources)
	}
	attrs := g.Resources[0].InstanceState.Attributes
	if attrs["family"] != "worker" || attrs["arn"] != ecsTestARN+"task-definition/worker:12" || attrs["container_definitions"] != "" {
		t.Fatalf("invalid task definition seed: %v", attrs)
	}
}

func TestEcsTaskSetScopeFailureKeepsInventory(t *testing.T) {
	for _, tc := range []struct{ response, want string }{
		{`{"failures":[{"reason":"ACCESS_DENIED"}]}`, "ACCESS_DENIED"},
		{`{"taskSets":[{"serviceArn":"different"}]}`, "outside team/web"},
		{`{"taskSets":[{"clusterArn":"different"}]}`, "outside team/web"},
	} {
		g := ecsDiscovery(t, func(op string, _ map[string]any) string {
			switch op {
			case "ListClusters":
				return `{"clusterArns":["` + ecsTestARN + `cluster/team"]}`
			case "ListServices":
				return `{"serviceArns":["` + ecsTestARN + `service/team/web"]}`
			case "DescribeServices":
				return `{"services":[{"status":"ACTIVE","deploymentController":{"type":"EXTERNAL"}}]}`
			case "DescribeTaskSets":
				return tc.response
			}
			return ""
		}, "Type=ecs_service;Name=name;Value=web", "Type=ecs_task_set;Name=service;Value=web")
		g.Resources = []terraformutils.Resource{terraformutils.NewSimpleResource("old", "old", "aws_ecs_service", "aws", nil)}
		if err := g.InitResources(); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("discovery error = %v; want %s", err, tc.want)
		}
		if len(g.Resources) != 1 || g.Resources[0].InstanceState.ID != "old" {
			t.Fatal("partial discovery replaced the existing inventory")
		}
	}
}

func TestEcsDeploymentReferencesOnlyRetainedParentsAndExactRevisions(t *testing.T) {
	const revision = ecsTestARN + "task-definition/web:12"
	const previous = ecsTestARN + "task-definition/web:11"
	service := terraformutils.NewResource("svc", "team_a/web", "aws_ecs_service", "aws",
		map[string]string{"name": "web", "cluster": "team_a"}, nil, nil)
	service.Item = map[string]any{"name": "web"}
	definition := terraformutils.NewResource("web", "task-definition/web", "aws_ecs_task_definition", "aws",
		map[string]string{"arn": revision}, nil, nil)
	task := func(cluster, arn string) terraformutils.Resource {
		r := terraformutils.NewResource("task", cluster, "aws_ecs_task_set", "aws",
			map[string]string{"service": "web", "cluster": cluster, "task_definition": arn}, nil, nil)
		r.Item = map[string]any{"service": "web", "task_definition": arn, "launch_type": "EC2",
			"capacity_provider_strategy": []any{map[string]any{"capacity_provider": "workers", "weight": 1}}}
		return r
	}
	g := &EcsGenerator{}
	g.Resources = []terraformutils.Resource{task("team_a", revision), task("other", previous), service, definition}
	if err := g.PostConvertHook(); err != nil {
		t.Fatal(err)
	}
	linked, unlinked := g.Resources[0], g.Resources[1]
	if linked.Item["service"] != "${aws_ecs_service."+service.ResourceName+".name}" ||
		linked.Item["task_definition"] != "${aws_ecs_task_definition."+definition.ResourceName+".arn}" ||
		linked.InstanceState.Attributes["task_definition"] != revision || linked.Item["launch_type"] != nil {
		t.Fatalf("incorrect deployment references or conflicting launch type: %+v", linked)
	}
	if unlinked.Item["service"] != "web" || unlinked.Item["task_definition"] != previous {
		t.Fatalf("redirected task set to another deployment: %v", unlinked.Item)
	}
}

func TestEcsCapacityProviderOmitsUnlimitedRanges(t *testing.T) {
	limits := map[string]any{
		"vcpu_count":              []any{map[string]any{"min": "2", "max": "8"}},
		"memory_mib":              []any{map[string]any{"min": "4096", "max": "0"}},
		"network_interface_count": []any{map[string]any{"min": "0", "max": "4"}},
		"accelerator_count":       []any{map[string]any{"min": "0", "max": "0"}},
	}
	r := terraformutils.NewSimpleResource("managed", "managed", "aws_ecs_capacity_provider", "aws", nil)
	r.Item = map[string]any{"managed_instances_provider": []any{map[string]any{
		"instance_launch_template": []any{map[string]any{"instance_requirements": []any{limits}}}}}}
	scaled := terraformutils.NewSimpleResource("scaled", "scaled", "aws_ecs_capacity_provider", "aws", nil)
	scaled.Item = map[string]any{"auto_scaling_group_provider": []any{map[string]any{"managed_draining": "ENABLED"}}}
	g := EcsGenerator{}
	g.Resources = []terraformutils.Resource{r, scaled}
	if err := g.PostConvertHook(); err != nil {
		t.Fatal(err)
	}
	got, err := json.Marshal(limits)
	if err != nil {
		t.Fatal(err)
	}
	// Zero accelerators is a valid limit that excludes accelerated instances.
	want := `{"accelerator_count":[{"max":"0","min":"0"}],"memory_mib":[{"min":"4096"}],"network_interface_count":[{"max":"4"}],"vcpu_count":[{"max":"8","min":"2"}]}`
	if string(got) != want {
		t.Fatalf("instance requirements = %s, want %s", got, want)
	}
}

func TestEcsNormalizeTimeouts(t *testing.T) {
	for _, tc := range []struct{ typ, before, after string }{
		{"aws_ecs_daemon", `{"create":null,"delete":null}`, `null`},
		{"aws_ecs_service", `{"create":null,"delete":"45m"}`, `{"create":null,"delete":"45m"}`},
		{"aws_ecs_service", `null`, `null`},
	} {
		r := terraformutils.NewSimpleResource("example", "example", tc.typ, "aws", nil)
		r.InstanceState.SetTypedAttributes(json.RawMessage(`{"timeouts":` + tc.before + `,"other":9007199254740993}`))
		r.Item = map[string]any{"tags_all": map[string]string{"owner": "test"}}
		g := EcsGenerator{}
		g.Resources = []terraformutils.Resource{r}
		if err := g.PostConvertHook(); err != nil {
			t.Fatal(err)
		}
		var attrs map[string]json.RawMessage
		if err := json.Unmarshal(r.InstanceState.TypedAttributes, &attrs); err != nil {
			t.Fatal(err)
		}
		if string(attrs["timeouts"]) != tc.after || string(attrs["other"]) != "9007199254740993" || !r.InstanceState.HasCurrentTypedAttributes() {
			t.Fatalf("unexpected %s state: %s", tc.typ, r.InstanceState.TypedAttributes)
		}
		if _, ok := r.Item["tags_all"]; ok {
			t.Fatal("computed tags_all must not be configured")
		}
	}
}

func TestEcsTaskSetImportID(t *testing.T) {
	if got, want := ecsTaskSetImportID("task-set-id", "service", "cluster"), "task-set-id,service,cluster"; got != want {
		t.Fatalf("ecsTaskSetImportID() = %q, want %q", got, want)
	}
}

func TestEcsResourceName(t *testing.T) {
	for _, suffix := range [][]string{nil, {"task-set"}} {
		left := ecsResourceName(append([]string{"team_a", "web"}, suffix...)...)
		right := ecsResourceName(append([]string{"team", "a_web"}, suffix...)...)
		if terraformutils.TfSanitize(left) == terraformutils.TfSanitize(right) {
			t.Fatal("ambiguous service or task set address")
		}
	}
	if got := ecsResourceName("cluster", "service"); got != "cluster_service" {
		t.Fatalf("unambiguous service address changed to %s", got)
	}
}

func TestEcsTaskDefinitionRevision(t *testing.T) {
	tests := []struct {
		name           string
		arn            string
		wantDefinition string
		wantRevision   int
		wantErr        string
	}{
		{
			name:           "valid",
			arn:            "arn:aws:ecs:us-east-1:123456789012:task-definition/example:42",
			wantDefinition: "task-definition/example",
			wantRevision:   42,
		},
		{
			name:    "missing revision",
			arn:     "task-definition/example",
			wantErr: "missing revision",
		},
		{
			name:    "non numeric revision",
			arn:     "arn:aws:ecs:us-east-1:123456789012:task-definition/example:not-a-number",
			wantErr: "parse ecs task definition revision",
		},
		{
			name:    "empty family",
			arn:     "arn:aws:ecs:us-east-1:123456789012:task-definition/:1",
			wantErr: "missing family",
		},
		{
			name:    "zero revision",
			arn:     "arn:aws:ecs:us-east-1:123456789012:task-definition/example:0",
			wantErr: "revision must be positive",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			definition, revision, err := ecsTaskDefinitionRevision(tt.arn)
			if tt.wantErr != "" {
				if err == nil {
					t.Fatal("expected error")
				}
				if !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("error = %q, want %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("expected no error: %v", err)
			}
			if definition != tt.wantDefinition {
				t.Fatalf("definition = %q, want %q", definition, tt.wantDefinition)
			}
			if revision != tt.wantRevision {
				t.Fatalf("revision = %d, want %d", revision, tt.wantRevision)
			}
		})
	}
}

func TestEcsCapacityProviderImportable(t *testing.T) {
	tests := []struct {
		name             string
		capacityProvider ecstypes.CapacityProvider
		want             bool
	}{
		{
			name: "auto scaling group provider",
			capacityProvider: ecstypes.CapacityProvider{
				Status:                   ecstypes.CapacityProviderStatusActive,
				AutoScalingGroupProvider: &ecstypes.AutoScalingGroupProvider{},
			},
			want: true,
		},
		{
			name: "managed instances provider",
			capacityProvider: ecstypes.CapacityProvider{
				Status:                   ecstypes.CapacityProviderStatusActive,
				ManagedInstancesProvider: &ecstypes.ManagedInstancesProvider{},
			},
			want: true,
		},
		{
			name: "provider being deleted",
			capacityProvider: ecstypes.CapacityProvider{
				Status:                   ecstypes.CapacityProviderStatusActive,
				UpdateStatus:             ecstypes.CapacityProviderUpdateStatusDeleteInProgress,
				AutoScalingGroupProvider: &ecstypes.AutoScalingGroupProvider{},
			},
		},
		{
			name:             "built in provider",
			capacityProvider: ecstypes.CapacityProvider{Status: ecstypes.CapacityProviderStatusActive},
			want:             false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ecsCapacityProviderImportable(tt.capacityProvider); got != tt.want {
				t.Fatalf("ecsCapacityProviderImportable() = %t, want %t", got, tt.want)
			}
		})
	}
}

func TestEcsServiceDetails(t *testing.T) {
	taskDefinition := "arn:aws:ecs:us-east-1:123456789012:task-definition/example:1"
	service, err := ecsServiceDetails(&ecs.DescribeServicesOutput{
		Services: []ecstypes.Service{
			{TaskDefinition: &taskDefinition},
		},
	}, "example")
	if err != nil {
		t.Fatalf("ecsServiceDetails returned error: %v", err)
	}
	if got := aws.ToString(service.TaskDefinition); got != taskDefinition {
		t.Fatalf("TaskDefinition = %q, want %q", got, taskDefinition)
	}
}

func TestEcsServiceDetailsReturnsFailureReason(t *testing.T) {
	_, err := ecsServiceDetails(&ecs.DescribeServicesOutput{
		Failures: []ecstypes.Failure{
			{
				Arn:    aws.String("arn:aws:ecs:us-east-1:123456789012:service/example-cluster/example-service"),
				Reason: aws.String("ACCESS_DENIED"),
			},
		},
	}, "example-service")
	if err == nil {
		t.Fatal("expected describe services failure error")
	}
	if !strings.Contains(err.Error(), "service example-service was not described: ACCESS_DENIED") {
		t.Fatalf("error = %q, want failure reason", err)
	}
}

func TestEcsServiceDetailsReturnsEmptyResponseError(t *testing.T) {
	_, err := ecsServiceDetails(nil, "example-service")
	if err == nil {
		t.Fatal("expected nil describe services response error")
	}
	if !strings.Contains(err.Error(), "empty describe services response") {
		t.Fatalf("error = %q, want empty response context", err)
	}
}

func TestEcsClusterNotFound(t *testing.T) {
	if !ecsClusterNotFound(&ecstypes.ClusterNotFoundException{}) {
		t.Fatal("ecsClusterNotFound() = false for ClusterNotFoundException, want true")
	}
	if ecsClusterNotFound(errors.New("boom")) {
		t.Fatal("ecsClusterNotFound() = true for generic error, want false")
	}
	if ecsClusterNotFound(nil) {
		t.Fatal("ecsClusterNotFound() = true for nil, want false")
	}
}

func TestEcsTaskSetScopeNotFound(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{name: "cluster missing", err: &ecstypes.ClusterNotFoundException{}, want: true},
		{name: "service missing", err: &ecstypes.ServiceNotFoundException{}, want: true},
		{name: "task set missing", err: &ecstypes.TaskSetNotFoundException{}, want: true},
		{name: "generic error", err: errors.New("boom"), want: false},
		{name: "nil", want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ecsTaskSetScopeNotFound(tt.err); got != tt.want {
				t.Fatalf("ecsTaskSetScopeNotFound() = %t, want %t", got, tt.want)
			}
		})
	}
}

func TestEcsTaskSetUnsupported(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{name: "invalid parameter", err: &ecstypes.InvalidParameterException{}, want: false},
		{name: "client exception", err: &ecstypes.ClientException{}, want: false},
		{name: "unsupported feature", err: &ecstypes.UnsupportedFeatureException{}, want: true},
		{name: "generic error", err: errors.New("boom"), want: false},
		{name: "nil", want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ecsTaskSetUnsupported(tt.err); got != tt.want {
				t.Fatalf("ecsTaskSetUnsupported() = %t, want %t", got, tt.want)
			}
		})
	}
}

func TestEcsTaskSetDiscoverySkipError(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{name: "scope missing", err: &ecstypes.ServiceNotFoundException{}, want: true},
		{name: "unsupported service", err: &ecstypes.UnsupportedFeatureException{}, want: true},
		{name: "generic error", err: errors.New("boom"), want: false},
		{name: "nil", want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ecsTaskSetDiscoverySkipError(tt.err); got != tt.want {
				t.Fatalf("ecsTaskSetDiscoverySkipError() = %t, want %t", got, tt.want)
			}
		})
	}
}
