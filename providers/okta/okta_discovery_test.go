// SPDX-License-Identifier: Apache-2.0

package okta

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat"
	oktasdk "github.com/okta/okta-sdk-golang/v9/okta"
	"github.com/zclconf/go-cty/cty"
)

func TestOktaProviderRegistration(t *testing.T) {
	provider := &OktaProvider{}
	t.Setenv("OKTA_ORG_NAME", "dev-123")
	t.Setenv("OKTA_BASE_URL", "okta.com")
	t.Setenv("OKTA_API_TOKEN", "api-token")

	if err := provider.Init(nil); err != nil {
		t.Fatalf("Init returned error: %v", err)
	}
	if got := provider.GetName(); got != "okta" {
		t.Fatalf("GetName() = %q, want okta", got)
	}
	if provider.GetConfig().IsNull() {
		t.Fatal("GetConfig() returned null config")
	}

	wantServices := map[string]reflect.Type{
		"okta_idp_oidc":        reflect.TypeOf(&IdpOIDCGenerator{}),
		"okta_idp_saml":        reflect.TypeOf(&IdpSAMLGenerator{}),
		"okta_idp_social":      reflect.TypeOf(&IdpSocialGenerator{}),
		"okta_policy_password": reflect.TypeOf(&PasswordPolicyGenerator{}),
		"okta_policy_mfa":      reflect.TypeOf(&MFAPolicyGenerator{}),
		"okta_policy_signon":   reflect.TypeOf(&SignOnPolicyGenerator{}),
	}
	services := provider.GetSupportedService()
	for name, wantType := range wantServices {
		service, ok := services[name]
		if !ok {
			t.Fatalf("supported services missing %q", name)
		}
		if gotType := reflect.TypeOf(service); gotType != wantType {
			t.Fatalf("service %q type = %v, want %v", name, gotType, wantType)
		}
	}

	if err := provider.InitService("okta_idp_oidc", true); err != nil {
		t.Fatalf("InitService(okta_idp_oidc) returned error: %v", err)
	}
	if got := provider.GetService().GetArgs()["api_token"]; got != "api-token" {
		t.Fatalf("selected service api token arg = %#v, want api-token", got)
	}
	if err := provider.InitService("missing", false); err == nil {
		t.Fatal("InitService(missing) returned nil error")
	}
}

func TestOktaInlineHookCannotSelectEventHooks(t *testing.T) {
	var p OktaProvider
	if _, ok := p.GetSupportedService()["okta_inline_hook"]; ok {
		t.Fatal("wildcard would discover event hooks twice")
	}
	if err := p.InitService("okta_event_hook", false); err != nil {
		t.Fatal(err)
	}
	if err := p.InitService("okta_inline_hook", false); err == nil || !strings.Contains(err.Error(), "credentials") {
		t.Fatalf("expected inline hook credential diagnostic, got %v", err)
	}
	if p.GetService() != nil {
		t.Fatal("rejected inline hook selection retained the event hook generator")
	}
}

