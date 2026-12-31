// SPDX-License-Identifier: Apache-2.0

package gcp

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/synctest"

	"google.golang.org/api/artifactregistry/v1"
	"google.golang.org/api/bigquery/v2"
	"google.golang.org/api/cloudfunctions/v1"
	"google.golang.org/api/cloudkms/v1"
	"google.golang.org/api/cloudresourcemanager/v1"
	"google.golang.org/api/cloudscheduler/v1"
	"google.golang.org/api/compute/v1"
	"google.golang.org/api/container/v1"
	"google.golang.org/api/dataproc/v1"
	"google.golang.org/api/dns/v1"
	"google.golang.org/api/option"
	"google.golang.org/api/pubsub/v1"
	"google.golang.org/api/redis/v1"
	"google.golang.org/api/run/v1"
	"google.golang.org/api/secretmanager/v1"
	"google.golang.org/api/sqladmin/v1"
	"google.golang.org/api/storage/v1"
)

// useFixtureCredentials signs in with a new key of a service account that does
// not exist.
func useFixtureCredentials(t *testing.T) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	account, err := json.Marshal(map[string]string{
		"type": "service_account", "project_id": "demo", "private_key_id": "fixture",
		"private_key":  string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})),
		"client_email": "fixture@demo.invalid", "token_uri": "https://token.invalid/token",
	})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "account.json")
	if err := os.WriteFile(path, account, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GOOGLE_APPLICATION_CREDENTIALS", path)
}

// Each client that discovery makes must sign in, use its own endpoint and repeat
// a throttled read. All hosts lead to a network in memory.
func TestEveryClientRepeatsReads(t *testing.T) {
	useFixtureCredentials(t)
	for service, endpoint := range map[string]string{
		"artifactRegistry":   artifactregistryAPI,
		"bigQuery":           bigqueryAPI,
		"cloudFunctions":     cloudfunctionsAPI,
		"cloudRun":           runAPI,
		"cloudsql":           sqladminAPI,
		"dataProc":           dataprocAPI,
		"dns":                dnsAPI,
		"gcs":                storageAPI,
		"gke":                containerAPI,
		"kms":                cloudkmsAPI,
		"memoryStore":        redisAPI,
		"networks":           computeAPI,
		"project_iam_member": cloudresourcemanagerAPI,
		"pubsub":             pubsubAPI,
		"schedulerJobs":      cloudschedulerAPI,
		"secretManager":      secretmanagerAPI,
	} {
		t.Run(service, func(t *testing.T) {
			previous := http.DefaultTransport
			defer func() { http.DefaultTransport = previous }()
			synctest.Test(t, func(t *testing.T) {
				var mu sync.Mutex
				requests := make(map[string]int)
				http.DefaultTransport = httptest.NewTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Content-Type", "application/json")
					if r.Host == "token.invalid" {
						_, _ = io.WriteString(w, `{"access_token":"fixture-token","token_type":"Bearer","expires_in":3600}`)
						return
					}
					mu.Lock()
					defer mu.Unlock()
					url := "https://" + r.Host + r.URL.Path
					requests[url]++
					if !strings.HasPrefix(url, endpoint) || r.Header.Get("Authorization") != "Bearer fixture-token" {
						t.Errorf("unexpected request for %s", url)
					}
					if requests[url] == 1 {
						w.WriteHeader(http.StatusTooManyRequests)
					}
					_, _ = io.WriteString(w, `{}`)
				})).Client().Transport

				name := service
				if service == "project_iam_member" {
					name = "iam" // Its other resources come from gRPC.
				}
				p := GCPProvider{projectName: "demo", region: compute.Region{Name: "us-west1"}}
				if err := p.InitService(name, false); err != nil {
					t.Fatal(err)
				}
				if service == "project_iam_member" {
					if err := p.GetService().ParseFilters([]string{"project_iam_member=demo/roles/viewer/user:one@example.com"}); err != nil {
						t.Fatal(err)
					}
				}
				if err := p.GetService().InitResources(); err != nil {
					t.Fatal(err)
				}
				if len(requests) == 0 {
					t.Error("sent no request")
				}
				for url, count := range requests {
					if count < 2 {
						t.Errorf("did not repeat the request for %s", url)
					}
				}
			})
		})
	}
}

