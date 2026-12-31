// SPDX-License-Identifier: Apache-2.0

package ibm

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	bluemix "github.com/IBM-Cloud/bluemix-go"
	"github.com/IBM-Cloud/bluemix-go/session"
	"github.com/IBM/go-sdk-core/v5/core"
	"github.com/IBM/vpc-go-sdk/vpcv1"
)

const testAPIKey = "test-api-key"

// iamFixture serves numbered IAM tokens and a VPC API that records the
// authorization of every request.
type iamFixture struct {
	mu     sync.Mutex
	tokens int
	used   []string
	// expiration returns when token n expires. Tokens always claim a one-hour
	// lifetime, so the SDK refreshes them 12 minutes before that.
	expiration func(n int) time.Time
	// next reports whether another page follows request n. Nil serves one page.
	next func(n int, authorization string) bool
	// beforeToken runs before token n is served.
	beforeToken func(n int)
}

func (f *iamFixture) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.URL.Path == "/iam/identity/token":
		f.serveToken(w, r)
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/v1/"):
		f.mu.Lock()
		authorization := r.Header.Get("Authorization")
		f.used = append(f.used, authorization)
		n := len(f.used)
		f.mu.Unlock()
		if f.next != nil && f.next(n, authorization) {
			jsonResponse(fmt.Sprintf(`{"next":{"href":"https://example.com/?start=page-%d"}}`, n))(w, r)
			return
		}
		jsonResponse(`{}`)(w, r)
	default:
		http.NotFound(w, r)
	}
}

func (f *iamFixture) serveToken(w http.ResponseWriter, r *http.Request) {
	if err := tokenRequestError(r); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	f.mu.Lock()
	f.tokens++
	n := f.tokens
	f.mu.Unlock()
	if f.beforeToken != nil {
		f.beforeToken(n)
	}
	expiration := time.Now().Add(time.Hour)
	if f.expiration != nil {
		expiration = f.expiration(n)
	}
	jsonResponse(fmt.Sprintf(`{"access_token":"token-%d","refresh_token":"not_supported","token_type":"Bearer","expires_in":3600,"expiration":%d}`,
		n, expiration.Unix()))(w, r)
}

// tokenRequestError describes how r differs from an IAM API key exchange.
func tokenRequestError(r *http.Request) error {
	if err := r.ParseForm(); err != nil {
		return err
	}
	want := map[string][]string{
		"grant_type":    {"urn:ibm:params:oauth:grant-type:apikey"},
		"apikey":        {testAPIKey},
		"response_type": {"cloud_iam"},
	}
	switch {
	case r.Method != http.MethodPost:
		return fmt.Errorf("token request method %s", r.Method)
	case !reflect.DeepEqual(map[string][]string(r.PostForm), want) || r.URL.RawQuery != "":
		return fmt.Errorf("token request form fields differ")
	case r.Header.Get("Content-Type") != "application/x-www-form-urlencoded" || r.Header.Get("Accept") != "application/json":
		return fmt.Errorf("token request content type %q, accept %q", r.Header.Get("Content-Type"), r.Header.Get("Accept"))
	case r.Header.Get("Authorization") != "":
		return fmt.Errorf("token request sent client credentials")
	}
	return nil
}

func (f *iamFixture) counts() (tokens int, used []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.tokens, append([]string(nil), f.used...)
}

var vpcServices = []string{
	"ibm_is_floating_ip", "ibm_is_flow_log", "ibm_is_ike_policy", "ibm_is_image", "ibm_is_instance",
	"ibm_is_instance_group", "ibm_is_instance_template", "ibm_is_ipsec_policy", "ibm_is_lb", "ibm_is_network_acl",
	"ibm_is_public_gateway", "ibm_is_security_group", "ibm_is_ssh_key", "ibm_is_subnet", "ibm_is_volume", "ibm_is_vpc",
	"ibm_is_vpc_address_prefix", "ibm_is_vpc_routing_table", "ibm_is_vpn_gateway", "ibm_vpe_gateway",
}