func TestOktaEventHookImportBoundaries(t *testing.T) {
	id := "wh-1"
	inactive := "INACTIVE"
	safe := oktasdk.EventHook{
		Id:     &id,
		Status: &inactive,
		Name:   "events",
		Channel: oktasdk.EventHookChannel{
			Type:    "HTTP",
			Version: "1.0.0",
			Config:  oktasdk.EventHookChannelConfig{Uri: "https://example.com/events"},
		},
		Events: oktasdk.EventSubscriptions{Type: "EVENT_TYPE", Items: []string{"user.lifecycle.create"}},
	}
	var g EventHookGenerator
	hooks := []oktasdk.EventHook{safe}
	for _, change := range []func(*oktasdk.EventHook){
		func(h *oktasdk.EventHook) { h.Channel.Type = "OAUTH" },
		func(h *oktasdk.EventHook) { h.Channel.Config.AuthScheme = &oktasdk.EventHookChannelConfigAuthScheme{} },
		func(h *oktasdk.EventHook) { h.Channel.Config.Headers = []oktasdk.EventHookChannelConfigHeader{{}} },
		func(h *oktasdk.EventHook) { h.Channel.Config.Uri = "https://user@example.com/events" },
		func(h *oktasdk.EventHook) { h.Channel.Config.Uri = "https://example.com/events?key=private" },
		func(h *oktasdk.EventHook) { h.Events.Filter.Set(&oktasdk.EventHookFilters{}) },
	} {
		h := safe
		otherID := fmt.Sprintf("wh-skipped-%d", len(hooks))
		h.Id = &otherID
		change(&h)
		hooks = append(hooks, h)
	}
	skips := &importreport.Skips{}
	g.CollectSkips(skips)
	resources := g.createResources(hooks)
	if len(resources) != 1 {
		t.Fatalf("got %d hooks, want only the credential-free hook", len(resources))
	}
	if got := skips.All(); len(got) != 2 || got[0].Reason != importreport.ReasonCredential || got[0].Objects != 4 ||
		got[1].Reason != importreport.ReasonUnsupported || got[1].Objects != 2 {
		t.Fatalf("counted %v, want 4 hooks with credentials and 2 unsupported ones", got)
	}
	assertOktaResource(t, resources[0], id, "event_hook_events", "okta_event_hook", map[string]string{"status": "INACTIVE"})
}

// The provider activates an object without a status.
func TestOktaUnknownStatus(t *testing.T) {
	for kind, g := range map[string]terraformutils.ServiceGenerator{
		"okta_idp_oidc": &IdpOIDCGenerator{}, "okta_idp_saml": &IdpSAMLGenerator{}, "okta_idp_social": &IdpSocialGenerator{},
		"okta_event_hook": &EventHookGenerator{}, "okta_group_rule": &GroupRuleGenerator{},
	} {
		t.Run(kind, func(t *testing.T) {
			skips := &importreport.Skips{}
			g.CollectSkips(skips)
			unknown, inactive := withStatus("unknown", "unknown", kind, ""), withStatus("inactive", "inactive", kind, "INACTIVE")
			for _, r := range []terraformutils.Resource{unknown, inactive} {
				r.InstanceState.Attributes["channel.uri"] = "https://example.com/events"
			}
			g.SetResources([]terraformutils.Resource{unknown, inactive})
			if err := g.PostConvertHook(); err != nil {
				t.Fatal(err)
			}
			if got := g.GetResources(); len(got) != 1 || got[0].InstanceState.ID != "inactive" {
				t.Errorf("got %v", got)
			}
			if got := skips.All(); len(got) != 1 || got[0].Reason != importreport.ReasonUnsupported || got[0].Objects != 1 {
				t.Errorf("counted %v", got)
			}
		})
	}
}

// The list has the status, but the response for one object can miss it.
func TestOktaStatusAfterRefresh(t *testing.T) {
	for _, tc := range []struct {
		name string
		read cty.Value
		want string // the status after the refresh
	}{
		{"missing", cty.NullVal(cty.String), "INACTIVE"},
		{"empty", cty.StringVal(""), "INACTIVE"},
		{"changed", cty.StringVal("ACTIVE"), "ACTIVE"},
	} {
		for _, filter := range []string{"", "INACTIVE"} {
			t.Run(tc.name+filter, func(t *testing.T) {
				id, name, status := "rule-1", "Assign editors", "INACTIVE"
				g := &GroupRuleGenerator{}
				skips := &importreport.Skips{}
				g.CollectSkips(skips)
				g.Resources = g.createResources([]oktasdk.GroupRule{{Id: &id, Name: &name, Status: &status}})
				if filter != "" {
					g.Filter = []terraformutils.ResourceFilter{{FieldPath: "status", AcceptableValues: []string{filter}}}
				}
				g.InitialCleanup()
				if len(g.Resources) != 1 {
					t.Fatal("the filter removed the rule before the refresh")
				}
				r := &g.Resources[0]
				read := cty.ObjectVal(map[string]cty.Value{"id": cty.StringVal(id), "status": tc.read})
				r.InstanceState = tfcompat.NewInstanceStateShimmedFromValue(r.InstanceState.RestoreDiscovered(read), read.Type(), 0)
				g.PostRefreshCleanup()
				if err := g.PostConvertHook(); err != nil {
					t.Fatal(err)
				}
				if filter != "" && tc.want != filter {
					if len(g.Resources) != 0 {
						t.Errorf("kept %v against the filter", g.Resources)
					}
					return
				}
				if len(g.Resources) != 1 || len(skips.All()) != 0 {
					t.Fatalf("got %d rules, skipped %v", len(g.Resources), skips.All())
				}
				state := g.Resources[0].InstanceState
				if state.Attributes["status"] != tc.want || !strings.Contains(string(state.TypedAttributes), `"status":"`+tc.want+`"`) {
					t.Errorf("got %v and %s, want %s", state.Attributes, state.TypedAttributes, tc.want)
				}
			})
		}
	}
}

