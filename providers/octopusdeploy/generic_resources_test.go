// SPDX-License-Identifier: Apache-2.0

package octopusdeploy

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/OctopusDeploy/go-octopusdeploy/v2/pkg/core"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/zclconf/go-cty/cty"
)

func TestOctopusDeployDiscoverySeedsProviderReads(t *testing.T) {
	responses := map[string]string{
		"/api": `{
			"Application":"Octopus Deploy","Version":"2026.4.1","ApiVersion":"3.0.0",
			"InstallationId":"00000000-0000-0000-0000-000000000001",
			"Links":{"Self":"/api","Environments":"/api/environments{/id}","Projects":"/api/projects{/id}",
			"LibraryVariables":"/api/libraryvariablesets{/id}","ProjectTriggers":"/api/projecttriggers{/id}"}}`,
		"/api/spaces": `{
			"Items":[{"Id":"Spaces-1","IsDefault":true,"Name":"Default"}],"TotalResults":1,"Links":{}}`,
		"/api/Spaces-1/environments": `{"Items":[
			{"Id":"Environments-1","Name":"Dev","AllowDynamicInfrastructure":true,"UseGuidedFailure":false}],
			"Links":{"Page.Next":"/api/Spaces-1/environments-next"}}`,
		"/api/Spaces-1/environments-next": `{"Items":[{"Id":"Environments-2","Name":"Prod"}]}`,
		"/api/Spaces-1/lifecycles":        `{"Items":[{"Id":"Lifecycles-1","Name":"Release"}]}`,
		// core.PropertyValue.UnmarshalJSON treats a string as plain text and
		// an object such as {"HasValue":true} as a masked, sensitive value.
		"/api/projects/all": `[
			{"Id":"Projects-1","Name":"App","LifecycleId":"Lifecycles-1","ProjectGroupId":"ProjectGroups-1","ProjectConnectivityPolicy":{"SkipMachineBehavior":"None"},"Templates":[{"Name":"key","DefaultValue":"public"}]},
			{"Id":"Projects-2","Name":"Git","LifecycleId":"Lifecycles-1","ProjectGroupId":"ProjectGroups-1","IsVersionControlled":true},
			{"Id":"Projects-3","Name":"Masked","LifecycleId":"Lifecycles-1","ProjectGroupId":"ProjectGroups-1","Templates":[{"Name":"key","DefaultValue":{"HasValue":true}}]}]`,
		"/api/libraryvariablesets/all": `[
			{"Id":"LibraryVariableSets-1","SpaceId":"Spaces-1","Name":"General","ContentType":"Variables"},
			{"Id":"LibraryVariableSets-2","SpaceId":"Spaces-1","Name":"Module","ContentType":"ScriptModule"}]`,
		"/api/Spaces-1/projecttriggers": `{"Items":[
			{"Id":"ProjectTriggers-1","ProjectId":"Projects-1","Name":"Deploy","Action":{"ActionType":"AutoDeploy"},"Filter":{"FilterType":"MachineFilter"}},
			{"Id":"ProjectTriggers-2","ProjectId":"Projects-1","Name":"Feed","Action":{"ActionType":"CreateRelease"},"Filter":{"FilterType":"FeedFilter"}},
			{"Id":"ProjectTriggers-3","ProjectId":"Projects-1","Name":"Disabled","IsDisabled":true,"Action":{"ActionType":"AutoDeploy"},"Filter":{"FilterType":"MachineFilter"}}],
			"Links":{"Page.Next":"/api/Spaces-1/more"}}`,
		"/api/Spaces-1/more": `{"Items":[
			{"Id":"ProjectTriggers-4","ProjectId":"Projects-4","Name":"Deploy","Action":{"ActionType":"AutoDeploy"},"Filter":{"FilterType":"MachineFilter","EventGroups":["Machine"]}},
			{"Id":"ProjectTriggers-5","ProjectId":"Projects-4","Name":"Invalid","Action":{"ActionType":"AutoDeploy"},"Filter":{"FilterType":"MachineFilter","EventGroups":["Unsupported"]}}]}`,
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, ok := responses[strings.TrimSuffix(r.URL.Path, "/")]
		if r.Method != http.MethodGet || !ok {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, body)
	}))
	defer server.Close()
	var provider OctopusDeployProvider
	if err := provider.Init([]string{server.URL, "API-FIXTURE"}); err != nil {
		t.Fatal(err)
	}
	discover := func(service string, count int) []terraformutils.Resource {
		t.Helper()
		if err := provider.InitService(service, false); err != nil {
			t.Fatal(err)
		}
		if err := provider.GetService().InitResources(); err != nil {
			t.Fatal(err)
		}
		resources := provider.GetService().GetResources()
		if len(resources) != count {
			t.Fatalf("%s returned %d resources, want %d", service, len(resources), count)
		}
		return resources
	}
	environments := discover("environments", 2)
	if environments[1].InstanceState.ID != "Environments-2" {
		t.Fatal("missing environment from second page")
	}
	env := environments[0].InstanceState.Attributes
	if env["allow_dynamic_infrastructure"] != "true" || env["use_guided_failure"] != "false" {
		t.Fatalf("environment prior state = %v", env)
	}
	if lifecycle := discover("lifecycles", 1)[0]; lifecycle.InstanceState.ID != "Lifecycles-1" {
		t.Fatal("missing lifecycle from the default space")
	}
	set := discover("libraryvariablesets", 1)[0].InstanceState
	if set.ID != "LibraryVariableSets-1" || set.Attributes["space_id"] != "Spaces-1" {
		t.Fatalf("unexpected variable set %q in %q", set.ID, set.Attributes["space_id"])
	}
	project := discover("projects", 1)[0]
	if project.InstanceState.ID != "Projects-1" || project.InstanceState.Attributes["connectivity_policy.#"] != "1" {
		t.Fatal("expected only the database-backed project with a seeded connectivity policy")
	}
	var ignored []*regexp.Regexp
	for _, pattern := range project.IgnoreKeys {
		ignored = append(ignored, regexp.MustCompile(pattern))
	}
	attrs := map[string]string{"discrete_channel_release": "true", "is_discrete_channel_release": "true", "auto_create_release": "true"}
	schema := cty.Object(map[string]cty.Type{"discrete_channel_release": cty.Bool, "is_discrete_channel_release": cty.Bool, "auto_create_release": cty.Bool})
	if err := project.ParseTFstate(terraformutils.NewFlatmapParser(attrs, ignored, nil), schema); err != nil {
		t.Fatal(err)
	}
	if len(project.Item) != 1 || project.Item["is_discrete_channel_release"] != "true" {
		t.Fatalf("expected only the current channel setting, got %v", project.Item)
	}
	triggers := discover("projecttriggers", 2)
	if triggers[0].ResourceName == triggers[1].ResourceName {
		t.Fatal("same-name triggers in different projects share an address")
	}
	for i, suffix := range []string{"1", "4"} {
		state := triggers[i].InstanceState
		if state.ID != "ProjectTriggers-"+suffix || state.Attributes["project_id"] != "Projects-"+suffix {
			t.Fatalf("unexpected trigger %q in project %q", state.ID, state.Attributes["project_id"])
		}
	}
}

