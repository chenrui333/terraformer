// SPDX-License-Identifier: Apache-2.0

package ibm

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/internal/credentialtest"
	"github.com/chenrui333/terraformer/terraformutils"
)

// The API returns a hash of a credential, but a secret reference as it is.
func TestToolsWithCredentialsAreNotImported(t *testing.T) {
	const hash = "hash:SHA3-512:0123456789abcdef"
	parameters := func(field, value string) map[string]any {
		return map[string]any{"parameters": []map[string]any{{"name": "tool", field: value}}}
	}
	cases := []credentialtest.Case{
		{Name: "no credential", Type: "ibm_cd_toolchain_tool_jira", Item: parameters("api_url", "https://jira.example.com")},
		{Name: "no parameters", Type: "ibm_cd_toolchain_tool_devopsinsights", Item: map[string]any{}},
	}
	for _, tool := range [][]string{
		{"artifactory", "token"}, {"githubconsolidated", "api_token", "github_app_credential_private_key"}, {"gitlab", "api_token"},
		{"hashicorpvault", "password", "role_id", "secret_id", "token"}, {"hostedgit", "api_token"}, {"jenkins", "api_token"},
		{"jira", "api_token"}, {"nexus", "token"}, {"pagerduty", "service_key"}, {"privateworker", "worker_queue_credentials"},
		{"saucelabs", "access_key"}, {"securitycompliance", "scc_api_key"}, {"slack", "webhook"}, {"sonarqube", "user_password"},
	} {
		kind := "ibm_cd_toolchain_tool_" + tool[0]
		for _, field := range tool[1:] {
			cases = append(cases, credentialtest.Case{Name: tool[0] + " " + field, Type: kind, Skipped: true, Item: parameters(field, hash)})
		}
	}
	for _, reference := range []string{
		"{vault::secrets.group.name}", "ref://secrets-manager.eu-de.Default.main/default/name",
		"crn:v1:bluemix:public:secrets-manager:eu-de:a/0123:4567:secret:89ab",
	} {
		cases = append(cases, credentialtest.Case{Name: reference[:5], Type: "ibm_cd_toolchain_tool_slack", Item: parameters("webhook", reference)})
	}
	credentialtest.Run(t, "ibm", func() terraformutils.ServiceGenerator { return &ToolchainGenerator{} }, cases)
}

func TestSkippedWorkerIsNotReferenced(t *testing.T) {
	worker := terraformutils.NewSimpleResource("chain/worker", "worker", "ibm_cd_toolchain_tool_privateworker", "ibm", nil)
	worker.InstanceState.Attributes["tool_id"] = "worker"
	worker.Item = map[string]any{"parameters": []any{map[string]any{"worker_queue_credentials": "hash:SHA3-512:01"}}}
	pipeline := terraformutils.NewSimpleResource("pipeline", "pipeline", "ibm_cd_tekton_pipeline", "ibm", nil)
	pipeline.Item = map[string]any{"worker": []any{map[string]any{"id": "worker"}}}
	var g ToolchainGenerator
	g.ProviderName = "ibm"
	g.Resources = []terraformutils.Resource{worker, pipeline}
	if err := g.PostConvertHook(); err != nil {
		t.Fatal(err)
	}
	if len(g.Resources) != 1 {
		t.Fatalf("kept %d resources, want the pipeline", len(g.Resources))
	}
	if id := g.Resources[0].Item["worker"].([]any)[0].(map[string]any)["id"]; id != "worker" {
		t.Errorf("worker ID = %v, want the literal ID of the skipped worker", id)
	}
}

func TestJenkinsWebhookURLIsNotExported(t *testing.T) {
	r := terraformutils.NewSimpleResource("chain/tool", "jenkins", "ibm_cd_toolchain_tool_jenkins", "ibm", nil)
	r.Item = map[string]any{"parameters": []any{map[string]any{"name": "ci", "webhook_url": credentialtest.Secret}}}
	r.InstanceState.Attributes = map[string]string{"parameters.#": "1", "parameters.0.name": "ci", "parameters.0.webhook_url": credentialtest.Secret}
	r.InstanceState.SetTypedAttributes(json.RawMessage(`{"parameters":[{"name":"ci","webhook_url":"` + credentialtest.Secret + `"}]}`))
	var g ToolchainGenerator
	g.Resources = []terraformutils.Resource{r}
	if err := g.PostConvertHook(); err != nil {
		t.Fatal(err)
	}
	output, err := json.Marshal(g.Resources)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(output), credentialtest.Secret) || !strings.Contains(string(output), `"ci"`) {
		t.Fatalf("exported %s", output)
	}
}