func TestOktaEventHookRefreshBoundaries(t *testing.T) {
	// Okta 8.0.0 uses top-level string maps for channel and auth, and
	// a set of objects for headers. Use the same state shim as refresh.
	header := cty.ObjectVal(map[string]cty.Value{
		"key":   cty.StringVal("Authorization"),
		"value": cty.StringVal("private"),
	})
	noAuth := cty.MapValEmpty(cty.String)
	noHeaders := cty.SetValEmpty(header.Type())
	const endpoint = "https://example.com/events"
	for _, tc := range []struct {
		name, uri     string
		auth, headers cty.Value
		reject        bool
	}{
		{"plain", endpoint, noAuth, noHeaders, false},
		{"auth", endpoint, cty.MapVal(map[string]cty.Value{"key": cty.StringVal("Authorization")}), noHeaders, true},
		{"headers", endpoint, noAuth, cty.SetVal([]cty.Value{header}), true},
		{"query", endpoint + "?key=private", noAuth, noHeaders, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			state := cty.ObjectVal(map[string]cty.Value{
				"id":     cty.StringVal("wh-1"),
				"status": cty.StringVal("ACTIVE"),
				"channel": cty.MapVal(map[string]cty.Value{
					"type":    cty.StringVal("HTTP"),
					"version": cty.StringVal("1.0.0"),
					"uri":     cty.StringVal(tc.uri),
				}),
				"auth":    tc.auth,
				"headers": tc.headers,
			})
			var g EventHookGenerator
			r := terraformutils.NewSimpleResource("wh-1", "wh-1", "okta_event_hook", "okta", nil)
			r.InstanceState = tfcompat.NewInstanceStateShimmedFromValue(state, state.Type(), 0)
			g.Resources = []terraformutils.Resource{r}
			err := errors.Join(terraformutils.CheckCredentials(map[string][]terraformutils.Resource{"hooks": g.Resources}, nil), g.PostConvertHook())
			if (err != nil) != tc.reject || (err != nil && strings.Contains(err.Error(), "private")) {
				t.Fatalf("got %v, want reject=%t without exposing credentials", err, tc.reject)
			}
		})
	}
}

func TestOktaIDPCreateResources(t *testing.T) {
	tests := []struct {
		name     string
		resource terraformutils.Resource
		wantName string
		wantType string
	}{
		{
			name:     "oidc",
			resource: IdpOIDCGenerator{}.createResources([]oktasdk.IdentityProvider{testIdentityProvider("idp-oidc", "OIDC", "Example IDP")})[0],
			wantName: "idp_" + normalizeResourceName("OIDC_Example IDP"),
			wantType: "okta_idp_oidc",
		},
		{
			name:     "saml",
			resource: IdpSAMLGenerator{}.createResources([]oktasdk.IdentityProvider{testIdentityProvider("idp-saml", "SAML2", "Example IDP")})[0],
			wantName: "idp_" + normalizeResourceName("SAML2_Example IDP"),
			wantType: "okta_idp_saml",
		},
		{
			name:     "social",
			resource: IdpSocialGenerator{}.createResources([]oktasdk.IdentityProvider{testIdentityProvider("idp-social", "SOCIAL", "Example IDP")})[0],
			wantName: "idp_" + normalizeResourceName("SOCIAL_Example IDP"),
			wantType: "okta_idp_social",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assertOktaResource(t, tt.resource, tt.resource.InstanceState.ID, tt.wantName, tt.wantType, map[string]string{"status": "INACTIVE"})
		})
	}
}

