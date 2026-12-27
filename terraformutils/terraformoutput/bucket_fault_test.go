//go:build !tfm_local

// SPDX-License-Identifier: Apache-2.0

package terraformoutput

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
)

type storedObject struct {
	generation   int
	marker, data string
}

// fakeBucket keeps objects with generations and honors preconditions.
type fakeBucket struct {
	mu      sync.Mutex
	last    int
	objects map[string]storedObject
	uploads int
}

func startBucket(t *testing.T) *fakeBucket {
	t.Helper()
	b := &fakeBucket{objects: map[string]storedObject{}, last: 10}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { b.serve(t, w, r) }))
	t.Cleanup(server.Close)
	t.Setenv("STORAGE_EMULATOR_HOST", server.URL)
	return b
}

func (b *fakeBucket) serve(t *testing.T, w http.ResponseWriter, r *http.Request) {
	b.mu.Lock()
	defer b.mu.Unlock()
	name := r.URL.Query().Get("name")
	if name == "" {
		_, name, _ = strings.Cut(r.URL.Path, "/example/")
		name = strings.TrimPrefix(name, "o/")
	}
	object, exists := b.objects[name]
	match := r.URL.Query().Get("ifGenerationMatch")
	if match == "" {
		match = r.Header.Get("x-goog-if-generation-match")
	}
	if match != "" && match != strconv.Itoa(object.generation) {
		http.Error(w, "generation", http.StatusPreconditionFailed)
		return
	}
	switch r.Method {
	case http.MethodPost:
		marker, data := readBucketUpload(t, r)
		b.uploads++
		b.last++
		b.objects[name] = storedObject{b.last, marker, data}
		fmt.Fprintf(w, `{"generation":"%d","metageneration":"1"}`, b.last)
	case http.MethodDelete:
		delete(b.objects, name)
		w.WriteHeader(http.StatusNoContent)
	case http.MethodGet:
		if !exists {
			http.NotFound(w, r)
			return
		}
		if strings.Contains(r.URL.Path, "/b/") {
			fmt.Fprintf(w, `{"generation":"%d","metageneration":"1","metadata":{%q:%q}}`, object.generation, publicationKey, object.marker)
			return
		}
		w.Header().Set("X-Goog-Generation", strconv.Itoa(object.generation))
		w.Header().Set("X-Goog-Metageneration", "1")
		fmt.Fprint(w, object.data)
	default:
		t.Errorf("unexpected request %s %s", r.Method, r.URL)
	}
}

// states joins the state of every destination.
func (b *fakeBucket) states() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	var states []string
	for _, object := range b.objects {
		states = append(states, object.data)
	}
	return strings.Join(states, "\n")
}

// With bucket state, a killed import leaves the old output, the new one, or a
// refusal that keeps all evidence. Only an upload whose answer was not recorded
// may end in the last way: nothing can tell if it will still arrive.
func TestBucketPublicationKilled(t *testing.T) {
	bucket := &BucketState{Name: "example"}
	if paths := victim(t); paths != nil {
		if err := Publish(t.Context(), batch(paths, "after"), bucket); err != nil {
			t.Fatal(err)
		}
		return
	}
	for _, existing := range []bool{false, true} {
		t.Run(fmt.Sprintf("existing=%v", existing), func(t *testing.T) {
			results := map[string]int{}
			for step, finished := 0, false; !finished; step++ {
				remote, paths := startBucket(t), emptyOrCopied(t, nil)
				if existing {
					if err := Publish(t.Context(), batch(paths, "before"), bucket); err != nil {
						t.Fatal(err)
					}
				}
				finished = !killed(t, "TestBucketPublicationKilled", step, paths)
				var err error
				if hasJournal(paths) {
					err = Recover(t.Context(), paths, bucket)
				}
				if err != nil {
					if !strings.Contains(err.Error(), "outcome unknown") || !hasJournal(paths) {
						t.Fatalf("change %d: %v", step, err)
					}
					results["unknown"]++
					continue
				}
				files := generated(t, paths)
				states := strings.Count(remote.states(), `"after"`)
				_, first := files[filepath.Join("0", "after.tf")]
				_, second := files[filepath.Join("1", "after.tf")]
				switch {
				case states == 2 && first && second:
					results["new"]++
				case states == 0 && !first && !second && !finished:
					results["old"]++
				default:
					t.Fatalf("change %d: mixed output: %v %s", step, files, remote.states())
				}
				if err := Publish(t.Context(), batch(paths, "after"), bucket); err != nil {
					t.Fatalf("change %d: the same import again: %v", step, err)
				}
			}
			// One for each upload, between its two records in the journal.
			if results["unknown"] != 2 || results["old"] == 0 || results["new"] == 0 {
				t.Errorf("results: %v", results)
			}
		})
	}
}
