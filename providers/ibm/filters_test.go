// SPDX-License-Identifier: Apache-2.0

package ibm

import (
	"strings"
	"testing"

	"github.com/IBM/vpc-go-sdk/vpcv1"
)

// Pools and listeners are found only through their load balancer.
func TestSelectedLoadBalancers(t *testing.T) {
	for want, filters := range map[string][]string{
		"a":   {"ibm_is_lb=a", "ibm_is_vpc=x"},
		"b":   {"is_lb=b", "Type=is_lb;Name=name;Value=web"},
		"a b": {"is_lb=a", "ibm_is_lb_pool=b/pool"},
	} {
		g := &LBGenerator{}
		g.SetProviderName("ibm")
		if err := g.ParseFilters(filters); err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, lb := range g.selectedLBs([]vpcv1.LoadBalancer{{ID: new("a")}, {ID: new("b")}}) {
			ids = append(ids, *lb.ID)
		}
		if got := strings.Join(ids, " "); got != want {
			t.Errorf("%v selects %q, want %q", filters, got, want)
		}
	}
}
