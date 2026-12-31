// SPDX-License-Identifier: Apache-2.0

package ibm

import (
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/IBM/continuous-delivery-go-sdk/v2/cdtoolchainv2"
	"github.com/IBM/go-sdk-core/v5/core"
)

func TestToolchainEndpoint(t *testing.T) {
	const variable = "IBMCLOUD_TOOLCHAIN_ENDPOINT"
	for _, tc := range []struct{ name, region, provider, sdk, want, err string }{
		{name: "default region", region: "us-south", want: "https://api.us-south.devops.cloud.ibm.com/toolchain/v2"},
		{name: "other region", region: "eu-de", want: "https://api.eu-de.devops.cloud.ibm.com/toolchain/v2"},
		{name: "new region", region: "new-region", err: variable},
		{name: "new region with provider variable", region: "new-region", provider: "https://a.example.test", sdk: "https://b.example.test", want: "https://a.example.test"},
		{name: "SDK variable", region: "eu-de", sdk: "https://b.example.test", want: "https://api.eu-de.devops.cloud.ibm.com/toolchain/v2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(variable, tc.provider)
			t.Setenv("CD_TOOLCHAIN_URL", tc.sdk)
			client, err := cdtoolchainv2.NewCdToolchainV2UsingExternalConfig(&cdtoolchainv2.CdToolchainV2Options{Authenticator: &core.NoAuthAuthenticator{}})
			if err != nil {
				t.Fatal(err)
			}
			err = useRegion(client, variable, tc.region, cdtoolchainv2.GetServiceURLForRegion)
			if tc.err != "" {
				if err == nil || !strings.Contains(err.Error(), tc.err) {
					t.Fatalf("got %v", err)
				}
				return
			}
			if err != nil || client.GetServiceURL() != tc.want {
				t.Errorf("got %s, %v", client.GetServiceURL(), err)
			}
		})
	}
}

const kmsEndpoint = "IBMCLOUD_KP_API_ENDPOINT"

