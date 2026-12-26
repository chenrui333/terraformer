// SPDX-License-Identifier: Apache-2.0

package digitalocean

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/digitalocean/godo"

	"github.com/chenrui333/terraformer/terraformutils"
)

func fakeDigitalOcean(t *testing.T, serve func(path string) string) *godo.Client {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body := serve(r.URL.Path)
		if body == "" {
			http.Error(w, `{"id":"forbidden","message":"denied"}`, http.StatusForbidden)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, body)
	}))
	t.Cleanup(server.Close)
	client := godo.NewClient(server.Client())
	base, err := url.Parse(server.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	client.BaseURL = base
	return client
}

func loadTestDatabases(ctx context.Context, g *DatabaseClusterGenerator, client *godo.Client) error {
	clusters, err := g.loadDatabaseClusters(ctx, client)
	if err != nil {
		return err
	}
	for _, cluster := range clusters {
		for _, load := range []func(context.Context, *godo.Client, string) error{
			g.loadDatabaseConnectionPools, g.loadDatabaseDBs, g.loadDatabaseReplicas, g.loadDatabaseUsers,
		} {
			if err := load(ctx, client, cluster.ID); err != nil {
				return err
			}
		}
	}
	return nil
}

// Databases, replicas, users and pools are named within their cluster. The
// provider never corrects a seeded ID, so two clusters need distinct ones.
func TestDatabaseChildNames(t *testing.T) {
	client := fakeDigitalOcean(t, func(path string) string {
		if path == "/v2/databases" {
			return `{"databases":[{"id":"A","name":"east"},{"id":"B","name":"west"}]}`
		}
		collection := path[strings.LastIndex(path, "/")+1:]
		items := `{"name":"app"}`
		if strings.HasPrefix(path, "/v2/databases/A/") {
			items += `,{"name":"only"},{"name":"defaultdb"},{"name":"doadmin"}`
		}
		return `{"` + collection + `":[` + items + `]}`
	})
	all := []string{
		"cluster A", "cluster B",
		"connection_pool A/app", "connection_pool A/only", "connection_pool A/defaultdb", "connection_pool A/doadmin", "connection_pool B/app",
		"db A/database/app", "db only", "db doadmin", "db B/database/app",
		"replica A/replicas/app", "replica only", "replica defaultdb", "replica doadmin", "replica B/replicas/app",
		"user A/user/app", "user only", "user defaultdb", "user B/user/app",
	}
	children := func(kind string, ids ...string) []string {
		want := slices.DeleteFunc(slices.Clone(all), func(id string) bool { return strings.HasPrefix(id, kind+" ") })
		for _, id := range ids {
			want = append(want, kind+" "+id)
		}
		return want
	}
	for filter, want := range map[string][]string{
		"":                               all,
		"database_cluster=A:B":           all,
		"database_db=app":                children("db", "A/database/app", "B/database/app"),
		"database_db=B/database/app":     children("db", "B/database/app"),
		"database_db=A/database/only":    children("db", "only"),
		"database_replica=app":           children("replica", "A/replicas/app", "B/replicas/app"),
		"database_user=app:only":         children("user", "A/user/app", "B/user/app", "only"),
		"database_connection_pool=B/app": children("connection_pool", "B/app"),
		"Name=id;Value=A/database/only":  {"db only"},
		"Name=id;Value=app":              {"db A/database/app", "db B/database/app", "replica A/replicas/app", "replica B/replicas/app", "user A/user/app", "user B/user/app"},
	} {
		t.Run(filter, func(t *testing.T) {
			g := &DatabaseClusterGenerator{}
			g.SetProviderName("digitalocean")
			if filter != "" {
				if err := g.ParseFilters([]string{filter}); err != nil {
					t.Fatal(err)
				}
			}
			if err := loadTestDatabases(t.Context(), g, client); err != nil {
				t.Fatal(err)
			}
			g.InitialCleanup()
			g.PostRefreshCleanup()
			var got []string
			addresses := map[string]bool{}
			for _, r := range g.Resources {
				got = append(got, strings.TrimPrefix(r.InstanceInfo.Type, "digitalocean_database_")+" "+r.InstanceState.ID)
				if addresses[r.InstanceInfo.Id] || r.InstanceInfo.Id != r.InstanceInfo.Type+"."+r.ResourceName {
					t.Errorf("shared or stale address %s", r.InstanceInfo.Id)
				}
				addresses[r.InstanceInfo.Id] = true
				unique := filter == "database_db=B/database/app" && r.ServiceName() == "database_db" ||
					filter == "database_connection_pool=B/app" && r.ServiceName() == "database_connection_pool" || r.InstanceState.ID == "only"
				if name := r.InstanceState.Attributes["name"]; unique && r.ResourceName != terraformutils.TfSanitize(name) {
					t.Errorf("a unique name changed its address: %s", r.InstanceInfo.Id)
				}
			}
			want = slices.Sorted(slices.Values(want))
			if slices.Sort(got); !slices.Equal(got, want) {
				t.Errorf("want %v, got %v", want, got)
			}
		})
	}
}
