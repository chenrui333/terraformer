// SPDX-License-Identifier: Apache-2.0

package helm

import (
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/providers/kubernetes/cluster"
	chart "helm.sh/helm/v4/pkg/chart/v2"
	"helm.sh/helm/v4/pkg/release/common"
	helmrelease "helm.sh/helm/v4/pkg/release/v1"
	"k8s.io/client-go/rest"
)

// Encode Helm's own type, so that a change of its format fails these tests.
func helmRelease(name, namespace string, version int, status common.Status) *helmrelease.Release {
	return &helmrelease.Release{
		Name: name, Namespace: namespace, Version: version,
		Info:  &helmrelease.Info{Status: status, Description: "Install complete"},
		Chart: &chart.Chart{Metadata: &chart.Metadata{Name: name, Version: "0.1.0"}, Values: map[string]any{}},
	}
}

func storedRelease(t *testing.T, namespace string, revision int, status common.Status, compressed bool) string {
	t.Helper()
	r := helmRelease("example", namespace, revision, status)
	r.Config = map[string]any{"confidential": "not-for-inventory"}
	r.Manifest = "computed output"
	return encodeRelease(t, r, compressed)
}

func encodeRelease(t *testing.T, r *helmrelease.Release, compressed bool) string {
	t.Helper()
	data, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	if compressed {
		var buf bytes.Buffer
		w := gzip.NewWriter(&buf)
		if _, err := w.Write(data); err != nil {
			t.Fatal(err)
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		data = buf.Bytes()
	}
	return base64.StdEncoding.EncodeToString(data)
}

func TestHelmStorageDiscovery(t *testing.T) {
	for _, driver := range []string{"secrets", "configmaps"} {
		t.Run(driver, func(t *testing.T) {
			t.Setenv("HELM_DRIVER", driver)
			first := storedRelease(t, "team", 1, common.StatusDeployed, false)
			last := storedRelease(t, "team", 2, common.StatusFailed, true)
			other := storedRelease(t, "other", 1, common.StatusDeployed, true)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				q := r.URL.Query()
				all := r.URL.Path == "/api/v1/"+driver
				selector := "owner=helm"
				if !all {
					selector = "name=example,owner=helm"
					if r.URL.Path != "/api/v1/namespaces/team/"+driver {
						t.Errorf("unexpected path %s", r.URL.Path)
					}
				}
				if r.Method != http.MethodGet || q.Get("labelSelector") != selector || q.Get("limit") == "" {
					t.Errorf("unexpected discovery %s %s", r.Method, r.URL)
				}
				item := func(ns, value string) any {
					if driver == "secrets" {
						value = base64.StdEncoding.EncodeToString([]byte(value))
					}
					return map[string]any{"metadata": map[string]string{"namespace": ns}, "data": map[string]string{"release": value}}
				}
				items := []any{item("team", first)}
				next := "second"
				if q.Get("continue") == "second" {
					items = []any{item("team", last)}
					if all {
						items = append(items, item("other", other))
					}
					next = ""
				}
				w.Header().Set("Content-Type", "application/json")
				if err := json.NewEncoder(w).Encode(map[string]any{"metadata": map[string]string{"continue": next}, "items": items}); err != nil {
					t.Error(err)
				}
			}))
			defer server.Close()
			client, err := cluster.NewClient(&rest.Config{Host: server.URL})
			if err != nil {
				t.Fatal(err)
			}
			d := &helmReleaseDiscovery{client: client}
			rows, err := d.ListReleases()
			if err != nil {
				t.Fatal(err)
			}
			got := new(ReleaseGenerator).selectLatestImportableReleases(rows)
			if len(got) != 1 || got[0].Namespace != "other" || got[0].Chart != "example" || got[0].ChartVersion != "0.1.0" || got[0].Description != "Install complete" {
				t.Fatal("wrong revision, namespace, or metadata scope")
			}
			r, err := d.GetRelease("team", "example")
			if err != nil || r.Version != 2 || r.Status != common.StatusFailed.String() {
				t.Fatalf("latest release not selected: %v", err)
			}
		})
	}
}