// useEndpoints serves all endpoints of IBM Cloud. It returns the variables that
// each service needs, and the variables of all requests so far. A refused
// request gets status 429.
func useEndpoints(t *testing.T, refuse func(name string, r *http.Request) bool) (services map[string][]string, used *[]string) {
	t.Helper()
	const (
		iam        = "IBMCLOUD_IAM_API_ENDPOINT"
		catalog    = "IBMCLOUD_RESOURCE_CATALOG_API_ENDPOINT"
		controller = "IBMCLOUD_RESOURCE_CONTROLLER_API_ENDPOINT"
		vpc        = "IBMCLOUD_IS_NG_API_ENDPOINT"
		guid       = "11111111-0000-4000-8000-000000000001"
	)
	services = map[string][]string{
		"ibm_cis":                     {iam, catalog, controller, "IBMCLOUD_CIS_API_ENDPOINT"},
		"ibm_cos":                     {iam, catalog, controller, "IBMCLOUD_COS_ENDPOINT"},
		"ibm_direct_link":             {iam, "IBMCLOUD_DL_API_ENDPOINT", "IBMCLOUD_DL_PROVIDER_API_ENDPOINT"},
		"ibm_iam":                     {iam, "IBMCLOUD_USER_MANAGEMENT_ENDPOINT"},
		"ibm_kp":                      {iam, catalog, controller, kmsEndpoint},
		"ibm_private_dns":             {iam, catalog, controller, "IBMCLOUD_PRIVATE_DNS_API_ENDPOINT"},
		"ibm_satellite_control_plane": {iam, "IBMCLOUD_SATELLITE_API_ENDPOINT"},
		"ibm_satellite_data_plane":    {iam, vpc},
		"ibm_transit_gateway":         {iam, "IBMCLOUD_TG_API_ENDPOINT"},
		"ibm_cd_toolchain":            {iam, catalog, controller, "IBMCLOUD_TOOLCHAIN_ENDPOINT", "IBMCLOUD_TEKTON_PIPELINE_ENDPOINT"},
	}
	for _, service := range vpcServices {
		services[service] = []string{iam, vpc}
	}
	claims := base64.RawURLEncoding.EncodeToString([]byte(`{"iss":"https://iam.cloud.ibm.com/identity","id":"user","account":{"bss":"account"}}`))
	token := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"RS256","typ":"JWT"}`)) + "." + claims + ".c2lnbmF0dXJl"

	var mu sync.Mutex
	used = new([]string)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name, path, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
		mu.Lock()
		*used = append(*used, name)
		refused := refuse != nil && refuse(name, r)
		mu.Unlock()
		if refused {
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		body := `{}`
		switch {
		case name == iam && path == "identity/token":
			body = fmt.Sprintf(`{"access_token":%q,"refresh_token":"none","token_type":"Bearer","expires_in":3600,"expiration":4070908800}`, token)
		case name == iam && path == "v2/groups":
			body = `{"groups":[{"id":"group","name":"admins"}]}`
		case name == catalog:
			body = fmt.Sprintf(`{"resources":[{"id":"service","kind":"service","name":%q}]}`, r.URL.Query().Get("q"))
		case name == controller:
			crn := "crn:v1:bluemix:public:service:eu-de:a/account:" + guid + "::"
			body = fmt.Sprintf(`{"resources":[{"id":%q,"crn":%[1]q,"guid":%q,"name":"one","region_id":"eu-de"}]}`, crn, guid)
		case name == kmsEndpoint && path != "api/v2/keys":
			t.Errorf("unexpected Key Protect request for %s", path)
		case name == "IBMCLOUD_TOOLCHAIN_ENDPOINT":
			body = `{"tools":[{"id":"` + guid + `","tool_type_id":"pipeline","name":"deploy","parameters":{"name":"deploy","type":"tekton"}}]}`
		}
		jsonResponse(body)(w, r)
	}))
	t.Cleanup(server.Close)
	refuseNames(t)
	t.Setenv("IC_API_KEY", testAPIKey)
	t.Setenv("IBM_CD_TOOLCHAIN_INCLUDE_S2S", "1") // It reads policies of IAM.
	for _, names := range services {
		for _, name := range names {
			t.Setenv(name, server.URL+"/"+name)
		}
	}
	// The plugin does not know these.
	for _, name := range []string{"IBMCLOUD_IS_API_ENDPOINT", "IBMCLOUD_IAMPAP_API_ENDPOINT"} {
		t.Setenv(name, server.URL+"/"+name)
	}
	return services, used
}

// Discovery must read the variables that the provider plugin reads during the
// refresh, and no others:
// https://github.com/IBM-Cloud/terraform-provider-ibm/blob/v2.11.0/website/docs/guides/custom-service-endpoints.html.md
func TestEndpointVariablesOfTheProvider(t *testing.T) {
	services, used := useEndpoints(t, nil)
	check := func(service string, want []string) {
		t.Helper()
		*used = nil
		p := &IBMProvider{Region: "eu-de", VPC: "vpc"}
		if err := p.InitService(service, false); err != nil {
			t.Fatal(err)
		}
		// Most answers are empty, which some services refuse. Only the addresses count.
		err := p.Service.InitResources()
		if err != nil && strings.Contains(err.Error(), "no network in tests") {
			t.Errorf("%s ignores a variable: %v", service, err)
		}
		slices.Sort(*used)
		slices.Sort(want)
		if got := slices.Compact(*used); !slices.Equal(got, want) {
			t.Errorf("%s uses %q, want %q: %v", service, got, want, err)
		}
	}
	for service, want := range services {
		check(service, want)
	}
	// The provider accepts this form too.
	t.Setenv(kmsEndpoint, os.Getenv(kmsEndpoint)+"/api/v2/keys")
	check("ibm_kp", services["ibm_kp"])
}

func TestVariablesThatTheProviderIgnores(t *testing.T) {
	t.Setenv("IC_API_KEY", testAPIKey)
	for _, tc := range []struct {
		old, name string
		uses      []string
		other     string
	}{
		{"IBMCLOUD_IS_API_ENDPOINT", "IBMCLOUD_IS_NG_API_ENDPOINT", append([]string{"*", "ibm_satellite_data_plane"}, vpcServices...), "ibm_cis"},
		{"IBMCLOUD_IAMPAP_API_ENDPOINT", "IBMCLOUD_IAM_API_ENDPOINT", []string{"*", "ibm_iam"}, "ibm_is_vpc"},
		{"CD_TOOLCHAIN_URL", "IBMCLOUD_TOOLCHAIN_ENDPOINT", []string{"*", "ibm_cd_toolchain"}, "ibm_is_vpc"},
		{"CD_TEKTON_PIPELINE_URL", "IBMCLOUD_TEKTON_PIPELINE_ENDPOINT", []string{"*", "ibm_cd_toolchain"}, "ibm_is_vpc"},
	} {
		t.Run(tc.old, func(t *testing.T) {
			// The default of the SDK is no exception: --region can select another one.
			t.Setenv(tc.old, cdtoolchainv2.DefaultServiceURL)
			t.Setenv(tc.name, "")
			for _, service := range tc.uses {
				err := new(IBMProvider).ValidateImport([]string{"ibm_cos", service})
				if err == nil || !strings.Contains(err.Error(), "does not read "+tc.old+"; set "+tc.name+" instead") {
					t.Errorf("%s: got %v", service, err)
				}
			}
			if err := new(IBMProvider).ValidateImport([]string{tc.other}); err != nil {
				t.Errorf("refused %s, which does not use it: %v", tc.other, err)
			}
			t.Setenv(tc.name, "https://b.example.test")
			if err := new(IBMProvider).ValidateImport(tc.uses); err != nil {
				t.Errorf("refused the right variable: %v", err)
			}
		})
	}
}

// Every client of the IBM SDK must send a refused request again. Those of
// bluemix-go do not.
func TestServicesRepeatRefusedReads(t *testing.T) {
	requests := make(map[string]int)
	useEndpoints(t, func(name string, r *http.Request) bool {
		if r.Method != http.MethodGet || strings.HasPrefix(name, "IBMCLOUD_RESOURCE_") || name == "IBMCLOUD_USER_MANAGEMENT_ENDPOINT" || strings.Contains(r.URL.Path, "/v2/groups") {
			return false
		}
		requests[r.URL.String()]++
		return requests[r.URL.String()] == 1
	})
	for service, clients := range map[string][]string{
		"ibm_cd_toolchain":    {"/IBMCLOUD_IAM_API_ENDPOINT/v1/policies", "/IBMCLOUD_TOOLCHAIN_ENDPOINT/", "/IBMCLOUD_TEKTON_PIPELINE_ENDPOINT/"},
		"ibm_direct_link":     {"/IBMCLOUD_DL_API_ENDPOINT/", "/IBMCLOUD_DL_PROVIDER_API_ENDPOINT/"},
		"ibm_iam":             {"/IBMCLOUD_IAM_API_ENDPOINT/v1/serviceids", "/IBMCLOUD_IAM_API_ENDPOINT/v1/policies"},
		"ibm_transit_gateway": {"/IBMCLOUD_TG_API_ENDPOINT/"},
	} {
		clear(requests)
		p := &IBMProvider{Region: "eu-de"}
		if err := p.InitService(service, false); err != nil {
			t.Fatal(err)
		}
		err := p.Service.InitResources() // Empty answers are errors for some services.
		for _, client := range clients {
			found := false
			for url := range requests {
				found = found || strings.HasPrefix(url, client)
			}
			if !found {
				t.Errorf("%s sent nothing to %s: %v", service, client, err)
			}
		}
		for url, count := range requests {
			if count < 2 {
				t.Errorf("%s did not repeat %s: %v", service, url, err)
			}
		}
	}
}
