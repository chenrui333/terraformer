// SPDX-License-Identifier: Apache-2.0

package kubernetes

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/chenrui333/terraformer/providers/kubernetes/cluster"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/rest"
)

// coreServer encodes the published API types, one object for each page.
func coreServer(t *testing.T, resource string, objects ...runtime.Object) *cluster.Client {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/api/v1/"+resource {
			t.Errorf("unexpected request %s %s", r.Method, r.URL)
		}
		page := len(r.URL.Query().Get("continue"))
		next := ""
		if page+1 < len(objects) {
			next = r.URL.Query().Get("continue") + "x"
		}
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(map[string]any{
			"metadata": map[string]string{"continue": next}, "items": objects[page : page+1],
		}); err != nil {
			t.Error(err)
		}
	}))
	t.Cleanup(server.Close)
	client, err := cluster.NewClient(&rest.Config{Host: server.URL})
	if err != nil {
		t.Fatal(err)
	}
	return client
}