func TestOktaPolicyCreateResources(t *testing.T) {
	passwordDefault := newTestPasswordPolicy("pol-password-default", "Default Policy")
	passwordCustom := newTestPasswordPolicy("pol-password-custom", "Custom Password")
	mfaDefault := newTestAuthenticatorEnrollmentPolicy("pol-mfa-default", "Default Policy")
	signOn := newTestSignOnPolicy("pol-signon", "Sign On")

	tests := []struct {
		name      string
		resources []terraformutils.Resource
		wantIDs   []string
		wantNames []string
		wantTypes []string
	}{
		{
			name: "password policies",
			resources: PasswordPolicyGenerator{}.createResources([]oktasdk.ListPolicies200ResponseInner{
				oktasdk.PasswordPolicyAsListPolicies200ResponseInner(passwordDefault),
				oktasdk.PasswordPolicyAsListPolicies200ResponseInner(passwordCustom),
			}),
			wantIDs:   []string{"pol-password-default", "pol-password-custom"},
			wantNames: []string{"policy_password_" + normalizeResourceName("Default Policy"), "policy_password_" + normalizeResourceName("Custom Password")},
			wantTypes: []string{"okta_policy_password_default", "okta_policy_password"},
		},
		{
			name: "mfa default policy",
			resources: MFAPolicyGenerator{}.createResources([]oktasdk.ListPolicies200ResponseInner{
				oktasdk.AuthenticatorEnrollmentPolicyAsListPolicies200ResponseInner(mfaDefault),
			}),
			wantIDs:   []string{"pol-mfa-default"},
			wantNames: []string{"policy_mfa_" + normalizeResourceName("Default Policy")},
			wantTypes: []string{"okta_policy_mfa_default"},
		},
		{
			name: "signon policy",
			resources: SignOnPolicyGenerator{}.createResources([]oktasdk.ListPolicies200ResponseInner{
				oktasdk.OktaSignOnPolicyAsListPolicies200ResponseInner(signOn),
			}),
			wantIDs:   []string{"pol-signon"},
			wantNames: []string{"policy_signon_" + normalizeResourceName("Sign On")},
			wantTypes: []string{"okta_policy_signon"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if len(tt.resources) != len(tt.wantIDs) {
				t.Fatalf("resources length = %d, want %d", len(tt.resources), len(tt.wantIDs))
			}
			for i, resource := range tt.resources {
				assertOktaResource(t, resource, tt.wantIDs[i], tt.wantNames[i], tt.wantTypes[i], map[string]string{})
			}
		})
	}
}

func TestOktaGroupCreateResourcesPreservesDecodedProfileName(t *testing.T) {
	var group oktasdk.Group
	groupJSON := "{\"id\":\"group-1\",\"type\":\"OKTA_GROUP\",\"profile\":{\"name\":\"Engineering\",\"description\":\"Engineering team\"}}"
	if err := json.Unmarshal([]byte(groupJSON), &group); err != nil {
		t.Fatalf("unmarshal Okta group: %v", err)
	}
	if profile := group.GetProfile(); profile.OktaActiveDirectoryGroupProfile == nil {
		t.Fatal("expected the SDK to decode this group using the AD profile branch")
	}

	resources := GroupGenerator{}.createResources([]oktasdk.Group{group})
	if len(resources) != 1 {
		t.Fatalf("resources length = %d, want 1", len(resources))
	}
	assertOktaResource(t, resources[0], "group-1", "group_Engineering", "okta_group", map[string]string{})
}