func TestHelmForeignLatestRevision(t *testing.T) {
	for _, driver := range []string{"", "secret", "secrets", "configmap", "configmaps"} {
		t.Run("driver="+driver, func(t *testing.T) {
			t.Setenv("HELM_DRIVER", driver)
			record := func(ns string, revision int, owner string) string {
				value := storedRelease(t, ns, revision, common.StatusDeployed, true)
				if !strings.HasPrefix(driver, "configmap") {
					value = base64.StdEncoding.EncodeToString([]byte(value))
				}
				return fmt.Sprintf(`{"metadata":{"namespace":%q,"name":"sh.helm.release.v1.example.v%d"%s},"data":{"release":%q}}`, ns, revision, owner, value)
			}
			const flux = `,"managedFields":[{"manager":"helm-controller","operation":"Update","fieldsType":"FieldsV1","fieldsV1":{"f:data":{}}}]`
			const ref = `,"ownerReferences":[{"apiVersion":"v1","kind":"Secret","name":"private-owner","uid":"private-uid"}]`
			const helm = `,"managedFields":[{"manager":"helm","operation":"Update","fieldsType":"FieldsV1","fieldsV1":{"f:data":{}}}]`
			team := record("team", 1, "") + "," + record("team", 2, flux)
			other := record("other", 2, ref) + "," + record("other", 1, ref)
			safe := record("safe", 2, helm) + "," + record("safe", 1, flux)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				items := team + "," + other + "," + safe
				switch {
				case strings.Contains(r.URL.Path, "/namespaces/team/"):
					items = team
				case strings.Contains(r.URL.Path, "/namespaces/other/"):
					items = other
				case strings.Contains(r.URL.Path, "/namespaces/safe/"):
					items = safe
				}
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprintf(w, `{"items":[%s]}`, items)
			}))
			defer server.Close()
			client, err := cluster.NewClient(&rest.Config{Host: server.URL})
			if err != nil {
				t.Fatal(err)
			}
			var logs bytes.Buffer
			defer log.SetOutput(log.Writer())
			log.SetOutput(&logs)
			d := &helmReleaseDiscovery{client: client}
			broad := &ReleaseGenerator{discovery: d}
			if err := broad.InitResources(); err != nil {
				t.Fatal(err)
			}
			if len(broad.Resources) != 1 || broad.Resources[0].InstanceState.ID != "safe/example" {
				t.Fatal("expected only the release whose latest record is Helm-managed")
			}
			if !strings.Contains(logs.String(), "skipped 2 externally managed") || strings.Contains(logs.String(), "example") {
				t.Errorf("expected an aggregate ownership warning, got %q", logs.String())
			}
			for _, id := range []string{"team/example", "other/example"} {
				exact := &ReleaseGenerator{discovery: d}
				if err := exact.ParseFilters([]string{"release=safe/example:" + id}); err != nil {
					t.Fatal(err)
				}
				err := exact.InitResources()
				if err == nil || !strings.Contains(err.Error(), id) || !strings.Contains(err.Error(), "externally managed") || len(exact.Resources) != 0 {
					t.Errorf("expected ownership error and no partial import for %s, got %v", id, err)
				}
				for _, private := range []string{"private-owner", "private-uid", "not-for-inventory", "computed output", "helm-controller"} {
					if strings.Contains(logs.String(), private) || (err != nil && strings.Contains(err.Error(), private)) {
						t.Errorf("ownership diagnostics disclosed %q", private)
					}
				}
			}
		})
	}
}

func TestHelmDeniedStoragePage(t *testing.T) {
	for _, driver := range []string{"secret", "configmap"} {
		t.Run(driver, func(t *testing.T) {
			t.Setenv("HELM_DRIVER", driver)
			value := storedRelease(t, "team", 1, common.StatusDeployed, true)
			if driver == "secret" {
				value = base64.StdEncoding.EncodeToString([]byte(value))
			}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Query().Get("continue") != "" {
					http.Error(w, "Forbidden", http.StatusForbidden)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprintf(w, `{"metadata":{"continue":"next"},"items":[{"metadata":{"namespace":"team"},"data":{"release":%q}}]}`, value)
			}))
			defer server.Close()
			client, err := cluster.NewClient(&rest.Config{Host: server.URL})
			if err != nil {
				t.Fatal(err)
			}
			d := &helmReleaseDiscovery{client: client}
			if rows, err := d.ListReleases(); err == nil || len(rows) != 0 {
				t.Fatal("denied page must abort broad discovery")
			}
			if r, err := d.GetRelease("team", "example"); err == nil || r != nil {
				t.Fatal("denied page must not select an older revision")
			}
		})
	}
}

