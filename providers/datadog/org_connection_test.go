// SPDX-License-Identifier: Apache-2.0

package datadog

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/DataDog/datadog-api-client-go/v2/api/datadog"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

func TestOrgConnectionDenial(t *testing.T) {
	selected := []terraformutils.ResourceFilter{{ServiceName: "org_connection", FieldPath: "id", AcceptableValues: []string{"x"}}}
	for _, tc := range []struct {
		name      string
		requested []string
		filter    []terraformutils.ResourceFilter
		status    int
		fails     bool
	}{
		{"wildcard", []string{"*"}, nil, http.StatusForbidden, false},
		{"wildcard and name", []string{"*", "org_connection"}, nil, http.StatusForbidden, true},
		{"named service", []string{"org_connection"}, nil, http.StatusForbidden, true},
		{"typed filter", []string{"*"}, selected, http.StatusForbidden, true},
		{"caller without a selection", nil, nil, http.StatusForbidden, true},
		{"server error", []string{"*"}, nil, http.StatusInternalServerError, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(`{"errors":["Forbidden"]}`))
			}))
			defer server.Close()
			key := newAPIKeyTestGenerator(server, tc.filter)
			provider := DatadogProvider{datadogClient: key.Args["datadogClient"].(*datadog.APIClient), auth: t.Context()}
			provider.SetRequestedResources(tc.requested)
			if err := provider.InitService("org_connection", false); err != nil {
				t.Fatal(err)
			}
			provider.Service.(*OrgConnectionGenerator).Filter = tc.filter
			skips := &importreport.Skips{}
			provider.Service.CollectSkips(skips)
			err := provider.Service.InitResources()
			if (err != nil) != tc.fails {
				t.Errorf("InitResources() error = %v, want failure %t", err, tc.fails)
			}
			if denied := importreport.ReasonFor(err, "") == importreport.ReasonPermission; denied != (tc.fails && tc.status == http.StatusForbidden) {
				t.Errorf("reason of %v is a denial: %t", err, denied)
			}
			if got := skips.All(); (len(got) == 1 && got[0] == importreport.Skip{Reason: importreport.ReasonPermission, Type: "datadog_org_connection", Lists: 1}) == tc.fails {
				t.Errorf("counted %v", got)
			}
		})
	}
}
