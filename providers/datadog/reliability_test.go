// SPDX-License-Identifier: Apache-2.0

package datadog

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

func TestSLOAndSyntheticsReadEveryPage(t *testing.T) {
	const total = 1003
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		query := r.URL.Query()
		first, size := 0, 0
		key, id := "data", "id"
		switch r.URL.Path {
		case "/api/v1/slo":
			size, _ = strconv.Atoi(query.Get("limit"))
			first, _ = strconv.Atoi(query.Get("offset"))
		case "/api/v1/synthetics/tests":
			size, _ = strconv.Atoi(query.Get("page_size"))
			number, _ := strconv.Atoi(query.Get("page_number"))
			first, key, id = number*size, "tests", "public_id"
		default:
			t.Errorf("unexpected request %s", r.URL)
		}
		if size == 0 {
			t.Errorf("unpaged request %s", r.URL)
		}
		items := []map[string]any{}
		for i := first; i < min(first+size, total); i++ {
			items = append(items, map[string]any{id: fmt.Sprintf("item-%d", i), "name": "fixture", "type": "metric", "thresholds": []any{}})
		}
		if err := json.NewEncoder(w).Encode(map[string]any{key: items}); err != nil {
			t.Error(err)
		}
	}))
	defer server.Close()
	service := DatadogService{Service: terraformutils.Service{Args: map[string]interface{}{
		"auth": context.Background(), "datadogClient": newTeamRelationshipTestClient(server),
	}}}
	slos := &ServiceLevelObjectiveGenerator{DatadogService: service}
	tests := &SyntheticsTestGenerator{DatadogService: service}
	for _, g := range []terraformutils.ServiceGenerator{slos, tests} {
		if err := g.InitResources(); err != nil {
			t.Fatal(err)
		}
		seen := map[string]bool{}
		for _, r := range g.GetResources() {
			seen[r.InstanceState.ID] = true
		}
		if len(seen) != total || !seen["item-1002"] {
			t.Errorf("%T found %d of %d objects", g, len(seen), total)
		}
	}
}

