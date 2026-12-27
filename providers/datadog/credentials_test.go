// SPDX-License-Identifier: Apache-2.0

package datadog

import (
	"testing"

	"github.com/chenrui333/terraformer/internal/credentialtest"
	"github.com/chenrui333/terraformer/terraformutils"
)

func TestSyntheticsTestsWithCredentialsAreNotImported(t *testing.T) {
	const test = "datadog_synthetics_test"
	auth := func(fields map[string]any) []map[string]any { return []map[string]any{fields} }
	step := func(fields map[string]any) map[string]any {
		return map[string]any{"type": "api", "api_step": []map[string]any{{"name": "first"}, {"name": "second", "request_basicauth": auth(fields)}}}
	}
	cases := []credentialtest.Case{
		{Name: "variables", Type: test, Item: map[string]any{"request_basicauth": auth(map[string]any{"username": "u", "password": "{{ PASSWORD }}"})}},
		{Name: "step variables", Type: test, Item: step(map[string]any{"access_key": "{{ID}}", "secret_key": "{{KEY}}"})},
		{Name: "no login", Type: test, Item: map[string]any{"type": "api"}},
		{Name: "variable and text", Type: test, Skipped: true, Item: map[string]any{
			"request_basicauth": auth(map[string]any{"password": "{{ PREFIX }}" + credentialtest.Canary + "{{ SUFFIX }}"}),
		}},
	}
	for _, block := range []string{"request_headers", "request_metadata"} {
		header := func(name, value string) map[string]any { return map[string]any{block: map[string]any{name: value}} }
		inStep := func(fields map[string]any) map[string]any {
			return map[string]any{"type": "api", "api_step": []map[string]any{{"name": "first"}, fields}}
		}
		cases = append(cases,
			credentialtest.Case{Name: block, Type: test, Skipped: true, Item: header("Authorization", "Bearer "+credentialtest.Canary)},
			credentialtest.Case{Name: "step " + block, Type: test, Skipped: true, Item: inStep(header("x-api-key", credentialtest.Canary))},
			credentialtest.Case{Name: "variable " + block, Type: test, Item: header("Authorization", "{{ TOKEN }}")},
			credentialtest.Case{Name: "token variable " + block, Type: test, Item: header("Authorization", "Bearer {{ API_TOKEN }}")},
			credentialtest.Case{Name: "variable and text " + block, Type: test, Skipped: true, Item: header("Authorization", credentialtest.Canary+" {{ API_TOKEN }}")},
			credentialtest.Case{Name: "variable and suffix " + block, Type: test, Skipped: true, Item: header("Authorization", "Bearer {{ PREFIX }}"+credentialtest.Canary)},
			credentialtest.Case{Name: "plain " + block, Type: test, Item: inStep(header("Content-Type", "application/json"))})
	}
	// The variable must be the whole password, because the prefix is not a scheme here.
	cases = append(cases, credentialtest.Case{Name: "password with prefix", Type: test, Skipped: true, Item: map[string]any{
		"request_basicauth": auth(map[string]any{"password": "Token {{ PASSWORD }}"}),
	}})
	cases = append(cases, credentialtest.Case{Name: "proxy header", Type: test, Skipped: true, Item: map[string]any{
		"request_proxy": auth(map[string]any{"url": "https://proxy.example.com", "headers": map[string]any{"Proxy-Authorization": credentialtest.Canary}}),
	}})
	for _, field := range []string{"access_key", "client_secret", "password", "secret", "secret_key", "session_token"} {
		login := map[string]any{"username": "u", field: credentialtest.Canary}
		cases = append(cases,
			credentialtest.Case{Name: field, Type: test, Skipped: true, Item: map[string]any{"request_basicauth": auth(login)}},
			credentialtest.Case{Name: "step " + field, Type: test, Skipped: true, Item: step(login)})
	}
	credentialtest.Run(t, "datadog", func() terraformutils.ServiceGenerator { return &SyntheticsTestGenerator{} }, cases)
}
