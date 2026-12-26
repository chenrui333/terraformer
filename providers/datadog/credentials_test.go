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
			"request_basicauth": auth(map[string]any{"password": "{{ PREFIX }}" + credentialtest.Secret + "{{ SUFFIX }}"}),
		}},
	}
	for _, field := range []string{"access_key", "client_secret", "password", "secret", "secret_key", "session_token"} {
		login := map[string]any{"username": "u", field: credentialtest.Secret}
		cases = append(cases,
			credentialtest.Case{Name: field, Type: test, Skipped: true, Item: map[string]any{"request_basicauth": auth(login)}},
			credentialtest.Case{Name: "step " + field, Type: test, Skipped: true, Item: step(login)})
	}
	credentialtest.Run(t, "datadog", func() terraformutils.ServiceGenerator { return &SyntheticsTestGenerator{} }, cases)
}
