//go:build !tfm_local

// SPDX-License-Identifier: Apache-2.0

package terraformoutput

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
)

type storedObject struct {
	generation, metageneration int
	marker, data               string
}

// fakeBucket keeps objects with generations and honors preconditions.
type fakeBucket struct {
	mu      sync.Mutex
	last    int
	objects map[string]storedObject
	uploads int
	arrival func() // runs once before the next upload
	// answer replaces the answer to a request that carries the end of a state.
	// The object is stored first if lost is true. Status 0 closes the connection.
	answer   func(request int) (status int, lost, replace bool)
	corrupt  bool // Change the next state on its way.
	requests []string
	sessions map[string]*uploadSession
}

func startBucket(t *testing.T) *fakeBucket {
	t.Helper()
	b := &fakeBucket{objects: map[string]storedObject{}, last: 10, sessions: map[string]*uploadSession{}}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { b.serve(t, w, r) }))
	t.Cleanup(server.Close)
	t.Setenv("STORAGE_EMULATOR_HOST", server.URL)
	return b
}

func (b *fakeBucket) serve(t *testing.T, w http.ResponseWriter, r *http.Request) {
	if arrival := b.arrival; arrival != nil && r.Method == http.MethodPost {
		b.arrival = nil
		// It can cancel the client, which then stops sending.
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		arrival()
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if session := b.sessions[r.URL.Query().Get("upload_id")]; session != nil {
		b.resume(t, w, r, session)
		return
	}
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
	metadata := r.URL.Query().Get("ifMetagenerationMatch")
	// An upload is compared when it is complete.
	if r.Method != http.MethodPost && (match != "" && match != strconv.Itoa(object.generation) || metadata != "" && metadata != strconv.Itoa(object.metageneration)) {
		http.Error(w, "generation", http.StatusPreconditionFailed)
		return
	}
	switch r.Method {
	case http.MethodPost:
		b.receive(t, w, r, name)
	case http.MethodDelete:
		delete(b.objects, name)
		w.WriteHeader(http.StatusNoContent)
	case http.MethodGet:
		if !exists {
			http.NotFound(w, r)
			return
		}
		if strings.Contains(r.URL.Path, "/b/") {
			fmt.Fprintf(w, `{"generation":"%d","metageneration":"%d","metadata":{%q:%q}}`, object.generation, object.metageneration, publicationKey, object.marker)
			return
		}
		w.Header().Set("X-Goog-Generation", strconv.Itoa(object.generation))
		w.Header().Set("X-Goog-Metageneration", strconv.Itoa(object.metageneration))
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

// arrive completes the uploads that the journals say were sent.
func (b *fakeBucket) arrive(t *testing.T, paths []string) {
	t.Helper()
	for _, path := range paths {
		var record intent
		data, err := os.ReadFile(filepath.Join(path, intentFile))
		if err := errors.Join(err, json.Unmarshal(data, &record)); err != nil {
			t.Fatal(err)
		}
		if record.Remote.Attempt == "" || record.Remote.Written != 0 {
			continue
		}
		state, err := os.ReadFile(filepath.Join(path, staged, stateName))
		if err != nil {
			t.Fatal(err)
		}
		b.last++
		b.objects[record.Remote.Key] = storedObject{b.last, 1, record.Remote.Attempt, string(state)}
	}
}

// With bucket state, a killed import leaves the old output, the new one, or a
// refusal that keeps all evidence. Only an upload whose answer was not recorded
// may end in the last way, and only if it creates the state.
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
					remote.arrive(t, paths)
					if err := Recover(t.Context(), paths, bucket); err != nil {
						t.Fatalf("change %d: recovery after the arrival: %v", step, err)
					}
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
				for range 2 {
					if step%8 != 0 && !finished {
						break
					}
					uploads := remote.uploads
					if err := Publish(t.Context(), batch(paths, "after"), bucket); err != nil {
						t.Fatalf("change %d: the same import again: %v", step, err)
					}
					if states == 2 && remote.uploads != uploads {
						t.Fatalf("change %d: uploaded identical state again", step)
					}
					states = 2
				}
			}
			// One for each new state, between the two records of its upload.
			unknown := 2
			if existing {
				unknown = 0
			}
			if results["unknown"] != unknown || results["old"] == 0 || results["new"] == 0 {
				t.Errorf("results: %v", results)
			}
		})
	}
}

// A foreign or changed object must show before another scope is written.
func TestPreflightReadsBucket(t *testing.T) {
	remote, paths, bucket := startBucket(t), stagedPaths(t, 2, false), &BucketState{Name: "example"}
	key := bucket.stateKey(paths[1])
	check := func(want string) {
		t.Helper()
		uploads := remote.uploads
		err := Preflight(t.Context(), batch(paths, "after"), bucket)
		if (err == nil) != (want == "") || err != nil && (!strings.Contains(err.Error(), want) || !strings.Contains(err.Error(), key)) {
			t.Errorf("got %v, want %q", err, want)
		}
		if remote.uploads != uploads {
			t.Error("a check wrote to the bucket")
		}
	}
	check("")
	remote.objects[key] = storedObject{generation: 7, metageneration: 1, data: "{}"}
	check("unmanaged state")
	delete(remote.objects, key)
	if err := Publish(t.Context(), batch(paths, "before"), bucket); err != nil {
		t.Fatal(err)
	}
	check("")
	remote.objects[key] = storedObject{generation: 99, metageneration: 1, data: "{}"}
	check("modified remote state")
	delete(remote.objects, key)
	check("doesn't exist")
}

