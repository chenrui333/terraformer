// SPDX-License-Identifier: Apache-2.0

package datadog

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/DataDog/datadog-api-client-go/v2/api/datadog"
	"github.com/DataDog/datadog-api-client-go/v2/api/datadogV2"
	"github.com/chenrui333/terraformer/terraformutils"
)

func TestDefinitionWildcardOwnership(t *testing.T) {
	for _, tc := range []struct {
		name                           string
		requested, excluded, raw, want []string
	}{
		{"defaults", nil, nil, nil, []string{"dashboard", "monitor", "role", "downtime_schedule", "powerpack"}},
		{"explicit", []string{"dashboard_json"}, nil, nil, []string{"dashboard_json", "monitor", "role", "downtime_schedule", "powerpack"}},
		{"alternate", nil, []string{"dashboard"}, nil, []string{"dashboard_v2", "monitor", "role", "downtime_schedule", "powerpack"}},
		{"typed", nil, nil, []string{"datadog_dashboard_json=abc", "monitor_json=1"}, []string{"dashboard_json", "monitor_json", "role", "downtime_schedule", "powerpack"}},
		{"excluded filter", nil, []string{"monitor_json"}, []string{"monitor_json=1"}, []string{"dashboard", "role", "downtime_schedule", "powerpack"}},
		{"typed powerpack", nil, nil, []string{"powerpack_v2=abc", "monitor=1"}, []string{"dashboard", "monitor", "role", "downtime_schedule", "powerpack_v2"}},
		{"legacy downtime", []string{"downtime"}, nil, nil, []string{"dashboard", "monitor", "role", "downtime", "powerpack"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			filters, err := terraformutils.ParseFilters(tc.raw)
			if err != nil {
				t.Fatal(err)
			}
			catalog := []string{"dashboard", "dashboard_v2", "dashboard_json", "monitor", "monitor_json", "role", "downtime", "downtime_schedule", "powerpack", "powerpack_v2"}
			got := WildcardServices(catalog, append(tc.requested, "*"), tc.excluded, filters)
			got = slices.DeleteFunc(got, func(s string) bool { return slices.Contains(tc.excluded, s) })
			if !slices.Equal(got, tc.want) {
				t.Fatalf("wildcard selected %v, want %v", got, tc.want)
			}
		})
	}
}

func TestDefinitionPlanOwnership(t *testing.T) {
	p := &DatadogProvider{}
	for _, family := range definitionFamilies {
		if family[0] == "downtime_schedule" {
			continue // never coexist, see TestDowntimeServicesAreExclusive
		}
		for _, name := range family[1:] {
			row := func(name, id string) terraformutils.Resource {
				return terraformutils.NewSimpleResource(id, name, "datadog_"+name, "datadog", nil)
			}
			plan := map[string][]terraformutils.Resource{family[0]: {row(family[0], "123")}, name: {row(name, "123")}}
			if err := p.ValidateImportPlan(plan); err == nil {
				t.Fatalf("accepted duplicate %s ownership", name)
			}
			plan[name] = []terraformutils.Resource{row(name, "456")}
			if err := p.ValidateImportPlan(plan); err != nil {
				t.Fatal(err)
			}
			plan["role"] = plan[name]
			delete(plan, name)
			if err := p.ValidateImportPlan(plan); err == nil {
				t.Fatalf("accepted regrouped %s", name)
			}
		}
	}
}

