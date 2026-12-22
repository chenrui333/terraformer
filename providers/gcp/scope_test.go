// SPDX-License-Identifier: Apache-2.0

package gcp

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"cloud.google.com/go/iam/admin/apiv1/adminpb"
	"google.golang.org/api/cloudresourcemanager/v1"
	"google.golang.org/api/compute/v1"
	"google.golang.org/api/iterator"
	"google.golang.org/api/option"
	"google.golang.org/api/run/v2"
	sqladmin "google.golang.org/api/sqladmin/v1beta4"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

// fakeGoogle serves fixed bodies and answers anything else with one status.
func fakeGoogle(t *testing.T, missing int, bodies map[string]string) string {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if body, ok := bodies[r.URL.Path]; ok {
			fmt.Fprint(w, body)
			return
		}
		http.Error(w, `{"error":{"message":"fixture"}}`, missing)
	}))
	t.Cleanup(server.Close)
	return server.URL + "/"
}

func resourceIDs(resources []terraformutils.Resource) []string {
	ids := []string{}
	for _, r := range resources {
		ids = append(ids, r.InstanceState.ID)
	}
	slices.Sort(ids)
	return ids
}

func checkInventory(t *testing.T, resources []terraformutils.Resource, err error, want []string, wantErr string) {
	t.Helper()
	if wantErr != "" {
		// Remote errors stay redacted; the rest must reach the user.
		shown := strings.HasPrefix(wantErr, "get ") || strings.Contains(importreport.ProviderFailure("discovery", err).Error(), wantErr)
		if err == nil || !strings.Contains(err.Error(), wantErr) || !shown || len(resources) != 0 {
			t.Fatalf("want error %q, got %v with %v", wantErr, err, resourceIDs(resources))
		}
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	if got := resourceIDs(resources); !slices.Equal(got, want) {
		t.Fatalf("want %v, got %v", want, got)
	}
}

func TestPubsubSelectionScope(t *testing.T) {
	const topics, subs = "/v1/projects/demo/topics", "/v1/projects/demo/subscriptions"
	sub := func(name, extra string) string {
		return `{"name":"projects/demo/subscriptions/` + name + `","topic":"projects/demo/topics/orders"` + extra + `}`
	}
	bodies := map[string]string{
		topics:             `{"topics":[{"name":"projects/demo/topics/orders","state":"INGESTION_RESOURCE_ERROR"},{"name":"projects/demo/topics/other"}]}`,
		subs:               `{"subscriptions":[` + sub("audit", `,"state":"RESOURCE_ERROR"`) + `,` + sub("old", `,"detached":true`) + `]}`,
		subs + "/audit":    sub("audit", ""),
		subs + "/old":      sub("old", `,"detached":true`),
		topics + "/orders": `{"name":"projects/demo/topics/orders"}`,
	}
	for _, tt := range []struct {
		name    string
		missing int
		filter  string
		want    []string
		wantErr string
	}{
		{"untyped name of a topic", 404, "Name=name;Value=orders", []string{"demo/orders"}, ""},
		{"error states are kept", 404, "Name=project;Value=demo", []string{"audit", "demo/orders", "demo/other"}, ""},
		{"other project", 404, "pubsub_subscription=worker:audit", []string{"audit"}, ""},
		{"topic name in other project", 404, "Type=pubsub_topic;Name=name;Value=worker", []string{}, ""},
		{"denied", 403, "pubsub_subscription=worker", nil, "get pubsub subscription"},
		{"scoped ID must exist", 404, "pubsub_topic=demo/worker", nil, "get pubsub topic"},
		{"selected but detached", 404, "pubsub_subscription=old", nil, "detached"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			g := PubsubGenerator{}
			g.SetProviderName("google")
			if err := g.ParseFilters([]string{tt.filter}); err != nil {
				t.Fatal(err)
			}
			err := g.loadPubsub(t.Context(), newTestPubsubService(t.Context(), t, fakeGoogle(t, tt.missing, bodies)), "demo")
			checkInventory(t, g.Resources, err, tt.want, tt.wantErr)
		})
	}
}

