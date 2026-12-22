// SPDX-License-Identifier: Apache-2.0

package ibm

import (
	"errors"
	"net/http"
	"testing"

	"github.com/IBM/go-sdk-core/v5/core"
	"github.com/chenrui333/terraformer/terraformutils"
)

func TestCISPlanFeatures(t *testing.T) {
	failure := errors.New("rejected")
	for _, tc := range []struct {
		name     string
		response *core.DetailedResponse
		err      error
		filter   string
		fails    bool
	}{
		{"success", nil, nil, "", false},
		{"refused", &core.DetailedResponse{StatusCode: http.StatusForbidden}, failure, "", false},
		{"refused beside another selection", &core.DetailedResponse{StatusCode: http.StatusForbidden}, failure, "cis_domain", false},
		{"refused when selected", &core.DetailedResponse{StatusCode: http.StatusForbidden}, failure, "cis_routing", true},
		{"server error", &core.DetailedResponse{StatusCode: http.StatusBadGateway}, failure, "", true},
		{"no response", nil, failure, "", true},
	} {
		g := CISGenerator{}
		g.Filter = []terraformutils.ResourceFilter{{ServiceName: tc.filter}}
		if err := g.skipUnavailable("cis_routing", tc.response, tc.err); (err != nil) != tc.fails {
			t.Errorf("%s: error = %v, want failure %t", tc.name, err, tc.fails)
		}
	}
}
