// SPDX-License-Identifier: Apache-2.0

package ibm

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils"
)

// linkedPages serves pages of JSON fields. Each page but the last links to the
// next through the query parameter cursor.
func linkedPages(cursor string, pages ...string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		page := 0
		if value := r.URL.Query().Get(cursor); value != "" {
			page, _ = strconv.Atoi(value)
		}
		if page < 0 || page >= len(pages) {
			http.Error(w, "unexpected page", http.StatusBadRequest)
			return
		}
		next := ""
		if page+1 < len(pages) {
			next = fmt.Sprintf(`,"next":{"href":"https://example.com/?%s=%d","start":"%d"}`, cursor, page+1, page+1)
		}
		jsonResponse("{"+pages[page]+next+"}")(w, r)
	}
}

// newPageServer answers routes, and everything else with an empty object.
func newPageServer(t *testing.T, routes map[string]http.HandlerFunc) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if handler, ok := routes[r.URL.Path]; ok {
			handler(w, r)
			return
		}
		jsonResponse(`{}`)(w, r)
	}))
	t.Cleanup(server.Close)
	return server
}

func importVPCService(t *testing.T, service string, routes map[string]http.HandlerFunc) terraformutils.ServiceGenerator {
	t.Helper()
	generator, err := tryVPCService(t, service, routes)
	if err != nil {
		t.Fatal(err)
	}
	return generator
}

func tryVPCService(t *testing.T, service string, routes map[string]http.HandlerFunc) (terraformutils.ServiceGenerator, error) {
	t.Helper()
	routes["/identity/token"] = (&iamFixture{}).serveToken
	server := newPageServer(t, routes)
	t.Setenv("IC_API_KEY", testAPIKey)
	t.Setenv("IBMCLOUD_IAM_API_ENDPOINT", server.URL)
	t.Setenv("IBMCLOUD_IS_NG_API_ENDPOINT", server.URL)
	p := &IBMProvider{Region: DefaultRegion}
	if err := p.InitService(service, false); err != nil {
		t.Fatal(err)
	}
	return p.Service, p.Service.InitResources()
}

func TestEndpointGatewaysIncludeEveryReservedIP(t *testing.T) {
	const (
		gatewayType = "ibm_is_virtual_endpoint_gateway"
		ipType      = "ibm_is_virtual_endpoint_gateway_ip"
	)
	service := importVPCService(t, "ibm_vpe_gateway", map[string]http.HandlerFunc{
		"/endpoint_gateways": linkedPages("start",
			`"endpoint_gateways":[{"id":"one","name":"cos"},{"id":"empty","name":"empty"}]`,
			`"endpoint_gateways":[{"id":"two","name":"cos"}]`),
		"/endpoint_gateways/one/ips": linkedPages("start", `"ips":[{"id":"a","name":"ip"}]`, `"ips":[{"id":"b","name":"ip"}]`),
		"/endpoint_gateways/two/ips": linkedPages("start", `"ips":[{"id":"c","name":"ip"}]`),
	})
	resources := service.GetResources()
	ids := resourceIDs(resources)
	slices.Sort(ids)
	if want := []string{
		gatewayType + " empty", gatewayType + " one", gatewayType + " two",
		ipType + " one/a", ipType + " one/b", ipType + " two/c",
	}; !slices.Equal(ids, want) {
		t.Fatalf("discovered %q, want %q", ids, want)
	}

	names := map[string]string{}
	addresses := map[string]bool{}
	for i := range resources {
		r := &resources[i]
		r.Item = map[string]interface{}{}
		address := r.InstanceInfo.Type + "." + r.ResourceName
		if addresses[address] {
			t.Errorf("duplicate address %s", address)
		}
		addresses[address] = true
		if r.InstanceInfo.Type == gatewayType {
			r.InstanceState.Attributes["id"] = r.InstanceState.ID // As after refresh.
			names[r.InstanceState.ID] = r.ResourceName
		}
	}
	if err := service.PostConvertHook(); err != nil {
		t.Fatal(err)
	}
	for i := range resources {
		r := &resources[i]
		if r.InstanceInfo.Type == gatewayType {
			if len(r.Item) != 0 {
				t.Errorf("gateway %s refers to itself: %v", r.InstanceState.ID, r.Item)
			}
			continue
		}
		gateway, _, _ := strings.Cut(r.InstanceState.ID, "/")
		if r.InstanceState.Attributes["gateway"] != gateway {
			t.Errorf("IP %s lost its required gateway", r.InstanceState.ID)
		}
		if want := "${" + gatewayType + "." + names[gateway] + ".id}"; r.Item["gateway"] != want {
			t.Errorf("IP %s gateway = %v, want %s", r.InstanceState.ID, r.Item["gateway"], want)
		}
	}
}