func TestCloudSQLSelectionScope(t *testing.T) {
	const root = "/sql/v1beta4/projects/demo/instances"
	instance := func(name, state string) string {
		return `{"project":"demo","name":"` + name + `","state":"` + state + `","databaseVersion":"POSTGRES_16","instanceType":"CLOUD_SQL_INSTANCE","settings":{"tier":"db-custom-2-7680","activationPolicy":"ALWAYS"}}`
	}
	for _, tt := range []struct {
		name, state string
		missing     int
		filter      string
		want        []string
		wantErr     string
	}{
		{"maintenance", "MAINTENANCE", 404, "", nil, "retry the import"},
		{"unselected maintenance", "MAINTENANCE", 404, "sql_database_instance=orders", []string{"orders"}, ""},
		{"untyped selection", "MAINTENANCE", 404, "Name=name;Value=orders", nil, "retry the import"},
		{"selected maintenance", "MAINTENANCE", 404, "sql_database_instance=billing", nil, "retry the import"},
		{"databases of maintenance", "MAINTENANCE", 404, "sql_database='billing:app'", nil, "retry the import"},
		{"suspended", "SUSPENDED", 404, "", []string{"orders", "orders:app"}, ""},
		{"selected suspended", "SUSPENDED", 404, "sql_database_instance=billing", nil, "SUSPENDED"},
		{"other project", "RUNNABLE", 404, "sql_database='orders:app':'orders:gone':'elsewhere:app'", []string{"orders:app"}, ""},
		{"denied", "RUNNABLE", 403, "sql_database_instance=elsewhere", nil, "get cloudsql instance"},
		{"selected system database", "RUNNABLE", 404, "sql_database='orders:postgres'", nil, "system database"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			db := func(name string) string { return `{"project":"demo","instance":"orders","name":"` + name + `"}` }
			client, err := sqladmin.NewService(t.Context(), option.WithoutAuthentication(), option.WithEndpoint(fakeGoogle(t, tt.missing, map[string]string{
				root:                                `{"items":[` + instance("orders", "RUNNABLE") + `,` + instance("billing", tt.state) + `]}`,
				root + "/orders":                    instance("orders", "RUNNABLE"),
				root + "/billing":                   instance("billing", tt.state),
				root + "/orders/databases":          `{"items":[` + db("app") + `,` + db("postgres") + `]}`,
				root + "/orders/databases/app":      db("app"),
				root + "/orders/databases/postgres": db("postgres"),
			})))
			if err != nil {
				t.Fatal(err)
			}
			g := CloudSQLGenerator{}
			g.SetProviderName("google")
			if tt.filter != "" {
				if err := g.ParseFilters([]string{tt.filter}); err != nil {
					t.Fatal(err)
				}
			}
			err = g.loadDBInstances(t.Context(), client, "demo")
			checkInventory(t, g.Resources, err, tt.want, tt.wantErr)
		})
	}
}

func TestCloudRunSelectionScope(t *testing.T) {
	const parent = "projects/demo/locations/us-central1/services"
	service := func(name, extra string) string {
		return `{"name":"` + parent + `/` + name + `",` + extra + `"labels":{"team":"orders"},"template":{"containers":[{"image":"gcr.io/demo/app:1"}]}}`
	}
	const ready = `"terminalCondition":{"state":"CONDITION_SUCCEEDED"},`
	const failed = `"terminalCondition":{"state":"CONDITION_FAILED"},`
	for _, tt := range []struct {
		name, state string
		missing     int
		filter      string
		want        []string
		wantErr     string
	}{
		{"reconciling", ready + `"reconciling":true,`, 404, "", nil, "retry the import"},
		{"pending", `"terminalCondition":{"state":"CONDITION_PENDING"},`, 404, "", nil, "retry the import"},
		{"failed", failed, 404, "", []string{parent + "/orders"}, ""},
		{"selected failed", failed, 404, "cloud_run_v2_service=" + parent + "/billing", nil, "deployment failed"},
		{"managed while reconciling", `"labels":{"goog-managed-by":"cloudfunctions"},"reconciling":true,`, 404, "Name=name;Value=orders", []string{parent + "/orders"}, ""},
		{"other region", ready, 404, "Type=cloud_run_v2_service;Name=name;Value=elsewhere", []string{}, ""},
		{"denied", ready, 403, "Type=cloud_run_v2_service;Name=name;Value=elsewhere", nil, "get cloud run service"},
		{"scoped ID must exist", ready, 404, "cloud_run_v2_service=" + parent + "/elsewhere", nil, "get cloud run service"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			client, err := run.NewService(t.Context(), option.WithoutAuthentication(), option.WithEndpoint(fakeGoogle(t, tt.missing, map[string]string{
				"/v2/" + parent:              `{"services":[` + service("orders", ready) + `,` + service("billing", tt.state) + `]}`,
				"/v2/" + parent + "/orders":  service("orders", ready),
				"/v2/" + parent + "/billing": service("billing", tt.state),
			})))
			if err != nil {
				t.Fatal(err)
			}
			g := CloudRunGenerator{}
			g.SetProviderName("google")
			if tt.filter != "" {
				if err := g.ParseFilters([]string{tt.filter}); err != nil {
					t.Fatal(err)
				}
			}
			err = g.loadRunServices(context.Background(), client, "demo", "us-central1")
			checkInventory(t, g.Resources, err, tt.want, tt.wantErr)
			for _, r := range g.Resources {
				if attrs := r.InstanceState.Attributes; attrs["labels.team"] != "orders" || attrs["terraform_labels.team"] != "orders" {
					t.Fatalf("labels were not seeded: %v", attrs)
				}
			}
		})
	}
}