func TestGetAuthorizationServerPoliciesPaginates(t *testing.T) {
	var requests []string
	client := newTestOktaClient(t, func(w http.ResponseWriter, r *http.Request) {
		requests = append(requests, r.URL.String())
		if r.URL.Path != "/api/v1/authorizationServers/authz-1/policies" {
			t.Errorf("request path = %q, want /api/v1/authorizationServers/authz-1/policies", r.URL.Path)
			writeOktaError(t, w, http.StatusNotFound, "unexpected path")
			return
		}

		switch r.URL.Query().Get("after") {
		case "":
			w.Header().Set("Link", fmt.Sprintf("<%s/api/v1/authorizationServers/authz-1/policies?after=second>; rel=%q", testOktaRequestBaseURL(r), "next"))
			writeOktaJSON(t, w, []map[string]string{{"id": "policy-1", "type": "RESOURCE_ACCESS", "name": "First Policy"}})
		case "second":
			writeOktaJSON(t, w, []map[string]string{{"id": "policy-2", "type": "RESOURCE_ACCESS", "name": "Second Policy"}})
		default:
			t.Errorf("after query = %q, want empty or second", r.URL.Query().Get("after"))
			writeOktaError(t, w, http.StatusBadRequest, "unexpected page")
		}
	})

	policies, err := getAuthorizationServerPolicies(context.Background(), client, "authz-1")
	if err != nil {
		t.Fatalf("getAuthorizationServerPolicies() returned error: %v", err)
	}
	if len(policies) != 2 {
		t.Fatalf("getAuthorizationServerPolicies() returned %d policies, want 2; requests=%v", len(policies), requests)
	}

	resources := AuthorizationServerPolicyGenerator{}.createResources(policies, "authz-1", "Authorization Server")
	if len(resources) != 2 {
		t.Fatalf("resources length = %d, want 2", len(resources))
	}
	assertOktaResource(t, resources[0], "policy-1", normalizeResourceName("auth_server_Authorization Server_policy_First Policy"), "okta_auth_server_policy", map[string]string{"auth_server_id": "authz-1"})
	assertOktaResource(t, resources[1], "policy-2", normalizeResourceName("auth_server_Authorization Server_policy_Second Policy"), "okta_auth_server_policy", map[string]string{"auth_server_id": "authz-1"})
}

// Okta allows only so many requests a minute, so a page must hold the maximum
// of 200 identity providers.
func TestIdentityProvidersUseFullPages(t *testing.T) {
	for name, list := range map[string]func(context.Context, *oktasdk.APIClient) ([]oktasdk.IdentityProvider, error){
		"OIDC": getIdpOIDC, "SAML2": getIdpSAML, "GOOGLE": getIdpSocials,
	} {
		requests := 0
		client := newTestOktaClient(t, func(w http.ResponseWriter, r *http.Request) {
			items := []map[string]string{}
			if r.URL.Query().Get("type") == name {
				requests++
				for i := range 150 {
					items = append(items, map[string]string{"id": fmt.Sprint(i), "type": name, "name": "idp"})
				}
			}
			after, _ := strconv.Atoi(r.URL.Query().Get("after"))
			items = items[min(after, len(items)):]
			limit, err := strconv.Atoi(r.URL.Query().Get("limit"))
			if err != nil {
				limit = 20
			}
			if limit < len(items) {
				items = items[:limit]
				w.Header().Set("Link", fmt.Sprintf("<%s/api/v1/idps?type=%s&limit=%d&after=%d>; rel=\"next\"", testOktaRequestBaseURL(r), name, limit, after+limit))
			}
			writeOktaJSON(t, w, items)
		})
		if idps, err := list(context.Background(), client); err != nil || len(idps) != 150 || requests != 1 {
			t.Errorf("%s: got %d identity providers in %d requests, %v", name, len(idps), requests, err)
		}
	}
}

