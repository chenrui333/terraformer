// SPDX-License-Identifier: Apache-2.0

package gcp

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils"
	"google.golang.org/api/option"
	sqladmin "google.golang.org/api/sqladmin/v1beta4"
)

func TestCloudSQLTargetedDiscovery(t *testing.T) {
	ctx := context.Background()
	const base = "/sql/v1beta4/projects/demo/instances/"
	for _, tt := range []struct {
		name    string
		filters []string
		want    string
	}{
		{"parent only", []string{"google_sql_database_instance=orders"}, "orders"},
		{"quoted child", []string{"sql_database='skip:app':'orders:app'", "Type=google_sql_database;Name=instance;Value=orders"}, "orders:app"},
		{"no intersection", []string{"sql_database='skip:app'", "Name=id;Value='orders:app'"}, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case tt.want != "" && r.URL.Path == base+"orders":
					fmt.Fprint(w, `{"project":"demo","name":"orders","state":"RUNNABLE","databaseVersion":"POSTGRES_16","instanceType":"CLOUD_SQL_INSTANCE","settings":{"tier":"db-custom-2-7680","activationPolicy":"ALWAYS"}}`)
				case tt.want == "orders:app" && r.URL.Path == base+"orders/databases/app":
					fmt.Fprint(w, `{"project":"demo","instance":"orders","name":"app"}`)
				default:
					t.Errorf("unselected API call %s", r.URL.Path)
					http.NotFound(w, r)
				}
			}))
			t.Cleanup(server.Close)
			client, err := sqladmin.NewService(ctx, option.WithEndpoint(server.URL+"/"), option.WithoutAuthentication())
			if err != nil {
				t.Fatal(err)
			}
			g := CloudSQLGenerator{}
			g.SetProviderName("google-beta")
			if err := g.ParseFilters(tt.filters); err != nil {
				t.Fatal(err)
			}
			if err := g.loadDBInstances(ctx, client, "demo"); err != nil {
				t.Fatal(err)
			}
			if tt.want == "" {
				if len(g.Resources) != 0 {
					t.Fatal("empty intersection discovered resources")
				}
			} else if len(g.Resources) != 1 || g.Resources[0].InstanceState.ID != tt.want {
				t.Fatalf("expected only %q, got %v", tt.want, g.Resources)
			}
		})
	}
}

func TestCloudSQLZeroPoolBounds(t *testing.T) {
	for _, bound := range []string{"0", "2"} {
		attrs := map[string]string{
			"settings.0.read_pool_auto_scale_config.0.min_node_count": bound,
			"settings.0.read_pool_auto_scale_config.0.max_node_count": "4",
		}
		r := terraformutils.NewResource("db", "db", "google_sql_database_instance", "google", attrs, nil, nil)
		pool := map[string]interface{}{"min_node_count": bound, "max_node_count": "4"}
		r.Item = map[string]interface{}{"settings": []interface{}{map[string]interface{}{"read_pool_auto_scale_config": []interface{}{pool}}}}
		g := CloudSQLGenerator{}
		g.SetResources([]terraformutils.Resource{r})
		if err := g.PostConvertHook(); err != nil {
			t.Fatal(err)
		}
		if _, present := pool["min_node_count"]; present != (bound != "0") || pool["max_node_count"] != "4" {
			t.Errorf("wrong bounds for minimum %s: %v", bound, pool)
		}
	}
}

func TestPubsubIntersectsBeforeGet(t *testing.T) {
	ctx := context.Background()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/projects/demo/topics/orders" {
			t.Errorf("unexpected API call %s", r.URL.Path)
			http.NotFound(w, r)
			return
		}
		fmt.Fprint(w, `{"name":"projects/demo/topics/orders","state":"ACTIVE"}`)
	}))
	t.Cleanup(server.Close)
	client := newTestPubsubService(ctx, t, server.URL+"/")
	for _, provider := range []string{"google", "google-beta"} {
		g := PubsubGenerator{}
		g.SetProviderName(provider)
		if err := g.ParseFilters([]string{"google_pubsub_topic=demo/orders:demo/skipped:other/orders", "Type=pubsub_topic;Name=name;Value=orders"}); err != nil {
			t.Fatal(err)
		}
		if err := g.loadPubsub(ctx, client, "demo"); err != nil {
			t.Fatal(err)
		}
		if len(g.Resources) != 1 || g.Resources[0].InstanceState.ID != "demo/orders" {
			t.Fatalf("unexpected topic inventory: %v", g.Resources)
		}
	}
}

func TestPubsubReferencesOnlyRetainedTopics(t *testing.T) {
	g := PubsubGenerator{}
	for _, kind := range []string{"google_pubsub_topic", "google_pubsub_subscription"} {
		for _, name := range []string{"orders", "external"} {
			attrs := map[string]string{"project": "demo", "name": name}
			r := terraformutils.NewResource(name, kind+"/"+name, kind, "google", attrs, nil, nil)
			r.Item = map[string]interface{}{}
			if kind == "google_pubsub_subscription" {
				attrs["topic"] = "projects/demo/topics/orders"
				if name == "external" {
					attrs["topic"] = "projects/other/topics/external"
				}
				r.Item["topic"] = attrs["topic"]
			}
			g.Resources = append(g.Resources, r)
		}
	}
	if err := g.PostConvertHook(); err != nil {
		t.Fatal(err)
	}
	if g.Resources[2].Item["topic"] != "${google_pubsub_topic."+g.Resources[0].ResourceName+".name}" ||
		g.Resources[3].Item["topic"] != "projects/other/topics/external" {
		t.Fatal("topic references crossed resource type or project boundaries")
	}
}
