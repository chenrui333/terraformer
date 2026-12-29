// SPDX-License-Identifier: Apache-2.0

package ibm

import (
	"errors"
	"fmt"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"testing"

	"github.com/IBM/go-sdk-core/v5/core"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
	"github.com/zclconf/go-cty/cty"
)

func TestCISPlanFeatures(t *testing.T) {
	failure := errors.New("rejected")
	for _, tc := range []struct {
		name     string
		response *core.DetailedResponse
		err      error
		filter   string
		fails    bool
		reason   importreport.Reason
	}{
		{"success", nil, nil, "", false, ""},
		{"refused", &core.DetailedResponse{StatusCode: http.StatusForbidden}, failure, "", false, importreport.ReasonPermission},
		{"not offered", &core.DetailedResponse{StatusCode: http.StatusNotFound}, failure, "", false, importreport.ReasonUnavailable},
		{"refused beside another selection", &core.DetailedResponse{StatusCode: http.StatusForbidden}, failure, "cis_domain", false, importreport.ReasonPermission},
		{"refused when selected", &core.DetailedResponse{StatusCode: http.StatusForbidden}, failure, "cis_routing", true, ""},
		{"server error", &core.DetailedResponse{StatusCode: http.StatusBadGateway}, failure, "", true, ""},
		{"no response", nil, failure, "", true, ""},
	} {
		g, skips := CISGenerator{}, &importreport.Skips{}
		g.CollectSkips(skips)
		g.Filter = []terraformutils.ResourceFilter{{ServiceName: tc.filter}}
		if err := g.skipUnavailable("cis_routing", tc.response, tc.err); (err != nil) != tc.fails {
			t.Errorf("%s: error = %v, want failure %t", tc.name, err, tc.fails)
		}
		var want []importreport.Skip
		if tc.reason != "" {
			want = []importreport.Skip{{Reason: tc.reason, Type: "ibm_cis_routing", Lists: 1}}
		}
		if got := skips.All(); !slices.Equal(got, want) {
			t.Errorf("%s: counted %v, want %v", tc.name, got, want)
		}
	}
}

// Without its TTL, a balancer that is not proxied would change to the default of
// the provider in the next plan. The provider accepts only one of both arguments.
func TestGlobalBalancerKeepsItsTTL(t *testing.T) {
	kind := cty.Object(map[string]cty.Type{"id": cty.String, "name": cty.String, "proxied": cty.Bool, "ttl": cty.Number})
	for proxied, want := range map[string]map[string]any{
		"false": {"name": "www", "ttl": "120"},
		"true":  {"name": "www", "proxied": "true"},
	} {
		g := &CISGenerator{}
		r := g.loadGlobalBalancer("crn", "domain", "balancer", nil)
		maps.Copy(r.InstanceState.Attributes, map[string]string{"name": "www", "proxied": proxied, "ttl": "120"})
		var ignore []*regexp.Regexp
		for _, key := range r.IgnoreKeys {
			ignore = append(ignore, regexp.MustCompile(key))
		}
		if err := r.ParseTFstate(terraformutils.NewFlatmapParser(r.InstanceState.Attributes, ignore, nil), kind); err != nil {
			t.Fatal(err)
		}
		g.Resources = []terraformutils.Resource{r}
		if err := g.PostConvertHook(); err != nil {
			t.Fatal(err)
		}
		delete(r.Item, "depends_on")
		if got := fmt.Sprint(r.Item); got != fmt.Sprint(want) {
			t.Errorf("proxied = %s: got %v, want %v", proxied, got, want)
		}
	}
}