func TestGetIdpOIDCPaginates(t *testing.T) {
	var requests []string
	client := newTestOktaClient(t, func(w http.ResponseWriter, r *http.Request) {
		requests = append(requests, r.URL.String())
		if r.URL.Path != "/api/v1/idps" {
			t.Errorf("request path = %q, want /api/v1/idps", r.URL.Path)
			writeOktaError(t, w, http.StatusNotFound, "unexpected path")
			return
		}
		if got := r.URL.Query().Get("type"); got != "OIDC" {
			t.Errorf("type query = %q, want OIDC", got)
		}

		switch r.URL.Query().Get("after") {
		case "":
			w.Header().Set("Link", fmt.Sprintf("<%s/api/v1/idps?after=second>; rel=\"next\"", testOktaRequestBaseURL(r)))
			writeOktaJSON(t, w, []map[string]string{{"id": "idp-1", "type": "OIDC", "name": "First", "status": "ACTIVE"}})
		case "second":
			writeOktaJSON(t, w, []map[string]string{{"id": "idp-2", "type": "OIDC", "name": "Second", "status": "INACTIVE"}})
		default:
			t.Errorf("after query = %q, want empty or second", r.URL.Query().Get("after"))
			writeOktaError(t, w, http.StatusBadRequest, "unexpected page")
		}
	})

	idps, err := getIdpOIDC(context.Background(), client)
	if err != nil {
		t.Fatalf("getIdpOIDC() returned error: %v", err)
	}
	if len(idps) != 2 {
		t.Fatalf("getIdpOIDC() returned %d IDPs, want 2; requests=%v", len(idps), requests)
	}
	resources := IdpOIDCGenerator{}.createResources(idps)
	if len(resources) != 2 {
		t.Fatalf("resources length = %d, want 2", len(resources))
	}
	assertOktaResource(t, resources[0], "idp-1", "idp_"+normalizeResourceName("OIDC_First"), "okta_idp_oidc", map[string]string{"status": "ACTIVE"})
	assertOktaResource(t, resources[1], "idp-2", "idp_"+normalizeResourceName("OIDC_Second"), "okta_idp_oidc", map[string]string{"status": "INACTIVE"})
}

func TestGetIdpOIDCEmptyResponse(t *testing.T) {
	client := newTestOktaClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/idps" {
			t.Errorf("request path = %q, want /api/v1/idps", r.URL.Path)
			writeOktaError(t, w, http.StatusNotFound, "unexpected path")
			return
		}
		writeOktaJSON(t, w, []map[string]string{})
	})

	idps, err := getIdpOIDC(context.Background(), client)
	if err != nil {
		t.Fatalf("getIdpOIDC() returned error: %v", err)
	}
	if len(idps) != 0 {
		t.Fatalf("getIdpOIDC() returned %d IDPs, want 0", len(idps))
	}
}

func TestGetIdpOIDCPropagatesNextPageError(t *testing.T) {
	sawSecondPage := false
	client := newTestOktaClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Query().Get("after") {
		case "":
			w.Header().Set("Link", fmt.Sprintf("<%s/api/v1/idps?after=second>; rel=\"next\"", testOktaRequestBaseURL(r)))
			writeOktaJSON(t, w, []map[string]string{{"id": "idp-1", "type": "OIDC", "name": "First", "status": "ACTIVE"}})
		case "second":
			sawSecondPage = true
			writeOktaError(t, w, http.StatusInternalServerError, "second page failed")
		default:
			t.Errorf("after query = %q, want empty or second", r.URL.Query().Get("after"))
			writeOktaError(t, w, http.StatusBadRequest, "unexpected page")
		}
	})

	_, err := getIdpOIDC(context.Background(), client)
	if err == nil {
		t.Fatal("getIdpOIDC() returned nil error")
	}
	if !sawSecondPage {
		t.Fatal("getIdpOIDC() did not request the second page")
	}
	if !strings.Contains(err.Error(), "500") && !strings.Contains(err.Error(), "unmarshal") {
		t.Fatalf("getIdpOIDC() error = %q, want propagated second-page failure", err)
	}
}