func TestFinishedDowntimesAreNotImported(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"data":[
			{"id":"ended","type":"downtime","attributes":{"status":"ended"}},
			{"id":"canceled","type":"downtime","attributes":{"status":"canceled"}},
			{"id":"active","type":"downtime","attributes":{"status":"active"}},
			{"id":"scheduled","type":"downtime","attributes":{"status":"scheduled"}}]}`)
	}))
	defer server.Close()
	g := &DowntimeScheduleGenerator{DatadogService: DatadogService{Service: terraformutils.Service{Args: map[string]interface{}{
		"auth": context.Background(), "datadogClient": newTeamRelationshipTestClient(server),
	}}}}
	if err := g.InitResources(); err != nil {
		t.Fatal(err)
	}
	if len(g.Resources) != 2 || g.Resources[0].InstanceState.ID != "active" || g.Resources[1].InstanceState.ID != "scheduled" {
		t.Fatalf("imported downtime history: %v", g.Resources)
	}
}

func TestCanceledDowntimesAreNotImported(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `[{"id":1,"canceled":null},{"id":2,"canceled":1893450000},{"id":3},
			{"id":4,"canceled":1893450000,"active_child":{"id":40,"canceled":null}},
			{"id":5,"canceled":null,"active_child":{"id":50,"canceled":1893450000}}]`)
	}))
	defer server.Close()
	g := &DowntimeGenerator{DatadogService: DatadogService{Service: terraformutils.Service{Args: map[string]interface{}{
		"auth": context.Background(), "datadogClient": newTeamRelationshipTestClient(server),
	}}}}
	if err := g.InitResources(); err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, r := range g.Resources {
		ids = append(ids, r.InstanceState.ID)
	}
	// The provider reads the active child of a recurring downtime first.
	if want := []string{"1", "3", "4"}; !slices.Equal(ids, want) {
		t.Fatalf("got the downtimes %v, want %v", ids, want)
	}
}

// A canceled downtime is not missing. The report counts it, and says if a filter
// named it.
func TestCanceledDowntimesAreReported(t *testing.T) {
	for _, tc := range []struct {
		filters  []string
		requests string
		kept     int
		named    bool
	}{
		{[]string{"downtime=2"}, "/api/v1/downtime/2", 0, true},
		{[]string{"downtime=1:2"}, "/api/v1/downtime/1 /api/v1/downtime/2", 1, true},
		{nil, "/api/v1/downtime", 1, false},
	} {
		var requests []string
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			requests = append(requests, r.URL.Path)
			w.Header().Set("Content-Type", "application/json")
			body := map[string]string{"/api/v1/downtime/1": `{"id":1}`, "/api/v1/downtime/2": `{"id":2,"canceled":1893450000}`}
			body["/api/v1/downtime"] = "[" + body["/api/v1/downtime/1"] + "," + body["/api/v1/downtime/2"] + "]"
			fmt.Fprint(w, body[r.URL.Path])
		}))
		defer server.Close()
		g := &DowntimeGenerator{}
		terraformutils.ConfigureService(g, "downtime", false, "datadog")
		g.SetArgs(map[string]interface{}{"auth": context.Background(), "datadogClient": newTeamRelationshipTestClient(server)})
		if err := g.ParseFilters(tc.filters); err != nil {
			t.Fatal(err)
		}
		report := importreport.New()
		report.BeginScope("datadog", 1, importreport.Output{})
		skips := report.RecognizeService("downtime")
		g.CollectSkips(skips)
		check := terraformutils.NewFilterCheck(tc.filters, g)
		if err := g.InitResources(); err != nil {
			t.Fatal(err)
		}
		check.Discovered(g, skips)
		g.InitialCleanup()
		check.Kept(g)
		report.Requested("downtime", check.Requests(), check.Types())
		report.ServiceDiscovered("downtime", len(tc.filters), len(g.Resources))
		outcome := report.Outcome(importreport.Options{Strict: true})
		if strings.Join(requests, " ") != tc.requests || len(g.Resources) != tc.kept || outcome.NotFound != 0 {
			t.Errorf("%v: %d downtimes, %d not found, requests %v", tc.filters, len(g.Resources), outcome.NotFound, requests)
		}
		if all := skips.All(); len(all) != 1 || all[0].Reason != importreport.ReasonDeleted || all[0].Requested != tc.named {
			t.Errorf("%v: skips = %+v", tc.filters, all)
		}
	}
}

func TestUnsetLimitsAreOmitted(t *testing.T) {
	index := terraformutils.NewSimpleResource("main", "main", "datadog_logs_index", "datadog", nil)
	index.Item = map[string]interface{}{"daily_limit": "0", "daily_limit_warning_threshold_percentage": "0", "retention_days": "15"}
	logs := &LogsIndexGenerator{}
	logs.Resources = []terraformutils.Resource{index}
	if err := logs.PostConvertHook(); err != nil {
		t.Fatal(err)
	}
	if want := map[string]interface{}{"retention_days": "15"}; !reflect.DeepEqual(index.Item, want) {
		t.Errorf("index = %v", index.Item)
	}
	slo := terraformutils.NewSimpleResource("slo", "slo", "datadog_service_level_objective", "datadog", nil)
	slo.Item = map[string]interface{}{"warning_threshold": "0", "thresholds": []interface{}{
		map[string]interface{}{"target": "99", "warning": "0"}, map[string]interface{}{"target": "99", "warning": "99.5"},
	}}
	objectives := &ServiceLevelObjectiveGenerator{}
	objectives.Resources = []terraformutils.Resource{slo}
	if err := objectives.PostConvertHook(); err != nil {
		t.Fatal(err)
	}
	if want := map[string]interface{}{"thresholds": []interface{}{
		map[string]interface{}{"target": "99"}, map[string]interface{}{"target": "99", "warning": "99.5"},
	}}; !reflect.DeepEqual(slo.Item, want) {
		t.Errorf("objective = %v", slo.Item)
	}
}
