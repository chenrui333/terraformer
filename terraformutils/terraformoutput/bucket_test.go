//go:build !tfm_local

// SPDX-License-Identifier: Apache-2.0

package terraformoutput

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
)

func readBucketUpload(t *testing.T, r *http.Request) (string, string) {
	t.Helper()
	_, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil {
		t.Error(err)
		return "", ""
	}
	body := multipart.NewReader(r.Body, params["boundary"])
	part, err := body.NextPart()
	if err != nil {
		t.Error(err)
		return "", ""
	}
	var object struct{ Metadata map[string]string }
	if err := json.NewDecoder(part).Decode(&object); err != nil {
		t.Error(err)
		return "", ""
	}
	part, err = body.NextPart()
	if err != nil {
		t.Error(err)
		return "", ""
	}
	state, err := io.ReadAll(part)
	if err != nil {
		t.Error(err)
	}
	return object.Metadata[publicationKey], string(state)
}

func TestBucketPublicationUsesBackendKey(t *testing.T) {
	t.Chdir(t.TempDir())
	dir := t.TempDir()
	key := strings.TrimLeft(dir, "/") + "/default.tfstate"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("name"); r.Method != http.MethodPost || got != key {
			t.Errorf("unexpected GCS request %s %q, want POST %q", r.Method, got, key)
		}
		fmt.Fprint(w, `{"generation":"1"}`)
	}))
	defer server.Close()
	t.Setenv("STORAGE_EMULATOR_HOST", server.URL)
	bucket := &BucketState{Name: "example"}
	g := testGeneration(dir+"/./", "after")
	if err := Publish(t.Context(), []Generation{g}, bucket); err != nil {
		t.Fatal(err)
	}
	if prefix := bucket.BackendConfig(g.Path)["prefix"]; prefix != strings.TrimLeft(dir, "/") {
		t.Fatalf("backend prefix = %q", prefix)
	}
	// Distinct local directories can normalize to one GCS prefix.
	absolute := t.TempDir()
	relative := strings.TrimLeft(absolute, "/")
	if filepath.IsAbs(relative) {
		return // Drive-qualified paths don't alias a relative path here.
	}
	a := testGeneration(absolute, "a")
	b := testGeneration(relative, "b")
	if err := Publish(t.Context(), []Generation{a, b}, bucket); err == nil {
		t.Fatal("published two generations to the same backend key")
	}
}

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
					if r.URL.Query().Get("name") == strings.TrimLeft(b, "/")+"/default.tfstate" {
						http.Error(w, "state changed", http.StatusPreconditionFailed)
						return
					}
					w.Header().Set("Content-Type", "application/json")
					fmt.Fprintf(w, `{"generation":"%d"}`, writes)
				case http.MethodGet:
					if strings.HasSuffix(r.URL.Path, strings.TrimLeft(b, "/")+"/default.tfstate") {
						http.NotFound(w, r)
						return
					}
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
			want := []string{"POST:0", "POST:0", "GET:", "DELETE:1"}
			if existing {
				if err := Publish(t.Context(), []Generation{testGeneration(a, "before")}, bucket); err != nil {
					t.Fatal(err)
				}
				defer captureFiles(t, a, "before.tf", manifestName)()
				want = []string{"POST:0", "GET:", "POST:1", "POST:0", "GET:", "POST:2"}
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

func TestBucketPublicationReconcilesAmbiguousClose(t *testing.T) {
	for _, tc := range []string{"committed", "canceled", "another writer", "copied marker", "metadata edited", "unknown"} {
		t.Run(tc, func(t *testing.T) {
			dir := t.TempDir()
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var mu sync.Mutex
			var marker, state string
			var deleted, inspected bool
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				switch r.Method {
				case http.MethodPost:
					marker, state = readBucketUpload(t, r)
					if tc == "canceled" {
						cancel()
					}
					// The body reached GCS, but the commit response is unreadable.
					fmt.Fprint(w, "invalid response")
				case http.MethodGet:
					inspected = true
					if tc == "unknown" {
						http.Error(w, "cannot read metadata", http.StatusForbidden)
						return
					}
					if r.Header.Get("x-goog-if-generation-match") == "47" {
						w.Header().Set("X-Goog-Generation", "47")
						if tc == "copied marker" {
							fmt.Fprint(w, `{"version":4,"serial":89}`)
							return
						}
						fmt.Fprint(w, state)
						return
					}
					if tc == "another writer" {
						marker = "other"
					}
					meta := 1
					if tc == "metadata edited" {
						meta = 2
					}
					fmt.Fprintf(w, `{"generation":"47","metageneration":"%d","metadata":{%q:%q}}`, meta, publicationKey, marker)
				case http.MethodDelete:
					deleted = true
					if r.URL.Query().Get("ifGenerationMatch") != "47" {
						t.Error("unconditional or wrong-generation rollback")
					}
					w.WriteHeader(http.StatusNoContent)
				default:
					t.Errorf("unexpected method %s", r.Method)
					w.WriteHeader(http.StatusBadRequest)
				}
			}))
			defer server.Close()
			t.Setenv("STORAGE_EMULATOR_HOST", server.URL)
			if err := Publish(ctx, []Generation{testGeneration(dir, "after")}, &BucketState{Name: "example"}); err == nil {
				t.Fatal("accepted unconfirmed upload")
			}
			mu.Lock()
			defer mu.Unlock()
			if !inspected || deleted != (tc == "committed" || tc == "canceled") {
				t.Fatalf("inspected=%v, deleted=%v", inspected, deleted)
			}
			assertAbsent(t, dir, "after.tf", stateName, manifestName)
			if tc != "committed" && tc != "canceled" {
				if _, err := os.Stat(filepath.Join(dir, staged, stateName)); err != nil {
					t.Fatalf("lost recovery journal: %v", err)
				}
			} else {
				assertAbsent(t, dir, journal)
			}
		})
	}
}

