//go:build !tfm_local

// SPDX-License-Identifier: Apache-2.0

package terraformoutput

import (
	"bytes"
	"encoding/json"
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
