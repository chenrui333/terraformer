// SPDX-License-Identifier: Apache-2.0

package ibm

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

// Pools and listeners are found only through their load balancer. A type with a
// filter of its own is found below any of them, and the others stay out.
func TestLoadBalancerFilters(t *testing.T) {
	responses := map[string]string{
		"load_balancers":                                `"load_balancers":[{"id":"a","name":"a"},{"id":"b","name":"b"}]`,
		"load_balancers/a/pools":                        `"pools":[{"id":"p","name":"p"}]`,
		"load_balancers/b/pools":                        `"pools":[{"id":"p","name":"p"},{"id":"q","name":"q"}]`,
		"load_balancers/a/pools/p/members":              `"members":[{"id":"m"}]`,
		"load_balancers/b/pools/p/members":              `"members":[{"id":"m"}]`,
		"load_balancers/b/pools/q/members":              `"members":[{"id":"m"}]`,
		"load_balancers/a/listeners":                    `"listeners":[{"id":"l"}]`,
		"load_balancers/b/listeners":                    `"listeners":[{"id":"l"}]`,
		"load_balancers/a/listeners/l/policies":         `"policies":[{"id":"x","name":"x","action":"reject"}]`,
		"load_balancers/b/listeners/l/policies":         `"policies":[{"id":"x","name":"x","action":"reject"}]`,
		"load_balancers/a/listeners/l/policies/x/rules": `"rules":[{"id":"r"}]`,
		"load_balancers/b/listeners/l/policies/x/rules": `"rules":[{"id":"r"}]`,
	}
	const aListeners = "_listener=a/l _listener_policy=a/l/x _listener_policy_rule=a/l/x/r"
	const aPools = "_pool=a/p _pool_member=a/p/m"
	for _, tc := range []struct{ filters, found, reads string }{
		{"ibm_is_lb=a ibm_is_vpc=x", "=a " + aListeners + " " + aPools, "a/listeners a/listeners/l/policies a/listeners/l/policies/x/rules a/pools a/pools/p/members"},
		{"is_lb=a is_lb_pool=b/p", "=a " + aListeners + " _pool=b/p _pool_member=b/p/m", "a/listeners a/listeners/l/policies a/listeners/l/policies/x/rules b/pools b/pools/p/members"},
		{"is_lb=a is_lb_listener_policy_rule=b/l/x/r", "=a _listener=a/l _listener_policy=a/l/x _listener_policy_rule=b/l/x/r " + aPools, "a/listeners a/listeners/l/policies a/pools a/pools/p/members b/listeners b/listeners/l/policies b/listeners/l/policies/x/rules"},
		{"is_lb=a is_lb=b", "", ""},
		{"Name=id;Value=b/q", "_pool=b/q", "b/listeners b/pools"},
	} {
		var reads []string
		iam := &iamFixture{}
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			path := strings.TrimPrefix(r.URL.Path, "/")
			body, ok := responses[path]
			switch {
			case path == "identity/token":
				iam.serveToken(w, r)
			case ok:
				if path = strings.TrimPrefix(path, "load_balancers"); path != "" {
					reads = append(reads, path[1:])
				}
				jsonResponse("{"+body+"}")(w, r)
			default:
				http.NotFound(w, r)
			}
		}))
		t.Setenv("IC_API_KEY", testAPIKey)
		t.Setenv("IBMCLOUD_IAM_API_ENDPOINT", server.URL)
		t.Setenv("IBMCLOUD_IS_NG_API_ENDPOINT", server.URL)
		p := &IBMProvider{Region: DefaultRegion}
		if err := p.InitService("ibm_is_lb", false); err != nil {
			t.Fatal(err)
		}
		if err := p.Service.ParseFilters(strings.Fields(tc.filters)); err != nil {
			t.Fatal(err)
		}
		err := p.Service.InitResources()
		server.Close()
		if err != nil {
			t.Errorf("%s: %v", tc.filters, err)
			continue
		}
		var found []string
		for _, r := range p.Service.GetResources() {
			found = append(found, strings.TrimPrefix(r.InstanceInfo.Type, "ibm_is_lb")+"="+r.InstanceState.ID)
		}
		slices.Sort(found)
		slices.Sort(reads)
		if want := strings.Fields(tc.found); !slices.Equal(found, want) {
			t.Errorf("%s: found %q, want %q", tc.filters, found, want)
		}
		if want := strings.Fields(tc.reads); !slices.Equal(reads, want) {
			t.Errorf("%s: read %q, want %q", tc.filters, reads, want)
		}
	}
}
