// SPDX-License-Identifier: Apache-2.0

package commercetools

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestChannelDiscoveryRejectsRepeatedPage(t *testing.T) {
	pages := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/oauth/token":
			_, _ = io.WriteString(w, `{"access_token":"fixture","token_type":"Bearer"}`)
		case "/warehouse/channels":
			pages++
			if pages > 2 {
				http.Error(w, "pagination did not stop", http.StatusBadRequest)
				return
			}
			_, _ = io.WriteString(w, `{"limit":1,"count":1,"results":[{"id":"channel-id","key":"east"}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	var g ChannelGenerator
	g.SetArgs(map[string]interface{}{
		"client_id": "inventory", "client_secret": "fixture", "client_scope": "view_products:warehouse",
		"project_key": "warehouse", "base_url": server.URL, "token_url": server.URL,
	})
	if err := g.InitResources(); err == nil || !strings.Contains(err.Error(), "channel IDs did not advance") {
		t.Fatalf("expected a non-advancing channel page error, got %v", err)
	}
}