func TestBucketReplayProtectsProviderMetadata(t *testing.T) {
	const state = `{"version":4,"resources":[{"type":"test_item","name":"before","instances":[{"private":"YWJj"}]}]}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			w.Header().Set("X-Goog-Generation", "1")
			fmt.Fprint(w, state)
		case http.MethodPost:
			if r.URL.Query().Get("ifGenerationMatch") != "0" {
				t.Error("replay attempted to replace remote state")
			}
			fmt.Fprint(w, `{"generation":"1"}`)
		default:
			t.Errorf("unexpected method %s", r.Method)
		}
	}))
	defer server.Close()
	t.Setenv("STORAGE_EMULATOR_HOST", server.URL)
	dir := t.TempDir()
	bucket := &BucketState{Name: "example"}
	before := testGeneration(dir, "before")
	render := before.Render
	before.Render = func(stage string) ([]byte, error) {
		_, err := render(stage)
		return []byte(state), err
	}
	if err := Publish(t.Context(), []Generation{before}, bucket); err != nil {
		t.Fatal(err)
	}
	defer captureFiles(t, dir, "before.tf", manifestName)()
	after := testGeneration(dir, "after")
	after.Replay = true
	if err := Publish(t.Context(), []Generation{after}, bucket); err == nil || !strings.Contains(err.Error(), "direct import") {
		t.Fatalf("expected replay rejection, got %v", err)
	}
	assertAbsent(t, dir, "after.tf", stateName, journal)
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

func TestRecoverInterruptedBucketPublication(t *testing.T) {
	const before = `{"version":4,"resources":[{"type":"test_item","name":"before"}]}`
	for _, tc := range []string{"create", "replace", "lost response", "different generation", "different marker", "copied marker", "changed bytes", "changed metadata", "race"} {
		t.Run(tc, func(t *testing.T) {
			ambiguous := tc == "lost response" || tc == "different marker" || tc == "copied marker"
			conflict := tc != "create" && tc != "replace" && tc != "lost response"
			a, b := t.TempDir(), t.TempDir()
			bucket := &BucketState{Name: "gs://example"}
			var mu sync.Mutex
			var attempt, restored string
			var undone bool
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				match := r.URL.Query().Get("ifGenerationMatch")
				switch r.Method {
				case http.MethodGet:
					if generation := r.Header.Get("x-goog-if-generation-match"); generation == "23" {
						w.Header().Set("X-Goog-Generation", generation)
						if tc == "copied marker" || tc == "changed bytes" {
							fmt.Fprint(w, `{"version":4,"serial":89}`)
							return
						}
						fmt.Fprint(w, `{"version":4,"resources":[{"type":"test_item","name":"after"}]}`)
						return
					}
					if attempt == "" {
						w.Header().Set("X-Goog-Generation", "11")
						w.Header().Set("X-Goog-Metageneration", "3")
						fmt.Fprint(w, before)
						return
					}
					generation, metadata, marker := "23", "1", attempt
					switch tc {
					case "different generation":
						generation = "24" // Another writer even if it copied our metadata.
					case "different marker":
						marker = "other"
					case "changed metadata":
						metadata = "2"
					}
					fmt.Fprintf(w, `{"generation":%q,"metageneration":%q,"metadata":{%q:%q}}`, generation, metadata, publicationKey, marker)
				case http.MethodPost:
					key := strings.TrimLeft(a, "/") + "/default.tfstate"
					if r.URL.Query().Get("name") != key {
						t.Errorf("unexpected object: %s", r.URL)
					}
					marker, state := readBucketUpload(t, r)
					if match == "11" && r.URL.Query().Get("ifMetagenerationMatch") != "3" {
						t.Error("replacement ignored changed metadata")
					}
					if match == "23" {
						if r.URL.Query().Get("ifMetagenerationMatch") != "1" {
							t.Error("restore ignored changed metadata")
						}
						undone, restored = true, state
						fmt.Fprint(w, `{"generation":"27"}`)
						return
					}
					if tc == "replace" && state == before {
						fmt.Fprint(w, `{"generation":"11"}`)
						return
					}
					attempt = marker
					// Verify the durable identity at the wire boundary, before the
					// client can know whether the upload will be acknowledged.
					data, err := os.ReadFile(filepath.Join(a, intentFile))
					var record intent
					if err != nil || json.Unmarshal(data, &record) != nil || record.Remote == nil ||
						record.Remote.Bucket != "example" || record.Remote.Key != key ||
						record.Remote.Attempt == "" || record.Remote.Attempt != attempt ||
						fmt.Sprint(record.Remote.Prior) != match {
						t.Errorf("missing or incorrect durable upload intent: %v", err)
					}
					if ambiguous {
						fmt.Fprint(w, "truncated response")
						return
					}
					fmt.Fprint(w, `{"generation":"23","metageneration":"1"}`)
				case http.MethodDelete:
					if match != "23" || r.URL.Query().Get("ifMetagenerationMatch") != "1" {
						t.Errorf("wrong generation precondition %q", match)
					}
					if tc == "race" {
						http.Error(w, "changed during undo", http.StatusPreconditionFailed)
						return
					}
					undone = true
					w.WriteHeader(http.StatusNoContent)
				default:
					t.Errorf("unexpected method %s", r.Method)
				}
			}))
			defer server.Close()
			t.Setenv("STORAGE_EMULATOR_HOST", server.URL)
			if tc == "replace" {
				if err := Publish(t.Context(), []Generation{testGeneration(a, "before")}, bucket); err != nil {
					t.Fatal(err)
				}
				defer captureFiles(t, a, "before.tf", manifestName)()
			}
			txs, closeWriter := interruptPublication(t, bucket, testGeneration(a, "after"), testGeneration(b, "after"))
			err := txs[0].Remote.upload(t.Context(), txs[0])
			if (err != nil) != ambiguous {
				t.Fatalf("unexpected first upload result: %v", err)
			}
			closeWriter() // No second upload and no in-process rollback.
			paths := []string{b, a}
			if conflict {
				for _, dir := range paths {
					defer captureFiles(t, dir, "after.tf", manifestName, intentFile)()
				}
			}
			for _, wrong := range []*BucketState{nil, {Name: "other"}} {
				if err := Recover(t.Context(), paths, wrong); err == nil {
					t.Fatal("accepted incorrect backend")
				}
			}
			err = Recover(t.Context(), paths, &BucketState{Name: "example"})
			mu.Lock()
			defer mu.Unlock()
			if conflict {
				if err == nil || undone {
					t.Fatalf("overrode competing generation: undone=%v, err=%v", undone, err)
				}
				for _, dir := range paths {
					if _, err := os.Stat(filepath.Join(dir, intentFile)); err != nil {
						t.Fatalf("lost recovery evidence: %v", err)
					}
				}
			} else {
				if err != nil || !undone || (tc == "replace" && restored != before) {
					t.Fatalf("remote recovery failed: undone=%v, err=%v", undone, err)
				}
				for _, dir := range paths {
					assertAbsent(t, dir, journal, "after.tf", stateName)
				}
				assertAbsent(t, b, manifestName)
			}
		})
	}
}

func TestBucketRecoveryLosesReservationDuringInspection(t *testing.T) {
	for _, name := range []string{lockFile, intentFile, pendingFile} {
		t.Run(name, func(t *testing.T) {
			if runtime.GOOS == "windows" && name == lockFile {
				t.Skip("cannot rename an open lock on Windows")
			}
			dir := t.TempDir()
			bucket := &BucketState{Name: "example"}
			root, err := os.OpenRoot(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer root.Close()
			var mu sync.Mutex
			var marker, state string
			var replaced bool
			var deletes int
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				switch r.Method {
				case http.MethodPost:
					marker, state = readBucketUpload(t, r)
					if name == pendingFile {
						fmt.Fprint(w, "lost upload acknowledgement")
						return
					}
					fmt.Fprint(w, `{"generation":"23"}`)
				case http.MethodGet:
					if r.Header.Get("x-goog-if-generation-match") == "" {
						fmt.Fprintf(w, `{"generation":"23","metageneration":"1","metadata":{%q:%q}}`, publicationKey, marker)
						return
					}
					// Replace a reservation between local preflight and remote
					// undo, preserving even the original record's contents.
					if !replaced {
						data, err := root.ReadFile(name)
						if err == nil {
							err = root.Rename(name, name+".held")
						}
						if err == nil {
							err = root.WriteFile(name, data, 0o600)
						}
						if err != nil {
							t.Error(err)
						}
						replaced = true
					}
					w.Header().Set("X-Goog-Generation", "23")
					fmt.Fprint(w, state)
				case http.MethodDelete:
					deletes++
					if r.URL.Query().Get("ifGenerationMatch") != "23" || r.URL.Query().Get("ifMetagenerationMatch") != "1" {
						t.Error("unconditional remote undo")
					}
					w.WriteHeader(http.StatusNoContent)
				default:
					t.Errorf("unexpected method %s", r.Method)
					w.WriteHeader(http.StatusBadRequest)
				}
			}))
			defer server.Close()
			t.Setenv("STORAGE_EMULATOR_HOST", server.URL)
			txs, stop := interruptPublication(t, bucket, testGeneration(dir, "after"))
			err = txs[0].Remote.upload(t.Context(), txs[0])
			if (err != nil) != (name == pendingFile) {
				t.Fatalf("unexpected upload result: %v", err)
			}
			stop()
			if name == pendingFile {
				if err := root.WriteFile(name, []byte(`{"batch":`), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			live := captureFiles(t, dir, "after.tf", manifestName, intentFile, name)
			if err := Recover(t.Context(), []string{dir}, bucket); err == nil {
				t.Error("recovery succeeded after losing its reservation")
			}
			mu.Lock()
			premature := deletes
			mu.Unlock()
			if premature != 0 {
				t.Fatalf("deleted remote state after replacement of %s", name)
			}
			live()
			if err := root.Rename(name+".held", name); err != nil {
				t.Fatal(err)
			}
			if err := Recover(t.Context(), []string{dir}, bucket); err != nil {
				t.Fatal(err)
			}
			mu.Lock()
			defer mu.Unlock()
			if deletes != 1 {
				t.Fatalf("got %d deletes, want one after reservation restored", deletes)
			}
			assertAbsent(t, dir, journal, manifestName, "after.tf")
		})
	}
}

func TestBucketRecoveryPinsObservedGeneration(t *testing.T) {
	for _, progress := range []string{"header", "matching", "matching partial", "conflicting", "conflicting partial"} {
		t.Run(progress, func(t *testing.T) {
			testBucketGenerationPin(t, progress)
		})
	}
}

func testBucketGenerationPin(t *testing.T, progress string) {
	dir := t.TempDir()
	bucket := &BucketState{Name: "example"}
	key := dir + "/default.tfstate" // Original spelling from a pre-normalization journal.
	var mu sync.Mutex
	generation, deletes := 37, 0
	var marker, state string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.Method == http.MethodPost {
			marker, state = readBucketUpload(t, r)
			fmt.Fprint(w, "lost acknowledgement")
			return
		}
		if !strings.HasSuffix(r.URL.Path, "/"+key) {
			t.Errorf("recovery changed the original key: %s", r.URL.Path)
		}
		switch r.Method {
		case http.MethodGet:
			if r.Header.Get("x-goog-if-generation-match") != "" {
				w.Header().Set("X-Goog-Generation", fmt.Sprint(generation))
				fmt.Fprint(w, state)
				return
			}
			fmt.Fprintf(w, `{"generation":"%d","metadata":{%q:%q}}`, generation, publicationKey, marker)
		case http.MethodDelete:
			deletes++
			// Another writer copies even the identical bytes and marker.
			// The first undo loses its CAS, the next must not adopt the copy.
			if generation == 37 {
				generation = 42
				http.Error(w, "generation changed", http.StatusPreconditionFailed)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("unexpected method %s", r.Method)
		}
	}))
	defer server.Close()
	t.Setenv("STORAGE_EMULATOR_HOST", server.URL)
	txs, closeWriter := interruptPublication(t, bucket, testGeneration(dir, "after"))
	tx := txs[0]
	if err := tx.Remote.upload(t.Context(), tx); err == nil {
		t.Fatal("expected lost acknowledgement")
	}
	tx.Remote.Key = key
	if err := tx.save(); err != nil {
		t.Fatal(err)
	}
	pending := []byte(`{"batch":`)
	wantDeletes := 1
	if progress != "header" {
		// The previous process learned the generation but died before
		// installing the updated intent, possibly mid-write.
		tx.Remote.Written = 37
		if strings.HasPrefix(progress, "conflicting") {
			tx.Remote.Written = 31
			wantDeletes = 0
		}
		var err error
		pending, err = json.Marshal(tx.intent)
		if err != nil {
			t.Fatal(err)
		}
		if strings.HasSuffix(progress, "partial") {
			pending = pending[:len(pending)-2] // Generation digits, no closing braces.
		}
	}
	if err := os.WriteFile(filepath.Join(dir, pendingFile), pending, 0o600); err != nil {
		t.Fatal(err)
	}
	closeWriter()
	for range 2 {
		if err := Recover(t.Context(), []string{dir}, bucket); err == nil {
			t.Fatal("adopted another writer's generation")
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if deletes != wantDeletes {
		t.Fatalf("got %d conditional deletes, want %d", deletes, wantDeletes)
	}
	if _, err := os.Stat(filepath.Join(dir, intentFile)); err != nil {
		t.Fatal(err)
	}
}

func TestBucketRecoveryReconcilesUndo(t *testing.T) {
	for _, tc := range []string{"delete retried", "restore retried", "restore malformed", "restore not applied", "restore corrupted", "delete inaccessible", "restore inaccessible"} {
		t.Run(tc, func(t *testing.T) {
			dir := t.TempDir()
			bucket := &BucketState{Name: "example"}
			created := strings.HasPrefix(tc, "delete")
			denyInspection := strings.HasSuffix(tc, "inaccessible")
			var mu sync.Mutex
			var generation, attempts int
			var marker, state string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				match := r.URL.Query().Get("ifGenerationMatch")
				switch r.Method {
				case http.MethodGet:
					if denyInspection && attempts != 0 {
						http.Error(w, "cannot inspect undo", http.StatusForbidden)
						return
					}
					if generation == 0 {
						http.NotFound(w, r)
						return
					}
					if strings.HasPrefix(r.URL.Path, "/example/") {
						w.Header().Set("X-Goog-Generation", fmt.Sprint(generation))
						fmt.Fprint(w, state)
						return
					}
					fmt.Fprintf(w, `{"generation":"%d","metadata":{%q:%q}}`, generation, publicationKey, marker)
				case http.MethodPost:
					m, body := readBucketUpload(t, r)
					undo := strings.HasPrefix(m, "undo-")
					if undo {
						attempts++
					}
					if match != fmt.Sprint(generation) {
						http.Error(w, "changed", http.StatusPreconditionFailed)
						return
					}
					if undo && tc == "restore not applied" {
						fmt.Fprint(w, `{}`) // No generation, no write.
						return
					}
					generation++
					marker, state = m, body
					if !undo {
						fmt.Fprintf(w, `{"generation":"%d"}`, generation)
						return
					}
					switch tc {
					case "restore retried":
						http.Error(w, "response lost", http.StatusServiceUnavailable)
					case "restore corrupted":
						state = `{"version":4,"serial":99}`
						fmt.Fprint(w, "truncated response")
					default:
						fmt.Fprint(w, "truncated response")
					}
				case http.MethodDelete:
					attempts++
					if generation == 0 {
						http.NotFound(w, r)
						return
					}
					if match != fmt.Sprint(generation) {
						t.Errorf("wrong delete precondition %q", match)
					}
					generation = 0
					if denyInspection {
						http.NotFound(w, r) // A replay after the delete committed.
						return
					}
					http.Error(w, "response lost", http.StatusServiceUnavailable)
				default:
					t.Errorf("unexpected method %s", r.Method)
				}
			}))
			defer server.Close()
			t.Setenv("STORAGE_EMULATOR_HOST", server.URL)
			if !created {
				if err := Publish(t.Context(), []Generation{testGeneration(dir, "before")}, bucket); err != nil {
					t.Fatal(err)
				}
			}
			txs, closeWriter := interruptPublication(t, bucket, testGeneration(dir, "after"))
			if err := txs[0].Remote.upload(t.Context(), txs[0]); err != nil {
				t.Fatal(err)
			}
			closeWriter()
			live := captureFiles(t, dir, "after.tf", manifestName, intentFile)
			err := Recover(t.Context(), []string{dir}, bucket)
			if strings.HasSuffix(tc, "inaccessible") {
				if err == nil || !strings.Contains(err.Error(), "403") {
					t.Fatalf("expected denied inspection after ambiguous undo: %v", err)
				}
				live()
				mu.Lock()
				denyInspection = false
				mu.Unlock()
				err = Recover(t.Context(), []string{dir}, bucket)
			}
			mu.Lock()
			defer mu.Unlock()
			if strings.HasSuffix(tc, "inaccessible") && attempts != 1 {
				t.Fatalf("recovery attempted undo %d times after a lost response", attempts)
			}
			if strings.HasSuffix(tc, "retried") && attempts != 2 {
				t.Fatalf("expected conditional retry, got %d undo requests", attempts)
			}
			if tc == "restore not applied" || tc == "restore corrupted" {
				if err == nil {
					t.Fatal("accepted unverified restore")
				}
				for _, file := range []string{"after.tf", intentFile, backup + stateName} {
					if _, err := os.Stat(filepath.Join(dir, file)); err != nil {
						t.Error(err)
					}
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if created {
				if generation != 0 {
					t.Fatal("created object survived rollback")
				}
				assertAbsent(t, dir, manifestName)
			} else if !strings.Contains(state, `"name":"before"`) || generation != 3 {
				t.Fatal("did not restore original state exactly once")
			}
			assertAbsent(t, dir, journal, "after.tf")
		})
	}
}

func TestBucketRecoveryBeforeAndDuringUpload(t *testing.T) {
	for _, started := range []bool{false, true} {
		t.Run(fmt.Sprintf("started=%v", started), func(t *testing.T) {
			dir := t.TempDir()
			bucket := &BucketState{Name: "example"}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.Method == http.MethodPost && r.URL.Query().Get("ifGenerationMatch") == "0":
					fmt.Fprint(w, `{"generation":"17"}`)
				case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/example/"):
					w.Header().Set("X-Goog-Generation", "17")
					fmt.Fprint(w, `{"version":4,"resources":[{"type":"test_item","name":"before"}]}`)
				case started && r.Method == http.MethodPost:
					fmt.Fprint(w, "lost upload acknowledgement")
				case started && r.Method == http.MethodGet:
					fmt.Fprint(w, `{"generation":"17"}`)
				default:
					t.Errorf("unexpected recovery operation: %s %s", r.Method, r.URL)
					w.WriteHeader(http.StatusBadRequest)
				}
			}))
			defer server.Close()
			t.Setenv("STORAGE_EMULATOR_HOST", server.URL)
			if err := Publish(t.Context(), []Generation{testGeneration(dir, "before")}, bucket); err != nil {
				t.Fatal(err)
			}
			original := captureFiles(t, dir, "before.tf", manifestName)
			txs, closeWriter := interruptPublication(t, bucket, testGeneration(dir, "after"))
			if started {
				if err := txs[0].Remote.upload(t.Context(), txs[0]); err == nil {
					t.Fatal("expected lost acknowledgement")
				}
			}
			closeWriter()
			if !started {
				// No upload was attempted, but a damaged prior download must
				// still block rollback before any local files change.
				path := filepath.Join(dir, backup, stateName)
				prior, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte("damage"), 0o600); err != nil {
					t.Fatal(err)
				}
				live := captureFiles(t, dir, "after.tf", manifestName, intentFile)
				if err := Recover(t.Context(), []string{dir}, bucket); err == nil {
					t.Fatal("accepted damaged remote backup")
				}
				live()
				assertAbsent(t, dir, rolledBackFile)
				if err := os.WriteFile(path, prior, 0o600); err != nil {
					t.Fatal(err)
				}
				if err := Recover(t.Context(), []string{dir}, bucket); err != nil {
					t.Fatal(err)
				}
				original()
				assertAbsent(t, dir, journal, "after.tf")
				return
			}
			defer captureFiles(t, dir, "after.tf", manifestName, intentFile, backup+stateName)()
			for range 2 {
				if err := Recover(t.Context(), []string{dir}, bucket); err == nil || !strings.Contains(err.Error(), "manually") {
					t.Fatalf("prior generation cannot disprove a pending replacement: %v", err)
				}
			}
		})
	}
}

func TestBucketPublicationRetryBudget(t *testing.T) {
	for _, lastStatus := range []int{http.StatusGatewayTimeout, http.StatusPreconditionFailed} {
		t.Run(http.StatusText(lastStatus), func(t *testing.T) {
			testBucketDelayedCommit(t, lastStatus)
		})
	}
}

func testBucketDelayedCommit(t *testing.T, lastStatus int) {
	dir := t.TempDir()
	bucket := &BucketState{Name: "example"}
	var mu sync.Mutex
	var attempts int
	var visible, deleted bool
	var marker, state string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch r.Method {
		case http.MethodPost:
			attempts++
			m, s := readBucketUpload(t, r)
			if (marker != "" && marker != m) || r.URL.Query().Get("ifGenerationMatch") != "0" {
				t.Error("retry lost conditional upload identity")
			}
			marker, state = m, s
			if attempts > 3 {
				t.Error("retried past the request budget")
				fmt.Fprint(w, `{"generation":"54"}`)
				return
			}
			if attempts == 3 {
				http.Error(w, "final response", lastStatus)
				return
			}
			http.Error(w, "upstream timeout", http.StatusGatewayTimeout)
		case http.MethodGet:
			if !visible {
				http.NotFound(w, r)
				return
			}
			if r.Header.Get("x-goog-if-generation-match") == "54" {
				w.Header().Set("X-Goog-Generation", "54")
				fmt.Fprint(w, state)
				return
			}
			fmt.Fprintf(w, `{"generation":"54","metadata":{%q:%q}}`, publicationKey, marker)
		case http.MethodDelete:
			deleted = r.URL.Query().Get("ifGenerationMatch") == "54"
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("unexpected method %s", r.Method)
		}
	}))
	defer server.Close()
	t.Setenv("STORAGE_EMULATOR_HOST", server.URL)
	if err := Publish(t.Context(), []Generation{testGeneration(dir, "after")}, bucket); err == nil {
		t.Fatal("accepted ambiguous upload")
	}
	// A timed-out request may still commit after repeated inspections,
	// including when the final SDK retry received a precondition failure.
	for range 2 {
		if err := Recover(t.Context(), []string{dir}, bucket); err == nil || !strings.Contains(err.Error(), "manually") {
			t.Fatalf("absence cannot disprove a pending creation: %v", err)
		}
	}
	mu.Lock()
	visible = true
	mu.Unlock()
	if err := Recover(t.Context(), []string{dir}, bucket); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if attempts != 3 || !deleted {
		t.Fatalf("attempts=%d, deleted=%v", attempts, deleted)
	}
	assertAbsent(t, dir, journal, "after.tf", manifestName)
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
	assertAbsent(t, bad.Path, "bad.tf", stateName, manifestName, journal)
}
