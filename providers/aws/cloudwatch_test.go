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
	if want := []string{"orders", "daily", "daily/queue", "orders/daily", "orders/daily/queue", "orders"}; !slices.Equal(ids, want) {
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
	g.Filter = []terraformutils.ResourceFilter{{ServiceName: "cloudwatch_event_rule", FieldPath: "id", AcceptableValues: []string{"orders/webhook"}}}
	if err := g.createRules(svc, []string{"gone", "orders"}); err != nil {
		t.Fatal(err)
	}
	if len(g.Resources) != 2 || g.Resources[0].InstanceState.ID != "orders/webhook" || g.Resources[1].InstanceState.ID != "orders/webhook/plain" {
		t.Fatalf("unexpected inventory: %#v", g.Resources)
	}
	// Both arguments conflict with ones the provider read also returns.
	if !slices.Equal(g.Resources[0].IgnoreKeys, []string{"^is_enabled$", "^name_prefix$"}) {
		t.Fatalf("conflicting rule arguments kept: %v", g.Resources[0].IgnoreKeys)
	}
}

func TestEventBridgeParentFiltersKeepSelectedChildrenOfOtherParents(t *testing.T) {
	filter := func(kind, id string) terraformutils.ResourceFilter {
		return terraformutils.ResourceFilter{ServiceName: "cloudwatch_event_" + kind, FieldPath: "id", AcceptableValues: []string{id}}
	}
	for name, tc := range map[string]struct {
		filters []terraformutils.ResourceFilter
		want    []string
	}{
		"rule and target of another rule": {
			[]terraformutils.ResourceFilter{filter("rule", "orders/a"), filter("target", "orders/b/t")},
			[]string{"aws_cloudwatch_event_rule orders/a", "aws_cloudwatch_event_target orders/b/t"},
		},
		"bus and rule of the default bus": {
			[]terraformutils.ResourceFilter{filter("bus", "orders"), filter("rule", "a")},
			[]string{"aws_cloudwatch_event_rule a"},
		},
		"bus and target of the default bus": {
			[]terraformutils.ResourceFilter{filter("bus", "orders"), filter("target", "b/t")},
			[]string{"aws_cloudwatch_event_target b/t", "aws_cloudwatch_event_rule orders/a", "aws_cloudwatch_event_rule orders/b"},
		},
		"bus alone": {
			[]terraformutils.ResourceFilter{filter("bus", "orders")},
			[]string{
				"aws_cloudwatch_event_rule orders/a", "aws_cloudwatch_event_target orders/a/t",
				"aws_cloudwatch_event_rule orders/b", "aws_cloudwatch_event_target orders/b/t",
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			svc := eventsDiscovery(t, func(operation string, request eventRequest) (int, string) {
				if request.EventBusName == "unrelated" && tc.filters[0].ServiceName == "cloudwatch_event_bus" {
					t.Errorf("%s read a bus no filter names", operation)
				}
				if operation == "ListRules" {
					return 200, `{"Rules":[{"Name":"a"},{"Name":"b"}]}`
				}
				return 200, `{"Targets":[{"Id":"t"}]}`
			})
			g := &CloudWatchGenerator{}
			g.Filter = tc.filters
			if err := g.createRules(svc, []string{"default", "orders", "unrelated"}); err != nil {
				t.Fatal(err)
			}
			g.InitialCleanup()
			assertResourceIDs(t, g.Resources, tc.want...)
		})
	}
}