func basePaths(t *testing.T, opts ...option.ClientOption) map[string]string {
	t.Helper()
	paths := make(map[string]string)
	add := func(want, got string, err error) {
		if err != nil {
			t.Fatal(err)
		}
		paths[want] = got
	}
	ctx := t.Context()
	artifacts, err := artifactregistry.NewService(ctx, opts...)
	add(artifactregistryAPI, artifacts.BasePath, err)
	datasets, err := bigquery.NewService(ctx, opts...)
	add(bigqueryAPI, datasets.BasePath, err)
	functions, err := cloudfunctions.NewService(ctx, opts...)
	add(cloudfunctionsAPI, functions.BasePath, err)
	zones, err := dns.NewService(ctx, opts...)
	add(dnsAPI, zones.BasePath, err)
	services, err := run.NewService(ctx, opts...)
	add(runAPI, services.BasePath, err)
	databases, err := sqladmin.NewService(ctx, opts...)
	add(sqladminAPI, databases.BasePath, err)
	clusters, err := dataproc.NewService(ctx, opts...)
	add(dataprocAPI, clusters.BasePath, err)
	buckets, err := storage.NewService(ctx, opts...)
	add(storageAPI, buckets.BasePath, err)
	containers, err := container.NewService(ctx, opts...)
	add(containerAPI, containers.BasePath, err)
	projects, err := cloudresourcemanager.NewService(ctx, opts...)
	add(cloudresourcemanagerAPI, projects.BasePath, err)
	machines, err := compute.NewService(ctx, opts...)
	add(computeAPI, machines.BasePath, err)
	keys, err := cloudkms.NewService(ctx, opts...)
	add(cloudkmsAPI, keys.BasePath, err)
	caches, err := redis.NewService(ctx, opts...)
	add(redisAPI, caches.BasePath, err)
	topics, err := pubsub.NewService(ctx, opts...)
	add(pubsubAPI, topics.BasePath, err)
	jobs, err := cloudscheduler.NewService(ctx, opts...)
	add(cloudschedulerAPI, jobs.BasePath, err)
	secrets, err := secretmanager.NewService(ctx, opts...)
	add(secretmanagerAPI, secrets.BasePath, err)
	return paths
}

func TestEndpointsAreThoseOfTheClients(t *testing.T) {
	paths := basePaths(t, option.WithHTTPClient(http.DefaultClient))
	if len(paths) != 16 {
		t.Errorf("checked %d endpoints", len(paths))
	}
	for want, got := range paths {
		if got != want {
			t.Errorf("endpoint %s, want %s", got, want)
		}
	}
}

// Google selects the mTLS endpoint for S2A when it makes the HTTP client. The
// service must use the same endpoint.
func TestS2AEndpoint(t *testing.T) {
	useFixtureCredentials(t)
	metadata := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Metadata-Flavor", "Google")
		_, _ = io.WriteString(w, `{"s2a":{"plaintext_address":"127.0.0.1:1","mtls_address":"127.0.0.1:1"}}`)
	}))
	defer metadata.Close()
	t.Setenv("GCE_METADATA_HOST", strings.TrimPrefix(metadata.URL, "http://"))
	t.Setenv("EXPERIMENTAL_GOOGLE_API_USE_S2A", "true")
	service, err := newComputeService(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if want := "https://compute.mtls.googleapis.com/compute/v1/"; service.BasePath != want {
		t.Errorf("endpoint %s, want %s", service.BasePath, want)
	}
}

func TestUniverseEndpoint(t *testing.T) {
	useFixtureCredentials(t)
	t.Setenv("GOOGLE_CLOUD_UNIVERSE_DOMAIN", "example.invalid")
	service, err := newComputeService(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if want := "https://compute.example.invalid/compute/v1/"; service.BasePath != want {
		t.Errorf("endpoint %s, want %s", service.BasePath, want)
	}
}
