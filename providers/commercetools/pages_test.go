// SPDX-License-Identifier: Apache-2.0

package commercetools

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

func listIDs(t *testing.T, service string, page func(r *http.Request) string) ([]string, error) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/oauth/token" {
			_, _ = io.WriteString(w, `{"access_token":"fixture","token_type":"Bearer"}`)
			return
		}
		if !strings.HasPrefix(r.URL.Path, "/warehouse/") {
			t.Errorf("unexpected request: %s", r.URL)
		}
		_, _ = io.WriteString(w, page(r))
	}))
	defer server.Close()
	p := &CommercetoolsProvider{}
	generator := p.GetSupportedService()[service]
	generator.SetArgs(map[string]interface{}{
		"client_id": "inventory", "client_secret": "fixture", "client_scope": "view_products:warehouse",
		"project_key": "warehouse", "base_url": server.URL, "token_url": server.URL,
	})
	err := generator.InitResources()
	var ids []string
	for _, r := range generator.GetResources() {
		ids = append(ids, r.InstanceState.ID)
	}
	return ids, err
}

// A query without a limit returns 20 objects and reports success.
func TestEveryPageIsImported(t *testing.T) {
	const object = `{"id":"%s","key":"%[1]s","container":"c","destination":{"type":"SQS"}}`
	for service := range (&CommercetoolsProvider{}).GetSupportedService() {
		t.Run(service, func(t *testing.T) {
			ids, err := listIDs(t, service, func(r *http.Request) string {
				query := r.URL.Query()
				switch last := query.Get("var.lastId"); {
				case last == "":
					return fmt.Sprintf(`{"limit":1,"count":1,"total":2,"results":[`+object+`]}`, "a")
				case last == "a" && query.Get("where") == "id > :lastId" && query.Get("sort") == "id asc":
					return fmt.Sprintf(`{"limit":2,"count":1,"total":2,"results":[`+object+`]}`, "b")
				default:
					t.Errorf("unexpected page: %s", r.URL)
					return `{"results":[]}`
				}
			})
			if err != nil || !slices.Equal(ids, []string{"a", "b"}) {
				t.Errorf("imported %v: %v", ids, err)
			}
			_, err = listIDs(t, service, func(*http.Request) string {
				return fmt.Sprintf(`{"limit":1,"count":1,"results":[`+object+`]}`, "a")
			})
			if err == nil || !strings.Contains(err.Error(), "did not advance") {
				t.Errorf("a repeated page returned %v", err)
			}
		})
	}
}