// refuseNames lets clients reach only addresses such as 127.0.0.1, and no host.
func refuseNames(t *testing.T) {
	t.Helper()
	previous := net.DefaultResolver
	t.Cleanup(func() { net.DefaultResolver = previous })
	net.DefaultResolver = &net.Resolver{PreferGo: true, Dial: func(context.Context, string, string) (net.Conn, error) {
		return nil, errors.New("no network in tests")
	}}
}

func importWithIAM(t *testing.T, service, iamURL, vpcURL string) error {
	t.Helper()
	return importRegion(t, DefaultRegion, service, iamURL, vpcURL)
}

func importRegion(t *testing.T, region, service, iamURL, vpcURL string) error {
	t.Helper()
	refuseNames(t)
	t.Setenv("IC_API_KEY", testAPIKey)
	t.Setenv("IBMCLOUD_IAM_API_ENDPOINT", iamURL)
	t.Setenv("IBMCLOUD_IS_NG_API_ENDPOINT", vpcURL)
	p := &IBMProvider{Region: region}
	if err := p.InitService(service, false); err != nil {
		t.Fatal(err)
	}
	return p.Service.InitResources()
}

// Objects of another region would be missing after the refresh, and those of the
// selected region would never be found.
func TestVPCImportsReadTheSelectedRegion(t *testing.T) {
	server := httptest.NewServer(&iamFixture{})
	defer server.Close()
	for _, service := range vpcServices {
		// The client fails to connect, and its error names the address.
		err := importRegion(t, "eu-de", service, server.URL+"/iam", "")
		if err == nil || !strings.Contains(err.Error(), "https://eu-de.iaas.cloud.ibm.com/v1/") {
			t.Errorf("%s does not read the selected region: %v", service, err)
		}
	}
}

func TestVPCImportsAuthenticateWithIAM(t *testing.T) {
	for _, service := range vpcServices {
		t.Run(service, func(t *testing.T) {
			fixture := &iamFixture{}
			server := httptest.NewServer(throttleFirst(fixture))
			defer server.Close()
			if err := importWithIAM(t, service, server.URL+"/iam", server.URL+"/v1"); err != nil {
				t.Fatal(err)
			}
			tokens, used := fixture.counts()
			if tokens != 1 || len(used) == 0 {
				t.Fatalf("requested %d tokens for %d API requests, want one token", tokens, len(used))
			}
			for _, authorization := range used {
				if authorization != "Bearer token-1" {
					t.Fatalf("API authorization = %q", authorization)
				}
			}
		})
	}
}

func TestExpiredIAMTokenIsReplaced(t *testing.T) {
	fixture := &iamFixture{
		expiration: func(int) time.Time { return time.Now().Add(-time.Second) },
		next:       func(n int, _ string) bool { return n < 3 },
	}
	server := httptest.NewServer(fixture)
	defer server.Close()
	if err := importWithIAM(t, "ibm_is_ike_policy", server.URL+"/iam", server.URL+"/v1"); err != nil {
		t.Fatal(err)
	}
	if _, used := fixture.counts(); !reflect.DeepEqual(used, []string{"Bearer token-1", "Bearer token-2", "Bearer token-3"}) {
		t.Fatalf("API authorizations = %q, want a new token for each page", used)
	}
}

func TestExpiringIAMTokenIsRefreshedInBackground(t *testing.T) {
	secondPage := make(chan struct{})
	deadline := time.Now().Add(10 * time.Second)
	fixture := &iamFixture{
		expiration: func(n int) time.Time {
			if n == 1 {
				return time.Now().Add(5 * time.Minute)
			}
			return time.Now().Add(time.Hour)
		},
		// Withhold the new token until the page after the first has arrived.
		beforeToken: func(n int) {
			if n == 2 {
				<-secondPage
			}
		},
	}
	fixture.next = func(n int, authorization string) bool {
		if n == 2 {
			close(secondPage)
		}
		time.Sleep(5 * time.Millisecond)
		return authorization != "Bearer token-2" && time.Now().Before(deadline)
	}
	server := httptest.NewServer(fixture)
	defer server.Close()
	if err := importWithIAM(t, "ibm_is_ike_policy", server.URL+"/iam", server.URL+"/v1"); err != nil {
		t.Fatal(err)
	}
	tokens, used := fixture.counts()
	if len(used) < 3 || used[0] != "Bearer token-1" || used[1] != "Bearer token-1" || used[len(used)-1] != "Bearer token-2" {
		t.Fatalf("API authorizations = %q, want the valid token until its replacement arrives", used)
	}
	if tokens != 2 {
		t.Fatalf("requested %d tokens, want one refresh", tokens)
	}
}

