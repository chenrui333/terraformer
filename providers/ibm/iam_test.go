// SPDX-License-Identifier: Apache-2.0

package ibm

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	bluemix "github.com/IBM-Cloud/bluemix-go"
	"github.com/IBM-Cloud/bluemix-go/session"
	"github.com/IBM/go-sdk-core/v5/core"
	"github.com/IBM/platform-services-go-sdk/iamidentityv1"
	"github.com/IBM/platform-services-go-sdk/iampolicymanagementv1"
	"github.com/chenrui333/terraformer/terraformutils"
)

// policyPages serves two policies on separate pages. Their IDs name the subject
// and type that were requested.
func policyPages(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	id := q.Get("iam_id") + q.Get("access_group_id") + "-" + q.Get("type")
	switch q.Get("start") {
	case "":
		jsonResponse(fmt.Sprintf(`{"policies":[{"id":"%s-1"}],"next":{"start":"two"}}`, id))(w, r)
	case "two":
		jsonResponse(fmt.Sprintf(`{"policies":[{"id":"%s-2"}]}`, id))(w, r)
	default:
		http.Error(w, "unexpected page", http.StatusBadRequest)
	}
}

func newPolicyClient(t *testing.T, handler http.HandlerFunc) *iampolicymanagementv1.IamPolicyManagementV1 {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	client, err := iampolicymanagementv1.NewIamPolicyManagementV1(&iampolicymanagementv1.IamPolicyManagementV1Options{
		URL: server.URL, Authenticator: &core.NoAuthAuthenticator{},
	})
	if err != nil {
		t.Fatal(err)
	}
	return client
}

// resourceIDs lists type/ID pairs in discovery order.
func resourceIDs(resources []terraformutils.Resource) []string {
	ids := make([]string, 0, len(resources))
	for i := range resources {
		ids = append(ids, resources[i].InstanceInfo.Type+" "+resources[i].InstanceState.ID)
	}
	return ids
}

func requireResources(t *testing.T, resources []terraformutils.Resource, want ...string) {
	t.Helper()
	if got := resourceIDs(resources); !slices.Equal(got, want) {
		t.Fatalf("discovered:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestIAMPolicyAndRoleErrors(t *testing.T) {
	client := newPolicyClient(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"errors":[{"message":"not authorized"}]}`))
	})
	var g IAMGenerator
	for _, tc := range []struct {
		context string
		load    func() error
	}{
		{"service policy", func() error {
			return g.addServicePolicies(client, "account", []iamidentityv1.ServiceID{{
				ID: core.StringPtr("ServiceId-1"), IamID: core.StringPtr("iam-1"), Name: core.StringPtr("service"),
			}})
		}},
		{"authorization policy", func() error { return g.addAuthPolicies(client, "account") }},
		{"custom roles", func() error { return g.addCustomRoles(client, "account") }},
	} {
		t.Run(tc.context, func(t *testing.T) {
			defer func() {
				if r := recover(); r != nil {
					t.Errorf("panicked instead of returning the API error: %v", r)
				}
			}()
			err := tc.load()
			if err == nil || !strings.Contains(err.Error(), tc.context) || !strings.Contains(err.Error(), "not authorized") {
				t.Errorf("error = %v, want the API error with %q", err, tc.context)
			}
		})
	}
}

func TestIAMServiceAndAuthorizationPolicyPages(t *testing.T) {
	client := newPolicyClient(t, policyPages)
	var g IAMGenerator
	if err := g.addServicePolicies(client, "account", []iamidentityv1.ServiceID{{
		ID: core.StringPtr("ServiceId-1"), IamID: core.StringPtr("iam-1"), Name: core.StringPtr("service"),
	}}); err != nil {
		t.Fatal(err)
	}
	if err := g.addAuthPolicies(client, "account"); err != nil {
		t.Fatal(err)
	}
	requireResources(t, g.Resources,
		"ibm_iam_service_id ServiceId-1",
		"ibm_iam_service_policy ServiceId-1/iam-1-access-1",
		"ibm_iam_service_policy ServiceId-1/iam-1-access-2",
		"ibm_iam_authorization_policy -authorization-1",
		"ibm_iam_authorization_policy -authorization-2",
	)
}

func newIAMSession(t *testing.T, routes map[string]http.HandlerFunc) *session.Session {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("POST /identity/token", func(w http.ResponseWriter, r *http.Request) {
		if r.FormValue("apikey") != testAPIKey {
			http.Error(w, "unknown API key", http.StatusBadRequest)
			return
		}
		jsonResponse(`{"access_token":"session-token","token_type":"Bearer","expires_in":3600,"expiration":4070908800}`)(w, r)
	})
	for path, handler := range routes {
		mux.HandleFunc("GET "+path, func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer session-token" {
				http.Error(w, "unauthenticated", http.StatusBadRequest)
				return
			}
			handler(w, r)
		})
	}
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	for _, name := range []string{"IBMCLOUD_IAM_API_ENDPOINT", "IBMCLOUD_USER_MANAGEMENT_ENDPOINT"} {
		t.Setenv(name, server.URL)
	}
	sess, err := session.New(&bluemix.Config{BluemixAPIKey: testAPIKey})
	if err != nil {
		t.Fatal(err)
	}
	if err := authenticateAPIKey(sess); err != nil {
		t.Fatal(err)
	}
	return sess
}

func TestIAMUserPages(t *testing.T) {
	sess := newIAMSession(t, map[string]http.HandlerFunc{
		"/v2/accounts/account/users": func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Query().Get("_start") == "" {
				jsonResponse(`{"resources":[{"iam_id":"a","email":"a@example.com"}],"next_url":"/v2/accounts/account/users?_start=two"}`)(w, r)
				return
			}
			jsonResponse(`{"resources":[{"iam_id":"b","email":"b@example.com"}]}`)(w, r)
		},
		"/v1/policies": policyPages,
	})
	var g IAMGenerator
	if err := g.addUserPolicies(sess, "account"); err != nil {
		t.Fatal(err)
	}
	requireResources(t, g.Resources,
		"ibm_iam_user_policy a@example.com/a-access-1",
		"ibm_iam_user_policy a@example.com/a-access-2",
		"ibm_iam_user_policy b@example.com/b-access-1",
		"ibm_iam_user_policy b@example.com/b-access-2",
	)
}

func TestIAMWithoutUserDirectory(t *testing.T) {
	var g IAMGenerator
	if err := g.addUserPolicies(newIAMSession(t, nil), "account"); err != nil {
		t.Fatalf("missing user directory stopped the import: %v", err)
	}
	if len(g.Resources) != 0 {
		t.Fatalf("unexpected resources: %v", resourceIDs(g.Resources))
	}
}

func TestIAMAccessGroupPolicyPages(t *testing.T) {
	sess := newIAMSession(t, map[string]http.HandlerFunc{
		"/v2/groups":             jsonResponse(`{"groups":[{"id":"group","name":"admins"}]}`),
		"/v2/groups/group/rules": jsonResponse(`{"rules":[{"id":"rule","name":"sso"}]}`),
		"/v1/policies":           throttleFirst(http.HandlerFunc(policyPages)).ServeHTTP,
	})
	var g IAMGenerator
	if err := g.addAccessGroups(sess, "account"); err != nil {
		t.Fatal(err)
	}
	requireResources(t, g.Resources,
		"ibm_iam_access_group group",
		"ibm_iam_access_group_members group/group",
		"ibm_iam_access_group_policy group/group-access-1",
		"ibm_iam_access_group_policy group/group-access-2",
		"ibm_iam_access_group_dynamic_rule group/rule",
	)
}