func newTestOktaClient(t *testing.T, handler http.HandlerFunc) *oktasdk.APIClient {
	t.Helper()

	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	serverURL, err := url.Parse(server.URL)
	if err != nil {
		t.Fatalf("parse test server URL: %v", err)
	}

	config, err := oktasdk.NewConfiguration(
		oktasdk.WithOrgUrl("https://example.okta.com"),
		oktasdk.WithToken("test-token"),
	)
	if err != nil {
		t.Fatalf("okta.NewConfiguration() returned error: %v", err)
	}
	config.Servers = oktasdk.ServerConfigurations{{URL: server.URL}}
	config.HTTPClient = server.Client()
	config.Host = serverURL.Host
	config.Scheme = serverURL.Scheme
	config.Okta.Client.OrgUrl = server.URL
	config.Okta.Client.AuthorizationMode = "SSWS"
	config.Okta.Client.Token = "test-token"
	config.Okta.Client.Proxy.Host = ""
	config.Okta.Client.Proxy.Port = 0
	config.Okta.Client.Proxy.Username = ""
	config.Okta.Client.Proxy.Password = ""
	return oktasdk.NewAPIClient(config)
}

func writeOktaJSON(t *testing.T, w http.ResponseWriter, value interface{}) {
	t.Helper()

	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(value); err != nil {
		t.Errorf("write JSON response: %v", err)
	}
}

func writeOktaError(t *testing.T, w http.ResponseWriter, status int, message string) {
	t.Helper()

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(map[string]interface{}{
		"errorSummary": message,
	}); err != nil {
		t.Errorf("write error response: %v", err)
	}
}

func testOktaRequestBaseURL(r *http.Request) string {
	return "http://" + r.Host
}

func testIdentityProvider(id, idpType, name string) oktasdk.IdentityProvider {
	idp := oktasdk.IdentityProvider{}
	idp.SetId(id)
	idp.SetType(idpType)
	idp.SetName(name)
	idp.SetStatus("INACTIVE")
	return idp
}

func newTestPasswordPolicy(id, name string) *oktasdk.PasswordPolicy {
	policy := oktasdk.NewPasswordPolicy(name, "PASSWORD")
	policy.Id = stringPtr(id)
	return policy
}

func newTestAuthenticatorEnrollmentPolicy(id, name string) *oktasdk.AuthenticatorEnrollmentPolicy {
	policy := oktasdk.NewAuthenticatorEnrollmentPolicy(name, "MFA_ENROLL")
	policy.Id = stringPtr(id)
	return policy
}

func newTestSignOnPolicy(id, name string) *oktasdk.OktaSignOnPolicy {
	policy := oktasdk.NewOktaSignOnPolicy(name, "OKTA_SIGN_ON")
	policy.Id = stringPtr(id)
	return policy
}

func assertOktaResource(t *testing.T, resource terraformutils.Resource, wantID, wantName, wantType string, wantAttrs map[string]string) {
	t.Helper()

	if resource.InstanceState == nil {
		t.Fatal("resource InstanceState is nil")
	}
	if resource.InstanceInfo == nil {
		t.Fatal("resource InstanceInfo is nil")
	}
	if got := resource.InstanceState.ID; got != wantID {
		t.Fatalf("resource ID = %q, want %q", got, wantID)
	}
	wantResourceName := terraformutils.TfSanitize(wantName)
	if got := resource.ResourceName; got != wantResourceName {
		t.Fatalf("resource name = %q, want %q", got, wantResourceName)
	}
	if got := resource.InstanceInfo.Type; got != wantType {
		t.Fatalf("resource type = %q, want %q", got, wantType)
	}
	if !reflect.DeepEqual(resource.InstanceState.Attributes, wantAttrs) {
		t.Fatalf("resource attrs = %#v, want %#v", resource.InstanceState.Attributes, wantAttrs)
	}
	if got := resource.Provider; got != "okta" {
		t.Fatalf("resource provider = %q, want okta", got)
	}
}
