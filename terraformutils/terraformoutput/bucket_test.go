// SPDX-License-Identifier: Apache-2.0

package terraformoutput

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"sync"
	"testing"
)

func TestBucketPublicationGuardsAndRestoresState(t *testing.T) {
	// Exercise the storage client's real HTTP request conditions. Reject the
	// second destination to exercise both create and replace rollback.
	for _, existing := range []bool{false, true} {
		t.Run(fmt.Sprintf("existing=%v", existing), func(t *testing.T) {
			var mu sync.Mutex
			var requests []string
			var writes int
			a, b := t.TempDir(), t.TempDir()
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				requests = append(requests, r.Method+":"+r.URL.Query().Get("ifGenerationMatch"))
				switch r.Method {
				case http.MethodPost:
					writes++
					if r.URL.Query().Get("name") == b+"/default.tfstate" {
						http.Error(w, "state changed", http.StatusPreconditionFailed)
						return
					}
					w.Header().Set("Content-Type", "application/json")
					fmt.Fprintf(w, `{"generation":"%d"}`, writes)
				case http.MethodGet:
					w.Header().Set("X-Goog-Generation", "1")
					if _, err := io.WriteString(w, `{"version":4,"resources":[{"type":"test_item","name":"before"}]}`); err != nil {
						t.Error(err)
					}
				case http.MethodDelete:
					w.WriteHeader(http.StatusNoContent)
				default:
					t.Errorf("unexpected request: %s %s", r.Method, r.URL)
					w.WriteHeader(http.StatusBadRequest)
				}
			}))
			defer server.Close()
			t.Setenv("STORAGE_EMULATOR_HOST", server.URL)
			bucket := &BucketState{Name: "gs://example"}
			want := []string{"POST:0", "POST:0", "DELETE:1"}
			if existing {
				if err := Publish(t.Context(), []Generation{testGeneration(a, "before")}, bucket); err != nil {
					t.Fatal(err)
				}
				defer captureFiles(t, a, "before.tf", manifestName)()
				want = []string{"POST:0", "GET:", "POST:1", "POST:0", "POST:2"}
			}
			err := Publish(t.Context(), []Generation{testGeneration(a, "after"), testGeneration(b, "after")}, bucket)
			if err == nil {
				t.Fatal("accepted failed conditional upload")
			}
			mu.Lock()
			defer mu.Unlock()
			if !slices.Equal(requests, want) {
				t.Fatalf("requests = %v, want %v; publish error: %v", requests, want, err)
			}
			assertAbsent(t, a, "after.tf", stateName, journal)
			assertAbsent(t, b, "after.tf", stateName, manifestName, journal)
		})
	}
}

func TestBucketPublicationRefusesModifiedRemoteState(t *testing.T) {
	var mu sync.Mutex
	uploads := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.Method == http.MethodGet {
			w.Header().Set("X-Goog-Generation", "2")
			fmt.Fprint(w, `{"version":4,"serial":42}`)
			return
		}
		uploads++
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"generation":"1"}`)
	}))
	defer server.Close()
	t.Setenv("STORAGE_EMULATOR_HOST", server.URL)
	dir := t.TempDir()
	bucket := &BucketState{Name: "example"}
	if err := Publish(t.Context(), []Generation{testGeneration(dir, "before")}, bucket); err != nil {
		t.Fatal(err)
	}
	defer captureFiles(t, dir, "before.tf", manifestName)()
	if err := Publish(t.Context(), []Generation{testGeneration(dir, "after")}, bucket); err == nil {
		t.Fatal("accepted changed remote state")
	}
	mu.Lock()
	defer mu.Unlock()
	if uploads != 1 {
		t.Fatalf("expected only initial upload, got %d", uploads)
	}
	assertAbsent(t, dir, "after.tf", stateName, journal)
}

func TestBucketPublicationValidatesAllBeforeUpload(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected request before validation: %s", r.Method)
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer server.Close()
	t.Setenv("STORAGE_EMULATOR_HOST", server.URL)
	first, bad := testGeneration(t.TempDir(), "first"), testGeneration(t.TempDir(), "bad")
	bad.Render = func(stage string) ([]byte, error) {
		return []byte(`{"version":4,"resources":[]}`), PrintFile(filepath.Join(stage, "bad.tf"), []byte("resource {"))
	}
	if err := Publish(t.Context(), []Generation{first, bad}, &BucketState{Name: "example"}); err == nil {
		t.Fatal("published mismatched remote state")
	}
	assertAbsent(t, first.Path, "first.tf", stateName, manifestName, journal)
}