func TestIAMExcludesGoogleManagedIdentities(t *testing.T) {
	const agent = "serviceAccount:service-123@container-engine-robot.iam.gserviceaccount.com"
	const agentGrant = "demo/roles/container.serviceAgent/" + agent
	const customGrant = "demo/projects/demo/roles/ourServiceAgent/" + agent
	const keyGrant = "demo/roles/cloudkms.cryptoKeyEncrypterDecrypter/" + agent
	policy := &cloudresourcemanager.Policy{Version: 3, Bindings: []*cloudresourcemanager.Binding{
		{Role: "roles/container.serviceAgent", Members: []string{agent}},
		{Role: "roles/editor", Members: []string{"serviceAccount:123@cloudservices.gserviceaccount.com"}},
		{Role: "roles/cloudkms.cryptoKeyEncrypterDecrypter", Members: []string{agent}},
		{Role: "projects/demo/roles/ourServiceAgent", Members: []string{agent}},
	}}
	for filter, want := range map[string][]string{
		"": {customGrant, keyGrant},
		"Type=project_iam_member;Name=member;Value='" + agent + "'": {customGrant, keyGrant, agentGrant},
	} {
		g := IamGenerator{}
		if filter != "" {
			if err := g.ParseFilters([]string{filter}); err != nil {
				t.Fatal(err)
			}
		}
		got, err := g.createIamMemberResources(policy, "demo")
		checkInventory(t, got, err, want, "")
	}

	const appspot = "projects/demo/serviceAccounts/demo-app@appspot.gserviceaccount.com"
	const worker = "projects/demo/serviceAccounts/worker@demo-app.iam.gserviceaccount.com"
	for filter, wantErr := range map[string]string{"": "", "service_account=" + appspot: "not a user-created"} {
		g := IamGenerator{}
		if filter != "" {
			if err := g.ParseFilters([]string{filter}); err != nil {
				t.Fatal(err)
			}
		}
		accounts := &fakeServiceAccountIterator{}
		for _, name := range []string{appspot, worker} {
			accounts.responses = append(accounts.responses, fakeServiceAccountResponse{serviceAccount: &adminpb.ServiceAccount{
				Name: name, Email: name[strings.LastIndexByte(name, '/')+1:], UniqueId: name}})
		}
		accounts.responses = append(accounts.responses, fakeServiceAccountResponse{err: iterator.Done})
		got, err := g.createServiceAccountResources(accounts)
		checkInventory(t, got, err, []string{worker}, wantErr)
	}
}

func TestRegionSslCertificatesAreNotImported(t *testing.T) {
	client, err := compute.NewService(t.Context(), option.WithoutAuthentication(), option.WithEndpoint(fakeGoogle(t, 404, map[string]string{
		"/projects/demo/regions/us-central1/sslCertificates": `{"items":[{"name":"uploaded","type":"SELF_MANAGED"},{"name":"shop","type":"MANAGED"}]}`,
	})))
	if err != nil {
		t.Fatal(err)
	}
	for filter, wantErr := range map[string]string{
		"Name=name;Value=uploaded":                "",
		"compute_region_ssl_certificate=other":    "",
		"compute_region_ssl_certificate=uploaded": "private key",
		"compute_region_ssl_certificate=shop":     "Google-managed",
	} {
		g := RegionSslCertificatesGenerator{}
		if err := g.ParseFilters([]string{filter}); err != nil {
			t.Fatal(err)
		}
		err := g.skipCertificates(t.Context(), client.RegionSslCertificates.List("demo", "us-central1"))
		checkInventory(t, g.Resources, err, []string{}, wantErr)
	}
}
