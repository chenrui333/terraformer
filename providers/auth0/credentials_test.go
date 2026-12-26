// SPDX-License-Identifier: Apache-2.0

package auth0

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/internal/credentialtest"
	"github.com/chenrui333/terraformer/terraformutils"
)

func TestLogStreamsWithCredentialsAreNotImported(t *testing.T) {
	const stream = "auth0_log_stream"
	sink := func(field, value string) map[string]any {
		return map[string]any{"name": "logs", "sink": []map[string]any{{field: value}}}
	}
	credentialtest.Run(t, "auth0", func() terraformutils.ServiceGenerator { return &LogStreamGenerator{} }, []credentialtest.Case{
		{Name: "datadog", Type: stream, Skipped: true, Item: sink("datadog_api_key", credentialtest.Secret)},
		{Name: "http", Type: stream, Skipped: true, Item: sink("http_authorization", credentialtest.Secret)},
		{Name: "segment", Type: stream, Skipped: true, Item: sink("segment_write_key", credentialtest.Secret)},
		{Name: "splunk", Type: stream, Skipped: true, Item: sink("splunk_token", credentialtest.Secret)},
		{Name: "http without authorization", Type: stream, Item: sink("http_endpoint", "https://logs.example.com")},
		{Name: "eventbridge", Type: stream, Item: sink("aws_account_id", "123456789012")},
	})
}

func TestApplicationsWithAddonCredentialsAreNotImported(t *testing.T) {
	const client = "auth0_client"
	addon := func(name, field, value string) map[string]any {
		return map[string]any{"name": "app", "addons": []map[string]any{{name: []map[string]any{{field: value}}}}}
	}
	cases := []credentialtest.Case{
		{Name: "no add-ons", Type: client, Item: map[string]any{"name": "app"}},
		{Name: "no credential", Type: client, Item: addon("zendesk", "account_name", "support")},
	}
	for _, path := range [][2]string{
		{"azure_blob", "storage_access_key"}, {"azure_sb", "sas_key"}, {"firebase", "private_key"}, {"firebase", "private_key_id"},
		{"firebase", "secret"}, {"layer", "key_id"}, {"layer", "private_key"}, {"sap_api", "service_password"}, {"wams", "master_key"},
	} {
		cases = append(cases, credentialtest.Case{
			Name: strings.Join(path[:], "."), Type: client, Skipped: true, Item: addon(path[0], path[1], credentialtest.Secret),
		})
	}
	credentialtest.Run(t, "auth0", func() terraformutils.ServiceGenerator { return &ClientGenerator{} }, cases)
}

func TestSigningSecretIsNotExported(t *testing.T) {
	r := terraformutils.NewSimpleResource("api", "api", "auth0_resource_server", "auth0", nil)
	r.Item = map[string]any{"signing_alg": "HS256", "signing_secret": credentialtest.Secret}
	r.InstanceState.Attributes = map[string]string{"signing_alg": "HS256", "signing_secret": credentialtest.Secret}
	r.InstanceState.SetTypedAttributes(json.RawMessage(`{"signing_alg":"HS256","signing_secret":"` + credentialtest.Secret + `"}`))
	var g ResourceServerGenerator
	g.SetResources([]terraformutils.Resource{r})
	if err := g.PostConvertHook(); err != nil {
		t.Fatal(err)
	}
	output, err := json.Marshal(g.GetResources())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(output), credentialtest.Secret) || !strings.Contains(string(output), "HS256") {
		t.Fatalf("exported %s", output)
	}
}
