// SPDX-License-Identifier: Apache-2.0

package grafana

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils"
)

func searchProvider(t *testing.T, handler http.HandlerFunc) *GrafanaProvider {
	t.Helper()
	s := httptest.NewServer(handler)
	t.Cleanup(s.Close)
	t.Setenv("GRAFANA_URL", s.URL+"/stack")
	t.Setenv("GRAFANA_AUTH", "test-only")
	t.Setenv("GRAFANA_ORG_ID", "42")
	p := &GrafanaProvider{}
	if err := p.Init(nil); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestGrafanaSearch(t *testing.T) {
	for service, kind := range map[string]string{"grafana_folder": "dash-folder", "grafana_dashboard": "dash-db"} {
		t.Run(service, func(t *testing.T) {
			p := searchProvider(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/stack/api/search" || r.URL.Query().Get("type") != kind || r.Header.Get("X-Grafana-Org-Id") != "42" || r.Header.Get("Authorization") != "Bearer test-only" {
					t.Errorf("unexpected discovery request %s", r.URL.Path)
					w.WriteHeader(400)
					return
				}
				page := r.URL.Query().Get("page")
				if page == "1" || page == "2" {
					id := 1
					if page == "2" {
						id = 2
					}
					fmt.Fprintf(w, `[{"id":%d,"uid":"uid%d","title":"same","type":%q}]`, id, id, kind)
				} else {
					fmt.Fprint(w, `[]`)
				}
			})
			if err := p.InitService(service, false); err != nil {
				t.Fatal(err)
			}
			if err := p.Service.InitResources(); err != nil {
				t.Fatal(err)
			}
			rows := p.Service.GetResources()
			if len(rows) != 2 || rows[0].InstanceState.ID != "uid1" || rows[1].InstanceState.ID != "uid2" || rows[0].ResourceName == rows[1].ResourceName {
				t.Fatalf("lost distinct UIDs: %v", rows)
			}
			p.Service.InitialCleanup()
			if rows[0].InstanceState.ID != "42:uid1" || rows[1].InstanceState.ID != "42:uid2" {
				t.Fatal("refresh is not scoped to the selected organization")
			}
		})
	}
}

func TestRefreshedDashboardConfig(t *testing.T) {
	row := terraformutils.NewSimpleResource("1:dash", "dash", "grafana_dashboard", "grafana", nil)
	row.Item = map[string]any{"config_json": `{"description":"${literal}"}`, "folder": "parentUID"}
	g := &DashboardGenerator{}
	g.Resources = []terraformutils.Resource{row}
	if err := g.PostConvertHook(); err != nil {
		t.Fatal(err)
	}
	if row.Item["config_json"] != `{"description":"$${literal}"}` || row.Item["folder"] != "parentUID" {
		t.Fatalf("lost refreshed dashboard values: %v", row.Item)
	}
	delete(row.Item, "config_json")
	if err := g.PostConvertHook(); err == nil {
		t.Fatal("accepted incomplete dashboard")
	}
}

func TestGrafanaTarget(t *testing.T) {
	t.Setenv("GRAFANA_AUTH", "test-only")
	t.Setenv("GRAFANA_ORG_ID", "2")
	t.Setenv("GRAFANA_URL", "https://example.com")
	p := &GrafanaProvider{}
	if err := p.Init([]string{"https://example.com", "1"}); err == nil {
		t.Fatal("allowed replay against another organization")
	}
	t.Setenv("GRAFANA_URL", "https://user:canary@example.com")
	if err := p.Init(nil); err == nil || strings.Contains(err.Error(), "canary") {
		t.Fatal("unsafe URL was accepted or echoed")
	}
}

func TestGrafanaSearchFailure(t *testing.T) {
	for _, response := range []string{"failure", "null", `[{"uid":"one","type":"dash-db"}]`, `[{"uid":"../one"}]`} {
		p := searchProvider(t, func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.URL.Query().Get("page") == "1":
				fmt.Fprint(w, `[{"uid":"one","type":"dash-db"}]`)
			case response == "failure":
				http.Error(w, "sensitive-body", http.StatusForbidden)
			default:
				fmt.Fprint(w, response)
			}
		})
		if err := p.InitService("grafana_dashboard", false); err != nil {
			t.Fatal(err)
		}
		if err := p.Service.InitResources(); err == nil || strings.Contains(err.Error(), "sensitive-body") || len(p.Service.GetResources()) != 0 {
			t.Fatalf("unsafe partial search: %v", err)
		}
	}
}
