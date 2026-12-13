// SPDX-License-Identifier: Apache-2.0

package datadog

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/DataDog/datadog-api-client-go/v2/api/datadog"
	"github.com/chenrui333/terraformer/terraformutils"
)

func TestDatadogV4RetiredServices(t *testing.T) {
	p := &DatadogProvider{}
	for _, name := range []string{"integration_aws", "integration_aws_lambda_arn", "integration_aws_log_collection", "application_key"} {
		if _, ok := p.GetSupportedService()[name]; ok {
			t.Errorf("wildcard discovery includes retired service %s", name)
		}
		if err := p.InitService("integration_aws_account", false); err != nil {
			t.Fatal(err)
		}
		want := "integration_aws_account"
		if name == "application_key" {
			want = "removed import support"
		}
		if err := p.InitService(name, false); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("missing migration guidance for %s: %v", name, err)
		}
		if p.GetService() != nil {
			t.Errorf("selecting %s left the previous service active", name)
		}
	}
}

func TestDatadogV4AccountRefresh(t *testing.T) {
	const state = `{
		"id":"cfg-1","aws_account_id":"123456789012","aws_partition":"aws",
		"auth_config":{"aws_auth_config_role":{"role_name":"Datadog","external_id":"trust-id"},"aws_auth_config_keys":null},
		"aws_regions":{"include_all":true,"include_only":null},
		"logs_config":{"lambda_forwarder":{"lambdas":[],"sources":[],"log_source_config":null}},
		"metrics_config":{"enabled":false,"namespace_filters":{"include_only":[],"exclude_only":null},
			"tag_filters":[],"metric_name_filters":[{"namespace":"AWS/EC2","include_only":["CPU*"],"exclude_only":null}]},
		"resources_config":{},"traces_config":{"xray_services":{"include_only":null,"include_all":null}}
	}`
	g := &IntegrationAWSAccountGenerator{}
	for _, raw := range []string{
		strings.Replace(state, `"aws_auth_config_keys":null`, `"aws_auth_config_keys":{"secret_access_key":"not-exportable"}`, 1),
		strings.Replace(state, `"resources_config":{}`, `"resources_config":null`, 1),
		strings.Replace(state, `"tag_filters":[]`, `"tag_filters":[{"namespace":"s3"}],"resource_type_tag_filters":[{"expression":"env:prod"}]`, 1),
		state,
	} {
		r := terraformutils.NewSimpleResource("cfg-1", "example", "datadog_integration_aws_account", "datadog", nil)
		r.InstanceState.SetTypedAttributes([]byte(raw))
		g.Resources = append(g.Resources, r)
	}
	if err := g.PostConvertHook(); err != nil {
		t.Fatal(err)
	}
	if len(g.Resources) != 1 || string(g.Resources[0].InstanceState.TypedAttributes) != state {
		t.Fatal("only the complete, role-based account should survive refresh unchanged")
	}
	hcl, err := terraformutils.Print(map[string]any{"resource": map[string]any{
		"datadog_integration_aws_account": map[string]any{"example": g.Resources[0].Item},
	}}, nil, "hcl", true)
	if err != nil {
		t.Fatal(err)
	}
	text := strings.Join(strings.Fields(string(hcl)), " ")
	for _, want := range []string{"resources_config { }", "xray_services { }", "lambda_forwarder {", "sources = []", "namespace_filters { include_only = [] }", "metric_name_filters {", `"CPU*"`, `role_name = "Datadog"`, `external_id = "trust-id"`, "enabled = false"} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in %s", want, text)
		}
	}
	for _, unwanted := range []string{"cfg-1", "aws_auth_config_keys", "exclude_only", "tag_filters", "null"} {
		if strings.Contains(text, unwanted) {
			t.Errorf("unexpected %q in %s", unwanted, text)
		}
	}
}

func TestDatadogV4AWSDiscovery(t *testing.T) {
	const role = `{"id":"cfg-1","type":"account","attributes":{"aws_account_id":"123456789012","aws_partition":"aws","auth_config":{"role_name":"Datadog"}}}`
	const keys = `{"id":"cfg-2","type":"account","attributes":{"aws_account_id":"123456789012","aws_partition":"aws","auth_config":{"access_key_id":"unavailable"}}}`
	for _, id := range []string{"", "cfg-1", "cfg-2", "failure"} {
		t.Run("id="+id, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				path := "/api/v2/integration/aws/accounts"
				if id != "" {
					path += "/" + id
				}
				if r.Method != http.MethodGet || r.URL.Path != path {
					t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
				}
				w.Header().Set("Content-Type", "application/json")
				switch id {
				case "":
					_, _ = fmt.Fprintf(w, `{"data":[%s,%s,%s]}`, role, keys, role)
				case "cfg-1":
					_, _ = fmt.Fprintf(w, `{"data":%s}`, role)
				case "cfg-2":
					_, _ = fmt.Fprintf(w, `{"data":%s}`, keys)
				default:
					w.WriteHeader(http.StatusForbidden)
				}
			}))
			defer server.Close()
			config := datadog.NewConfiguration()
			config.Servers = datadog.ServerConfigurations{{URL: server.URL}}
			p := &DatadogProvider{auth: context.Background(), datadogClient: datadog.NewAPIClient(config)}
			if err := p.InitService("integration_aws_account", false); err != nil {
				t.Fatal(err)
			}
			if id != "" {
				if err := p.Service.ParseFilters([]string{"Type=datadog_integration_aws_account;Name=id;Value=" + id}); err != nil {
					t.Fatal(err)
				}
			}
			err := p.Service.InitResources()
			if (err != nil) != (id == "failure") {
				t.Fatalf("discovery error = %v", err)
			}
			got := p.Service.GetResources()
			if id == "cfg-2" || id == "failure" {
				if len(got) != 0 {
					t.Fatal("unsafe account emitted")
				}
			} else if len(got) != 1 || got[0].InstanceState.ID != "cfg-1" || got[0].InstanceInfo.Type != "datadog_integration_aws_account" {
				t.Fatalf("expected only role integration with its Datadog config ID, got %v", got)
			}
		})
	}
}
