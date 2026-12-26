// SPDX-License-Identifier: Apache-2.0

package cloudflare

import (
	"testing"

	"github.com/chenrui333/terraformer/internal/credentialtest"
	"github.com/chenrui333/terraformer/terraformutils"
)

func TestApplicationsWithSCIMCredentialsAreNotImported(t *testing.T) {
	const application = "cloudflare_zero_trust_access_application"
	scim := func(authentication map[string]any) map[string]any {
		return map[string]any{"name": "app", "scim_config": map[string]any{"remote_uri": "https://scim.example.com", "authentication": authentication}}
	}
	credentialtest.Run(t, "cloudflare", func() terraformutils.ServiceGenerator { return &AccessGenerator{} }, []credentialtest.Case{
		{Name: "password", Type: application, Skipped: true, Item: scim(map[string]any{"scheme": "httpbasic", "user": "u", "password": credentialtest.Secret})},
		{Name: "token", Type: application, Skipped: true, Item: scim(map[string]any{"scheme": "oauthbearertoken", "token": credentialtest.Secret})},
		{Name: "client secret", Type: application, Skipped: true, Item: scim(map[string]any{"scheme": "oauth2", "client_secret": credentialtest.Secret})},
		{Name: "credential not returned", Type: application, Skipped: true, Item: scim(map[string]any{"scheme": "httpbasic", "user": "u"})},
		{Name: "no authentication", Type: application, Item: map[string]any{"name": "app", "scim_config": map[string]any{"remote_uri": "https://scim.example.com"}}},
		{Name: "no SCIM", Type: application, Item: map[string]any{"name": "app"}},
		{Name: "identity provider", Type: "cloudflare_zero_trust_access_identity_provider", Item: map[string]any{"name": "idp", "config": map[string]any{"client_id": "id"}}},
	})
}

// Cloudflare returns an empty value for an encrypted variable.
func TestPagesProjectsWithEncryptedVariablesAreNotImported(t *testing.T) {
	const project = "cloudflare_pages_project"
	configs := func(environment, kind, value string) map[string]any {
		variable := map[string]any{"type": kind}
		if value != "" {
			variable["value"] = value
		}
		return map[string]any{"name": "site", "deployment_configs": map[string]any{
			environment: map[string]any{"env_vars": map[string]any{"PLAIN": map[string]any{"type": "plain_text", "value": "1"}, "OTHER": variable}},
		}}
	}
	credentialtest.Run(t, "cloudflare", func() terraformutils.ServiceGenerator { return &PagesGenerator{} }, []credentialtest.Case{
		{Name: "production", Type: project, Skipped: true, Item: configs("production", "secret_text", "")},
		{Name: "preview", Type: project, Skipped: true, Item: configs("preview", "secret_text", credentialtest.Secret)},
		{Name: "plain text", Type: project, Item: configs("production", "plain_text", "2")},
		{Name: "no variables", Type: project, Item: map[string]any{"name": "site"}},
		{Name: "domain", Type: "cloudflare_pages_domain", Item: map[string]any{"name": "www.example.com"}},
	})
}