func TestHelmCorruptLatestPage(t *testing.T) {
	t.Setenv("HELM_DRIVER", "configmap")
	valid := storedRelease(t, "team", 1, common.StatusDeployed, true)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next, value := "latest", valid
		if r.URL.Query().Get("continue") == "latest" {
			next, value = "", "invalid-release-data"
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"metadata":{"continue":%q},"items":[{"metadata":{"namespace":"team","name":"example"},"data":{"release":%q}}]}`, next, value)
	}))
	defer server.Close()
	client, err := cluster.NewClient(&rest.Config{Host: server.URL})
	if err != nil {
		t.Fatal(err)
	}
	d := &helmReleaseDiscovery{client: client}
	if rows, err := d.ListReleases(); err == nil || len(rows) != 0 || !strings.Contains(err.Error(), "invalid Helm release metadata") {
		t.Fatalf("corrupt history returned %d records: %v", len(rows), err)
	}
	if r, err := d.GetRelease("team", "example"); err == nil || r != nil || !strings.Contains(err.Error(), "invalid Helm release metadata") {
		t.Fatalf("corrupt exact lookup exposed a stale revision: %v", err)
	}
}

func TestHelmSQLRequiresExplicitDatabase(t *testing.T) {
	t.Setenv("HELM_DRIVER", "sql")
	t.Setenv("HELM_DRIVER_SQL_CONNECTION_STRING", "")
	if _, err := new(helmReleaseDiscovery).ListReleases(); err == nil || !strings.Contains(err.Error(), "HELM_DRIVER_SQL_CONNECTION_STRING") {
		t.Fatalf("missing connection string: %v", err)
	}
	if _, err := new(helmReleaseDiscovery).GetRelease("team", "example"); err == nil || !strings.Contains(err.Error(), "HELM_DRIVER_SQL_CONNECTION_STRING") {
		t.Fatalf("missing connection string for exact lookup: %v", err)
	}
}

func TestHelmMemoryStorageIsEmpty(t *testing.T) {
	t.Setenv("HELM_DRIVER", "memory")
	d := new(helmReleaseDiscovery)
	if rows, err := d.ListReleases(); err != nil || len(rows) != 0 {
		t.Fatalf("expected empty memory storage: %v", err)
	}
	if _, err := d.GetRelease("team", "example"); err == nil || !strings.Contains(err.Error(), "no Helm release found") {
		t.Fatalf("expected a missing release, not an ownership error: %v", err)
	}
}

func TestHelmReleaseNames(t *testing.T) {
	t.Setenv("HELM_DRIVER", "memory")
	for name, valid := range map[string]bool{
		"example": true, "app.v2": true, "2-app": true, strings.Repeat("a", 53): true,
		"": false, strings.Repeat("a", 54): false, "Example": false, "app_v2": false,
		"-app": false, "app-": false, "app..v2": false, "team/app": false, "app\n": false,
	} {
		_, err := new(helmReleaseDiscovery).GetRelease("team", name)
		if err == nil || strings.Contains(err.Error(), "invalid Helm release") == valid {
			t.Errorf("release name %q: valid = %t, got %v", name, valid, err)
		}
	}
}

func TestInvalidHelmHistory(t *testing.T) {
	for _, data := range []string{"not-for-inventory", storedRelease(t, "wrong", 1, common.StatusDeployed, true), base64.StdEncoding.EncodeToString([]byte(`null`))} {
		if _, err := decodeReleaseMetadata([]byte(data), "team", "example"); err == nil || strings.Contains(err.Error(), "not-for-inventory") {
			t.Fatalf("expected redacted storage error, got %v", err)
		}
	}
}