func TestIAMFailureStopsImport(t *testing.T) {
	refuse := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, `{"errorCode":"BXNIM0415E","errorMessage":"Provided API key could not be found"}`)
	})
	for _, tc := range []struct {
		name   string
		server *httptest.Server
		want   string
	}{
		{"refused key", httptest.NewServer(refuse), "Provided API key could not be found"},
		{"untrusted certificate", httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
			t.Error("sent the API key to an untrusted IAM endpoint")
		})), "certificate"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			defer tc.server.Close()
			fixture := &iamFixture{}
			api := httptest.NewServer(fixture)
			defer api.Close()
			err := importWithIAM(t, "ibm_is_ike_policy", tc.server.URL, api.URL+"/v1")
			if err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), testAPIKey) {
				t.Fatalf("error = %v, want %q without the API key", err, tc.want)
			}
			if _, used := fixture.counts(); len(used) != 0 {
				t.Fatalf("sent %d API requests without a token", len(used))
			}
		})
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// IAM, Direct Link, Transit Gateway and instance group imports leave the token
// URL unset. The other imports pass the full token URL from GetAuthEndPoint.
func TestIAMTokenURL(t *testing.T) {
	const public = "https://iam.cloud.ibm.com/identity/token"
	for _, tc := range []struct {
		name     string
		endpoint string
		unset    bool
		want     string
	}{
		{"unset", "", true, public},
		{"public", "", false, public},
		{"private region", "https://private.us-south.iam.cloud.ibm.com", false, "https://private.us-south.iam.cloud.ibm.com/identity/token"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("IBMCLOUD_IAM_API_ENDPOINT", tc.endpoint)
			var requested []string
			auth := &core.IamAuthenticator{
				ApiKey: testAPIKey,
				Client: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
					requested = append(requested, r.URL.String())
					recorder := httptest.NewRecorder()
					(&iamFixture{}).serveToken(recorder, r)
					return recorder.Result(), nil
				})},
			}
			if !tc.unset {
				auth.URL = GetAuthEndPoint()
			}
			for range 2 {
				r := httptest.NewRequest(http.MethodGet, "/", http.NoBody)
				if err := auth.Authenticate(r); err != nil {
					t.Fatal(err)
				}
				if got := r.Header.Get("Authorization"); got != "Bearer token-1" {
					t.Fatalf("authorization = %q", got)
				}
			}
			if !reflect.DeepEqual(requested, []string{tc.want}) {
				t.Fatalf("token requests = %q, want one to %s", requested, tc.want)
			}
		})
	}
}

func TestSatelliteVPCClientUsesSessionToken(t *testing.T) {
	fixture := &iamFixture{}
	server := httptest.NewServer(throttleFirst(fixture))
	defer server.Close()
	t.Setenv("IBMCLOUD_IS_NG_API_ENDPOINT", server.URL+"/v1")
	for _, token := range []string{"Bearer session-token", "session-token"} {
		client, err := vpcClient(DefaultRegion, &session.Session{Config: &bluemix.Config{IAMAccessToken: token}})
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := client.ListVpcs(&vpcv1.ListVpcsOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	if tokens, used := fixture.counts(); tokens != 0 || !reflect.DeepEqual(used, []string{"Bearer session-token", "Bearer session-token"}) {
		t.Fatalf("requested %d tokens, API authorizations = %q", tokens, used)
	}
	if _, err := vpcClient(DefaultRegion, &session.Session{Config: &bluemix.Config{}}); err == nil {
		t.Fatal("accepted an empty session token")
	}
}