func TestDefinitionDiscoveryIntersection(t *testing.T) {
	calls := 0
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/monitor/2":
			_, _ = fmt.Fprint(w, `{"id":2,"type":"synthetics alert","query":"synthetics query"}`)
		case "/api/v1/dashboard/abc":
			_, _ = fmt.Fprint(w, `{"id":"different","layout_type":"ordered","title":"Fixture","widgets":[]}`)
		case "/api/v2/powerpacks/p2":
			_, _ = fmt.Fprint(w, `{"data":{"id":"p2","type":"powerpack"}}`)
		default:
			t.Errorf("unexpected request %s", r.URL)
			http.NotFound(w, r)
		}
	}))
	defer s.Close()
	for _, tc := range []struct {
		name      string
		raw       []string
		wantCalls int
		wantErr   bool
		wantFound int
	}{
		{"monitor", []string{"monitor=1:2:2", "Name=id;Value=2:3"}, 1, false, 0},
		{"monitor_json", []string{"monitor_json=2", "monitor_json=3"}, 0, false, 0},
		{"dashboard", []string{"dashboard_json=abc"}, 0, false, 0},
		{"dashboard_v2", []string{"dashboard_v2=a", "dashboard_v2=b"}, 0, false, 0},
		{"dashboard_json", []string{"datadog_dashboard_json=abc"}, 1, true, 0},
		{"powerpack", []string{"powerpack=p1:p2", "Name=id;Value=p2:p3"}, 1, false, 1},
		{"powerpack", []string{"powerpack=p1", "powerpack=p2"}, 0, false, 0},
		{"powerpack", []string{"datadog_powerpack_v2=p2"}, 0, false, 0},
		{"powerpack_v2", []string{"powerpack=p2", "powerpack_v2=p2"}, 1, false, 1},
	} {
		g := (&DatadogProvider{}).GetSupportedService()[tc.name]
		g.SetArgs(newDashboardingTestService(s, nil).Args)
		if err := g.ParseFilters(tc.raw); err != nil {
			t.Fatal(err)
		}
		calls = 0
		err := g.InitResources()
		if (err != nil) != tc.wantErr || len(g.GetResources()) != tc.wantFound || calls != tc.wantCalls {
			t.Fatalf("%s: calls=%d resources=%d err=%v", tc.name, calls, len(g.GetResources()), err)
		}
	}
}

func TestDowntimeServicesAreExclusive(t *testing.T) {
	p := &DatadogProvider{}
	if err := p.ValidateImport([]string{"downtime", "monitor", "downtime_schedule"}); err == nil {
		t.Error("accepted both downtime services")
	}
	for _, name := range []string{"downtime", "downtime_schedule"} {
		if err := p.ValidateImport([]string{name, "monitor"}); err != nil {
			t.Error(err)
		}
	}
	// The same downtime has a different ID in each API.
	plan := map[string][]terraformutils.Resource{
		"downtime":          {terraformutils.NewSimpleResource("123", "a", "datadog_downtime", "datadog", nil)},
		"downtime_schedule": {terraformutils.NewSimpleResource("00000000-0000-4000-8000-000000000123", "b", "datadog_downtime_schedule", "datadog", nil)},
	}
	if err := p.ValidateImportPlan(plan); err == nil {
		t.Error("accepted both downtime representations")
	}
	delete(plan, "downtime")
	if err := p.ValidateImportPlan(plan); err != nil {
		t.Error(err)
	}
}

// Both services list the same API. A plan from an older version can have an
// account in both.
func TestServiceAccountHasOneOwner(t *testing.T) {
	account := datadogV2.NewUser()
	account.SetId("account")
	account.SetAttributes(datadogV2.UserAttributes{ServiceAccount: datadog.PtrBool(true)})
	person := datadogV2.NewUser()
	person.SetId("person")
	users := (&UserGenerator{}).createResources([]datadogV2.User{*account, *person})
	if len(users) != 1 || users[0].InstanceState.ID != "person" {
		t.Errorf("users = %v", users)
	}
	plan := map[string][]terraformutils.Resource{
		"user":            {terraformutils.NewSimpleResource("account", "a", "datadog_user", "datadog", nil)},
		"service_account": {terraformutils.NewSimpleResource("account", "b", "datadog_service_account", "datadog", nil)},
	}
	p := &DatadogProvider{}
	if err := p.ValidateImportPlan(plan); err == nil {
		t.Error("accepted two owners of one account")
	}
	// Terraform publishes the state, not the ID that the check reads first.
	flat, typed := plan["user"][0].InstanceState, plan["service_account"][0].InstanceState
	flat.ID, typed.ID, flat.Attributes["id"] = "other", "account", "account"
	if err := p.ValidateImportPlan(plan); err == nil {
		t.Error("accepted another ID in the flat state")
	}
	flat.ID, typed.ID, typed.TypedAttributes = "account", "other", []byte(`{"id":"account"}`)
	if err := p.ValidateImportPlan(plan); err == nil {
		t.Error("accepted another ID in the typed state")
	}
	typed.ID, typed.TypedAttributes = "robot", []byte(`{"id":"robot"}`)
	typed.Attributes["id"] = "robot"
	if err := p.ValidateImportPlan(plan); err != nil {
		t.Error(err)
	}
	plan["user"] = users
	if err := p.ValidateImportPlan(plan); err != nil {
		t.Error(err)
	}
	// Both stay in a wildcard import.
	if got := WildcardServices([]string{"service_account", "user"}, nil, nil, nil); len(got) != 2 {
		t.Errorf("wildcard services = %v", got)
	}
}