// loseUpload stops an import after its upload was sent. The returned function
// lets the upload arrive, with the preconditions of the request.
func (b *fakeBucket) loseUpload(t *testing.T, path string) (arrive func() bool) {
	t.Helper()
	transactions, closeWriter := interruptPublication(t, &BucketState{Name: "example"}, stagedGeneration(path, "after"))
	remote := transactions[0].Remote
	remote.Attempt = "lost"
	if err := transactions[0].save(); err != nil {
		t.Fatal(err)
	}
	closeWriter()
	data, err := os.ReadFile(filepath.Join(path, staged, stateName))
	if err != nil {
		t.Fatal(err)
	}
	sent := b.objects[remote.Key]
	return func() bool {
		b.mu.Lock()
		defer b.mu.Unlock()
		if now := b.objects[remote.Key]; now.generation != sent.generation || now.metageneration != sent.metageneration {
			return false
		}
		b.last++
		b.objects[remote.Key] = storedObject{b.last, 1, remote.Attempt, string(data)}
		return true
	}
}

// Nothing proves that the first upload of a state will not arrive. Recovery
// must not finish and then see it create a state that nobody knows.
func TestLostFirstUpload(t *testing.T) {
	remote, path, bucket := startBucket(t), stagedPaths(t, 1, false), &BucketState{Name: "example"}
	arrive := remote.loseUpload(t, path[0])
	for range 2 {
		err := Recover(t.Context(), path, bucket)
		if err == nil {
			t.Errorf("recovery finished; the upload arrives later: %v, state %q", arrive(), remote.states())
			return
		}
		if !strings.Contains(err.Error(), "outcome unknown") || !strings.Contains(err.Error(), "may have been sent") || !strings.Contains(err.Error(), "gs://example/"+bucket.stateKey(path[0])) || !hasJournal(path) {
			t.Fatalf("got %v", err)
		}
	}
	if !arrive() {
		t.Fatal("something else holds the object")
	}
	if err := Recover(t.Context(), path, bucket); err != nil || remote.states() != "" || hasJournal(path) {
		t.Errorf("after the arrival: %v, %q", err, remote.states())
	}
}

// Recovery takes the generation that a lost replacement expects. It can then
// arrive before, but never after.
func TestLostReplacement(t *testing.T) {
	for _, tc := range []string{"arrives after recovery", "arrives before recovery", "arrives during recovery", "metadata edited"} {
		t.Run(tc, func(t *testing.T) {
			remote, path, bucket := startBucket(t), stagedPaths(t, 1, false), &BucketState{Name: "example"}
			if err := Publish(t.Context(), batch(path, "before"), bucket); err != nil {
				t.Fatal(err)
			}
			key := bucket.stateKey(path[0])
			before, files := remote.objects[key], generated(t, path)
			before.metageneration = 3
			remote.objects[key] = before
			arrive := remote.loseUpload(t, path[0])
			if strings.HasPrefix(tc, "arrives before") && !arrive() {
				t.Fatal("did not arrive")
			}
			if strings.HasSuffix(tc, "edited") {
				before.metageneration++
				remote.objects[key] = before
			}
			if tc == "arrives during recovery" {
				remote.arrival = func() { arrive() }
			}
			if err := Recover(t.Context(), path, bucket); err != nil || hasJournal(path) || remote.arrival != nil {
				t.Fatal(err)
			}
			if arrive() {
				t.Error("the lost upload arrived after recovery")
			}
			now := remote.objects[key]
			if now.data != before.data || !maps.Equal(files, generated(t, path)) {
				t.Errorf("did not restore the old output: %+v", now)
			}
			if tc == "metadata edited" && now != before {
				t.Errorf("overwrote the edit of another program: %+v", now)
			}
		})
	}
}

// The numbers in a journal are no proof of what the object contains. Even with
// an intact backup, recovery must not write over a state that it does not know.
func TestLostReplacementChecksLiveState(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(record *remoteState, live *storedObject)
	}{
		{"numbers of a newer state", func(record *remoteState, live *storedObject) {
			record.Prior, record.PriorMeta = int64(live.generation), int64(live.metageneration)
		}},
		{"newer state with edited metadata", func(record *remoteState, live *storedObject) {
			live.metageneration++
			record.Prior, record.PriorMeta = int64(live.generation), 1
		}},
		{"metageneration ahead of the object", func(record *remoteState, live *storedObject) {
			live.data = `{"version":4,"resources":[{"type":"test_item","name":"before"}]}`
			record.Prior, record.PriorMeta = int64(live.generation), int64(live.metageneration)+1
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			remote, path, bucket := startBucket(t), stagedPaths(t, 1, false), &BucketState{Name: "example"}
			if err := Publish(t.Context(), batch(path, "before"), bucket); err != nil {
				t.Fatal(err)
			}
			remote.loseUpload(t, path[0])
			key := bucket.stateKey(path[0])
			live := storedObject{77, 1, "other", `{"version":4,"serial":9}`}
			record := filepath.Join(path[0], intentFile)
			var damaged intent
			data, err := os.ReadFile(record)
			if err := errors.Join(err, json.Unmarshal(data, &damaged)); err != nil {
				t.Fatal(err)
			}
			tc.edit(damaged.Remote, &live)
			remote.objects[key] = live
			data, err = json.Marshal(damaged)
			if err := errors.Join(err, os.WriteFile(record, data, 0o600)); err != nil {
				t.Fatal(err)
			}
			files := generated(t, path)
			if err := Recover(t.Context(), path, bucket); err == nil || !hasJournal(path) {
				t.Errorf("recovered over an unknown state: %v", err)
			}
			if remote.objects[key] != live || !maps.Equal(files, generated(t, path)) {
				t.Errorf("changed the output: %+v", remote.objects[key])
			}
		})
	}
}
