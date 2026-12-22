// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/service/cloudwatchevents"
	"github.com/chenrui333/terraformer/terraformutils"
)

func TestCloudWatchEventRuleImportID(t *testing.T) {
	tests := []struct {
		name         string
		eventBusName string
		ruleName     string
		want         string
	}{
		{name: "default bus", eventBusName: defaultEventBusName, ruleName: "daily", want: "daily"},
		{name: "empty bus", eventBusName: "", ruleName: "daily", want: "daily"},
		{name: "custom bus", eventBusName: "orders", ruleName: "daily", want: "orders/daily"},
		{name: "partner bus", eventBusName: "aws.partner/example.com/source", ruleName: "daily", want: "aws.partner/example.com/source/daily"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := cloudwatchEventRuleImportID(tt.eventBusName, tt.ruleName); got != tt.want {
				t.Fatalf("cloudwatchEventRuleImportID() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestCloudWatchEventTargetImportID(t *testing.T) {
	tests := []struct {
		name         string
		eventBusName string
		ruleName     string
		targetID     string
		want         string
	}{
		{name: "default bus", eventBusName: defaultEventBusName, ruleName: "daily", targetID: "target", want: "daily/target"},
		{name: "empty bus", eventBusName: "", ruleName: "daily", targetID: "target", want: "daily/target"},
		{name: "custom bus", eventBusName: "orders", ruleName: "daily", targetID: "target", want: "orders/daily/target"},
		{name: "partner bus", eventBusName: "aws.partner/example.com/source", ruleName: "daily", targetID: "target", want: "aws.partner/example.com/source/daily/target"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := cloudwatchEventTargetImportID(tt.eventBusName, tt.ruleName, tt.targetID); got != tt.want {
				t.Fatalf("cloudwatchEventTargetImportID() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestCloudWatchEventResourceName(t *testing.T) {
	tests := []struct {
		name  string
		parts []string
		want  string
	}{
		{name: "default bus omitted", parts: []string{defaultEventBusName, "daily"}, want: "daily"},
		{name: "default rule name preserved", parts: []string{defaultEventBusName, defaultEventBusName}, want: "default"},
		{name: "default target ID preserved", parts: []string{defaultEventBusName, "daily", defaultEventBusName}, want: "daily_default"},
		{name: "custom bus included", parts: []string{"orders", "daily"}, want: "orders_daily"},
		{name: "empty parts omitted", parts: []string{"", "orders", "", "daily"}, want: "orders_daily"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := cloudwatchEventResourceName(tt.parts...); got != tt.want {
				t.Fatalf("cloudwatchEventResourceName() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestCloudWatchCompositeAlarmResourceType(t *testing.T) {
	alarmName := "high-level-alarm"
	resource := terraformutils.NewSimpleResource(
		alarmName, alarmName, "aws_cloudwatch_composite_alarm", "aws", cloudwatchAllowEmptyValues)

	if got := resource.InstanceState.ID; got != alarmName {
		t.Fatalf("resource ID = %q, want %q", got, alarmName)
	}
	if got := resource.InstanceInfo.Type; got != "aws_cloudwatch_composite_alarm" {
		t.Fatalf("resource type = %q, want %q", got, "aws_cloudwatch_composite_alarm")
	}
}

type eventRequest struct {
	EventBusName, Rule, NextToken string
}

func eventsDiscovery(t *testing.T, respond func(operation string, request eventRequest) (int, string)) *cloudwatchevents.Client {
	t.Helper()
	service := discoveryService(func(r *http.Request) (*http.Response, error) {
		var request eventRequest
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Fatal(err)
		}
		status, body := respond(strings.TrimPrefix(r.Header.Get("X-Amz-Target"), "AWSEvents."), request)
		return sqsDiscoveryResponse(status, body)
	})
	config, err := service.generateConfig()
	if err != nil {
		t.Fatal(err)
	}
	return cloudwatchevents.NewFromConfig(config)
}

func TestEventBridgeDiscoveryRejectsPartialInventory(t *testing.T) {
	responses := map[string]string{
		"ListEventBuses":      `{"EventBuses":[{"Name":"default"},{"Name":"orders"}]}`,
		"ListRules":           `{"Rules":[{"Name":"daily"}]}`,
		"ListTargetsByRule":   `{"Targets":[{"Id":"queue"}]}`,
		"ListArchives":        `{"Archives":[{"ArchiveName":"orders","State":"ENABLED"},{"ArchiveName":"new","State":"CREATING"}]}`,
		"ListApiDestinations": `{"ApiDestinations":[]}`,
	}
	for denied := range responses {
		for _, body := range []string{`{"__type":"AccessDeniedException","message":"denied"}`, `{"NextToken":"again"}`} {
			svc := eventsDiscovery(t, func(operation string, request eventRequest) (int, string) {
				// Only the custom bus fails, which discovery used to ignore.
				if operation == denied && (request.EventBusName == "" || request.EventBusName == "orders") {
					if strings.Contains(body, "NextToken") {
						return 200, body
					}
					return 400, body
				}
				return 200, responses[operation]
			})
			if err := (&CloudWatchGenerator{}).createEventResources(svc); err == nil {
				t.Errorf("%s returning %s was ignored", denied, body)
			}
		}
	}
	g := &CloudWatchGenerator{}
	if err := g.createEventResources(eventsDiscovery(t, func(operation string, _ eventRequest) (int, string) {
		return 200, responses[operation]
	})); err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, resource := range g.Resources {
		ids = append(ids, resource.InstanceState.ID)
	}
	if want := []string{"orders", "daily/queue", "daily", "orders/daily/queue", "orders/daily", "orders"}; !slices.Equal(ids, want) {
		t.Fatalf("IDs = %v, want %v", ids, want)
	}
}

func TestEventBridgeRulesSkipManagedAndSecretTargets(t *testing.T) {
	svc := eventsDiscovery(t, func(operation string, request eventRequest) (int, string) {
		switch {
		case operation == "ListRules" && request.EventBusName == "gone":
			return 400, `{"__type":"ResourceNotFoundException","message":"Event bus gone does not exist."}`
		case operation == "ListRules":
			return 200, `{"Rules":[{"Name":"Events-Archive-orders","ManagedBy":"prod.vhs.events.aws.internal"},{"Name":"webhook"},{"Name":"other"}]}`
		case operation == "ListTargetsByRule" && request.Rule == "webhook":
			return 200, `{"Targets":[{"Id":"secret","HttpParameters":{"HeaderParameters":{"X-Api-Key":"value"}}},{"Id":"plain","HttpParameters":{"HeaderParameters":{"X-Source":"orders"}}}]}`
		}
		t.Errorf("unexpected %s for rule %q", operation, request.Rule)
		return 400, `{}`
	})
	g := &CloudWatchGenerator{}
	g.Filter = []terraformutils.ResourceFilter{
		{ServiceName: "cloudwatch_event_rule", FieldPath: "id", AcceptableValues: []string{"orders/webhook"}},
		{ServiceName: "cloudwatch_event_target", FieldPath: "id", AcceptableValues: []string{"gone/webhook/plain", "orders/webhook/plain"}},
	}
	if err := g.createRules(svc, []string{"gone", "orders"}); err != nil {
		t.Fatal(err)
	}
	assertResourceIDs(t, g.Resources, "aws_cloudwatch_event_target orders/webhook/plain", "aws_cloudwatch_event_rule orders/webhook")
	// Both arguments conflict with ones the provider read also returns.
	if !slices.Equal(g.Resources[1].IgnoreKeys, []string{"^is_enabled$", "^name_prefix$"}) {
		t.Fatalf("conflicting rule arguments kept: %v", g.Resources[1].IgnoreKeys)
	}
}

func TestEventBridgeTypedFiltersReadOnlySelectedTypes(t *testing.T) {
	responses := map[string]string{
		"ListEventBuses":      `{"EventBuses":[{"Name":"default","Policy":"{}"},{"Name":"orders","Policy":"{}"}]}`,
		"ListRules":           `{"Rules":[{"Name":"a"},{"Name":"b"}]}`,
		"ListTargetsByRule":   `{"Targets":[{"Id":"t"}]}`,
		"ListArchives":        `{"Archives":[{"ArchiveName":"replay","State":"ENABLED"}]}`,
		"ListApiDestinations": `{"ApiDestinations":[{"Name":"audit","InvocationEndpoint":"https://example.test/events"}]}`,
	}
	const buses, rules, targets = "ListEventBuses", "ListRules", "ListTargetsByRule"
	for name, tc := range map[string]struct {
		filters []string
		reads   []string
		want    []string
	}{
		"rule": {
			[]string{"aws_cloudwatch_event_rule=a"}, []string{buses, rules + " default"},
			[]string{"aws_cloudwatch_event_rule a"},
		},
		"rule by field": {
			[]string{"Type=cloudwatch_event_rule;Name=state;Value=ENABLED"}, []string{buses, rules + " default", rules + " orders"},
			[]string{"aws_cloudwatch_event_rule a", "aws_cloudwatch_event_rule b", "aws_cloudwatch_event_rule orders/a", "aws_cloudwatch_event_rule orders/b"},
		},
		"target": {
			[]string{"cloudwatch_event_target=orders/b/t"}, []string{buses, rules + " orders", targets + " orders b"},
			[]string{"aws_cloudwatch_event_target orders/b/t"},
		},
		"rule and target of another rule": {
			[]string{"cloudwatch_event_rule=a", "cloudwatch_event_target=orders/b/t"},
			[]string{buses, rules + " default", rules + " orders", targets + " orders b"},
			[]string{"aws_cloudwatch_event_rule a", "aws_cloudwatch_event_target orders/b/t"},
		},
		"bus and rule of another bus": {
			[]string{"cloudwatch_event_bus=orders", "cloudwatch_event_rule=a"}, []string{buses, rules + " default"},
			[]string{"aws_cloudwatch_event_bus orders", "aws_cloudwatch_event_rule a"},
		},
		"bus policy": {
			[]string{"cloudwatch_event_bus_policy=orders"}, []string{buses},
			[]string{"aws_cloudwatch_event_bus_policy orders"},
		},
		"archive": {
			[]string{"cloudwatch_event_archive=replay"}, []string{"ListArchives"},
			[]string{"aws_cloudwatch_event_archive replay"},
		},
		"API destination": {
			[]string{"cloudwatch_event_api_destination=audit"}, []string{"ListApiDestinations"},
			[]string{"aws_cloudwatch_event_api_destination audit"},
		},
		"alarm": {[]string{"cloudwatch_metric_alarm=cpu"}, nil, nil},
		"any type by ID": {
			[]string{"Name=id;Value=orders/b/t"},
			[]string{buses, rules + " orders", targets + " orders b", "ListArchives", "ListApiDestinations"},
			[]string{"aws_cloudwatch_event_target orders/b/t"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			var reads []string
			svc := eventsDiscovery(t, func(operation string, request eventRequest) (int, string) {
				read := strings.TrimSpace(strings.Join([]string{operation, request.EventBusName, request.Rule}, " "))
				reads = append(reads, read)
				if !slices.Contains(tc.reads, read) {
					return 400, `{"__type":"AccessDeniedException","message":"denied"}`
				}
				return 200, responses[operation]
			})
			g := &CloudWatchGenerator{}
			if err := g.ParseFilters(tc.filters); err != nil {
				t.Fatal(err)
			}
			if err := g.createEventResources(svc); err != nil {
				t.Fatalf("read a type no filter selects: %v", err)
			}
			if !slices.Equal(reads, tc.reads) {
				t.Fatalf("reads = %q, want %q", reads, tc.reads)
			}
			g.InitialCleanup()
			assertResourceIDs(t, g.Resources, tc.want...)
		})
	}
}
