//go:build !tfm_local

// SPDX-License-Identifier: Apache-2.0

package terraformoutput

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRecoverPendingProgress(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("pending data authorized a request: %s", r.Method)
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer server.Close()
	t.Setenv("STORAGE_EMULATOR_HOST", server.URL)
	bucket := &BucketState{Name: "example"}
	for _, tc := range []string{"attempt", "partial attempt", "other object", "other generation"} {
		t.Run(tc, func(t *testing.T) {
			dir := t.TempDir()
			txs, closeWriter := interruptPublication(t, bucket, testGeneration(dir, "live"))
			closeWriter()
			pending := txs[0].intent
			pending.Remote.Attempt = "upload-attempt"
			switch tc {
			case "other object":
				pending.Remote.Key += "-other"
			case "other generation":
				pending.Remote.Prior++
			}
			data, err := json.Marshal(pending)
			if err != nil {
				t.Fatal(err)
			}
			if tc == "partial attempt" {
				data = data[:bytes.Index(data, []byte("upload-attempt"))+4]
			}
			if err := os.WriteFile(filepath.Join(dir, pendingFile), data, 0o600); err != nil {
				t.Fatal(err)
			}
			if strings.HasPrefix(tc, "other") {
				defer captureFiles(t, dir, "live.tf", manifestName, intentFile, pendingFile)()
				if err := Recover(t.Context(), []string{dir}, bucket); err == nil || !strings.Contains(err.Error(), "pending publication record") {
					t.Fatalf("expected conflicting pending record, got %v", err)
				}
				return
			}
			if err := Recover(t.Context(), []string{dir}, bucket); err != nil {
				t.Fatal(err)
			}
			assertAbsent(t, dir, journal, "live.tf", manifestName)
		})
	}
}

func TestRecoverStagedBucketCrash(t *testing.T) {
	for _, tc := range []string{"first publication", "downloaded", "partial download", "peer recorded"} {
		for _, passBucket := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/bucket=%v", tc, passBucket), func(t *testing.T) {
				recovering := false
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					switch {
					case recovering:
						t.Errorf("recovery of staged output contacted GCS: %s", r.Method)
						w.WriteHeader(http.StatusBadRequest)
					case r.Method == http.MethodPost:
						fmt.Fprint(w, `{"generation":"17"}`)
					default:
						w.Header().Set("X-Goog-Generation", "17")
						fmt.Fprint(w, `{"version":4,"resources":[{"type":"test_item","name":"before"}]}`)
					}
				}))
				defer server.Close()
				t.Setenv("STORAGE_EMULATOR_HOST", server.URL)
				bucket := &BucketState{Name: "example"}
				paths := []string{t.TempDir(), t.TempDir()}
				if tc != "first publication" {
					if err := Publish(t.Context(), []Generation{testGeneration(paths[0], "before"), testGeneration(paths[1], "before")}, bucket); err != nil {
						t.Fatal(err)
					}
				}
				live := captureLive(t, paths)
				var transactions []*transaction
				for _, path := range paths {
					tx, err := begin(path)
					if err != nil {
						t.Fatal(err)
					}
					transactions = append(transactions, tx)
					tx.ID, tx.Leader, tx.Path = "batch", paths[0], path
					if err := tx.prepare(t.Context(), testGeneration(path, "after"), true); err != nil {
						t.Fatal(err)
					}
				}
				client, err := bucket.prepare(t.Context(), transactions)
				if err != nil {
					t.Fatal(err)
				}
				if err := client.Close(); err != nil {
					t.Fatal(err)
				}
				switch tc {
				case "partial download":
					writeJournal(t, transactions[1], backup+stateName, `{"version":4`)
				case "peer recorded":
					if err := transactions[1].prepareJournal(); err != nil {
						t.Fatal(err)
					}
				}
				if err := closeTransactions(transactions); err != nil {
					t.Fatal(err)
				}
				recovering = true
				if !passBucket {
					bucket = nil
				}
				if err := Recover(t.Context(), paths, bucket); err != nil {
					t.Fatal(err)
				}
				live()
				for _, path := range paths {
					assertAbsent(t, path, journal)
				}
			})
		}
	}
}
