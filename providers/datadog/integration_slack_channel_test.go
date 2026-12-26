// SPDX-License-Identifier: Apache-2.0

package datadog

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path"
	"strings"
	"testing"

	"github.com/DataDog/datadog-api-client-go/v2/api/datadog"
)

func TestSlackChannelsOfEveryAccount(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		account := path.Base(path.Dir(r.URL.Path))
		w.Header().Set("Content-Type", "application/json")
		_, _ = strings.NewReader(`[{"name":"#` + account + `"}]`).WriteTo(w)
	}))
	defer server.Close()
	config := datadog.NewConfiguration()
	config.Servers = datadog.ServerConfigurations{{URL: server.URL}}

	for name, tc := range map[string]struct {
		filters []string
		want    string
	}{
		"accounts": {[]string{"Type=integration_slack_channel;Name=account_name;Value=acct1:acct2"}, "acct1:#acct1 acct2:#acct2"},
		"id first": {[]string{"integration_slack_channel='acct0:#ops'", "Type=integration_slack_channel;Name=account_name;Value=acct1"}, "acct0:#ops acct1:#acct1"},
	} {
		t.Run(name, func(t *testing.T) {
			p := &DatadogProvider{auth: context.Background(), datadogClient: datadog.NewAPIClient(config)}
			if err := p.InitService("integration_slack_channel", false); err != nil {
				t.Fatal(err)
			}
			if err := p.Service.ParseFilters(tc.filters); err != nil {
				t.Fatal(err)
			}
			if err := p.Service.InitResources(); err != nil {
				t.Fatal(err)
			}
			var ids []string
			for _, r := range p.Service.GetResources() {
				ids = append(ids, r.InstanceState.ID)
			}
			if got := strings.Join(ids, " "); got != tc.want {
				t.Fatalf("channels = %q, want %q", got, tc.want)
			}
		})
	}
}