func TestOctopusDeployDiscoveryPageFailure(t *testing.T) {
	for _, mode := range []string{"forbidden", "empty forbidden", "cancel", "no default space"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch strings.TrimSuffix(r.URL.Path, "/") {
				case "/api":
					fmt.Fprint(w, `{"Links":{"Self":"/api"}}`)
				case "/api/spaces":
					fmt.Fprintf(w, `{"Items":[{"Id":"Spaces-23","Name":"Default","IsDefault":%t}],"TotalResults":1}`, mode != "no default space")
				case "/api/Spaces-23/lifecycles":
					fmt.Fprint(w, `{"Items":[{"Id":"Lifecycles-1","Name":"Release"}],"Links":{"Page.Next":"/api/Spaces-23/next"}}`)
				case "/api/Spaces-23/next":
					if mode == "cancel" {
						cancel()
						select {
						case <-r.Context().Done():
						case <-time.After(5 * time.Second):
							t.Error("second page request was not cancelled")
						}
						return
					}
					w.WriteHeader(http.StatusForbidden)
					if mode == "forbidden" {
						fmt.Fprint(w, `{"ErrorMessage":"denied"}`)
					}
				default:
					t.Errorf("unexpected path %s", r.URL.Path)
					http.NotFound(w, r)
				}
			}))
			defer server.Close()
			g := GenericGenerator{APIService: "lifecycles"}
			g.SetArgs(map[string]interface{}{"address": server.URL, "api_key": "API-FIXTURE"})
			err := g.InitResourcesContext(ctx)
			if len(g.Resources) != 0 {
				t.Fatal("published incomplete lifecycle inventory")
			}
			switch mode {
			case "cancel":
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("expected cancellation, got %v", err)
				}
			case "forbidden", "empty forbidden":
				if apiErr, ok := errors.AsType[*core.APIError](err); !ok || apiErr.StatusCode != http.StatusForbidden {
					t.Fatalf("expected SDK permission error, got %v", err)
				}
			case "no default space":
				if err == nil || !strings.Contains(err.Error(), "no default space") {
					t.Fatalf("expected missing space error, got %v", err)
				}
			}
		})
	}
}

func TestOctopusDeployLifecycleRetentionConfiguration(t *testing.T) {
	count := map[string]interface{}{"strategy": "Count", "unit": "Days", "quantity_to_keep": "7"}
	forever := map[string]interface{}{"strategy": "Forever", "unit": "Items", "quantity_to_keep": "0"}
	inherited := map[string]interface{}{"strategy": "Default", "unit": "Items", "quantity_to_keep": "0"}
	resource := terraformutils.NewSimpleResource("Lifecycles-1", "example", "octopusdeploy_lifecycle", "octopusdeploy", nil)
	resource.Item = map[string]interface{}{
		"release_retention_with_strategy":  []interface{}{count},
		"tentacle_retention_with_strategy": []interface{}{forever},
		"phase": []interface{}{map[string]interface{}{
			"release_retention_with_strategy": []interface{}{inherited},
		}},
	}
	var generator GenericGenerator
	generator.Resources = []terraformutils.Resource{resource}
	if err := generator.PostConvertHook(); err != nil {
		t.Fatal(err)
	}
	if count["unit"] != "Days" || count["quantity_to_keep"] != "7" {
		t.Fatalf("count-based retention was changed: %v", count)
	}
	if len(forever) != 1 || forever["strategy"] != "Forever" || len(inherited) != 1 || inherited["strategy"] != "Default" {
		t.Fatalf("non-count retention must specify only its strategy: %v, %v", forever, inherited)
	}
}

func TestOctopusDeployRejectsUnrecoverableResources(t *testing.T) {
	var provider OctopusDeployProvider
	for service, reason := range map[string]string{"accounts": "type-specific", "feeds": "type-specific", "certificates": "certificate_data"} {
		if err := provider.InitService(service, false); err == nil || !strings.Contains(err.Error(), reason) {
			t.Errorf("%s: expected diagnostic containing %q, got %v", service, reason, err)
		}
	}
}
