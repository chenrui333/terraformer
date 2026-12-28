// SPDX-License-Identifier: Apache-2.0

package azuread

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
	"github.com/hashicorp/go-azure-sdk/sdk/client/msgraph"
	"github.com/hashicorp/go-azure-sdk/sdk/environments"
	"golang.org/x/oauth2"
)

type graphTestAuthorizer struct{}

func (graphTestAuthorizer) Token(context.Context, *http.Request) (*oauth2.Token, error) {
	return &oauth2.Token{AccessToken: "fixture"}, nil
}

func (graphTestAuthorizer) AuxiliaryTokens(context.Context, *http.Request) ([]*oauth2.Token, error) {
	return nil, nil
}

type graphTransport http.HandlerFunc

func (h graphTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	recorder := httptest.NewRecorder()
	h(recorder, req)
	resp := recorder.Result()
	resp.Request = req
	return resp, nil
}

func graphFixture(t *testing.T, handler http.HandlerFunc) *msgraph.Client {
	t.Helper()
	transport := graphTransport(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.Header.Get("Authorization") != "Bearer fixture" {
			t.Error("expected authenticated GET on every page")
			http.Error(w, "denied", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		handler(w, r)
	})
	service := &AzureADService{}
	service.SetArgs(map[string]any{"tenant_id": "tenant", "client_id": "client", "client_secret": "fixture", "environment": environments.AzurePublic()})
	graph, err := service.graphClient(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if graph.BaseUri != "https://graph.microsoft.com/v1.0" {
		t.Fatalf("unexpected Graph endpoint: %s", graph.BaseUri)
	}
	graph.SetAuthorizer(graphTestAuthorizer{})
	graph.SetTransport(transport)
	return graph
}

func TestGraphDirectoryDiscovery(t *testing.T) {
	for _, tc := range []struct{ kind, path string }{
		{"user", "/users"},
		{"application", "/applications"},
		{"group", "/groups"},
		{"service_principal", "/servicePrincipals"},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			graph := graphFixture(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/v1.0"+tc.path || r.URL.Query().Get("$select") != "id,displayName" {
					t.Errorf("unexpected Graph request: %s", r.URL)
				}
				_, _ = io.WriteString(w, `{"value":[{"id":"one","displayName":"same"},{"id":"two","displayName":"same"}]}`)
			})
			service := &AzureADService{}
			if err := service.discoverDirectoryObjects(t.Context(), graph, tc.kind); err != nil {
				t.Fatal(err)
			}
			if len(service.Resources) != 2 {
				t.Fatalf("expected both objects, got %d", len(service.Resources))
			}
			for i, id := range []string{"one", "two"} {
				r := service.Resources[i]
				if r.InstanceState.ID != tc.path+"/"+id || r.ResourceName != terraformutils.TfSanitize("same-"+id) || r.InstanceInfo.Type != "azuread_"+tc.kind {
					t.Fatalf("incorrect refresh identity: %+v", r)
				}
			}
		})
	}
}

func TestGraphAssignmentDiscovery(t *testing.T) {
	const path = "/v1.0/servicePrincipals/target/appRoleAssignedTo"
	filtered := false
	graph := graphFixture(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1.0/servicePrincipals/other/appRoleAssignedTo":
			if filtered {
				t.Error("read assignments of a service principal that filters exclude")
			}
			_, _ = io.WriteString(w, `{"value":[]}`)
		case "/v1.0/servicePrincipals":
			switch r.URL.RawQuery {
			case "$select=id":
				_, _ = io.WriteString(w, `{"value":[{"id":"other"}],"@odata.nextLink":"https://graph.microsoft.com/v1.0/servicePrincipals?$skiptoken=A%2BB"}`)
			case "$skiptoken=A%2BB":
				_, _ = io.WriteString(w, `{"value":[{"id":"target"}]}`)
			default:
				t.Errorf("unexpected parent query %s", r.URL.RawQuery)
			}
		case path:
			switch r.URL.RawQuery {
			case "$select=id,principalId,principalDisplayName,principalType,resourceId":
				_, _ = io.WriteString(w, `{"value":[{"principalType":"User"}],"@odata.nextLink":"https://graph.microsoft.com`+path+`?$skiptoken=next"}`)
			case "$skiptoken=next":
				_, _ = io.WriteString(w, `{"value":[{"id":"assignment","principalId":"grantee","principalDisplayName":"display","principalType":"ServicePrincipal","resourceId":"target"}]}`)
			default:
				t.Errorf("unexpected assignment query %s", r.URL.RawQuery)
			}
		default:
			t.Errorf("unexpected parent or resource path %s", r.URL.Path)
			http.NotFound(w, r)
		}
	})
	unfiltered, skips := &AppRoleAssignmentServiceGenerator{}, &importreport.Skips{}
	unfiltered.CollectSkips(skips)
	if err := unfiltered.discoverAssignments(t.Context(), graph); err != nil {
		t.Fatal(err)
	}
	if want := []importreport.Skip{{Reason: importreport.ReasonUnsupported, Type: "azuread_app_role_assignment", Objects: 1}}; len(unfiltered.Resources) != 1 || !slices.Equal(skips.All(), want) {
		t.Fatalf("got %d assignments and skips %v, want one and %v", len(unfiltered.Resources), skips.All(), want)
	}
	filtered = true
	g := &AppRoleAssignmentServiceGenerator{}
	const id = "/servicePrincipals/target/appRoleAssignedTo/assignment"
	if err := g.ParseFilters([]string{"app_role_assignment=" + id}); err != nil {
		t.Fatal(err)
	}
	if err := g.discoverAssignments(t.Context(), graph); err != nil {
		t.Fatal(err)
	}
	if len(g.Resources) != 1 || g.Resources[0].InstanceState.ID != id || g.Resources[0].ResourceName != terraformutils.TfSanitize("display-"+id) {
		t.Fatalf("unexpected assignment: %+v", g.Resources)
	}
}

func TestGraphIncompleteInventory(t *testing.T) {
	for _, tc := range []struct{ name, body, want string }{
		{"missing", `{}`, "missing Microsoft Graph collection"},
		{"null", `{"value":null}`, "missing Microsoft Graph collection"},
		{"malformed", `{"value":[`, "invalid Microsoft Graph response"},
		{"foreign", `{"value":[],"@odata.nextLink":"https://other.invalid/users?private"}`, "invalid Microsoft Graph continuation"},
		{"cycle", `{"value":[],"@odata.nextLink":"https://graph.microsoft.com/v1.0/users?private"}`, "repeated Microsoft Graph continuation"},
		{"unauthorized", "private", "HTTP 401"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			graph := graphFixture(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.RawQuery == "$select=id,displayName" {
					_, _ = io.WriteString(w, `{"value":[{"id":"first"}],"@odata.nextLink":"https://graph.microsoft.com/v1.0/users?private"}`)
					return
				}
				if tc.name == "unauthorized" {
					w.WriteHeader(http.StatusUnauthorized)
				}
				_, _ = io.WriteString(w, tc.body)
			})
			items, err := listGraph[directoryObject](t.Context(), graph, "/users", "id,displayName")
			if items != nil || err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "private") {
				t.Fatalf("expected redacted failure, got %v, %v", items, err)
			}
		})
	}
}

func TestGraphCanceled(t *testing.T) {
	graph := graphFixture(t, func(http.ResponseWriter, *http.Request) { t.Error("unexpected request after cancellation") })
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := listGraph[directoryObject](ctx, graph, "/groups", "id,displayName"); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation, got %v", err)
	}
}
