// SPDX-License-Identifier: Apache-2.0

package myrasec

import (
	"testing"

	"github.com/chenrui333/terraformer/internal/credentialtest"
	"github.com/chenrui333/terraformer/terraformutils"
)

func TestSettingsWithNonceKeysAreNotImported(t *testing.T) {
	credentialtest.Run(t, "myrasec", func() terraformutils.ServiceGenerator { return &SettingsGenerator{} }, []credentialtest.Case{
		{Name: "key", Type: "myrasec_settings", Skipped: true, Item: map[string]any{"csp_nonce": true, "csp_nonce_psk": "!" + credentialtest.Canary + "!"}},
		{Name: "private key", Type: "myrasec_settings", Skipped: true, Item: map[string]any{"myra_ssl_certificate_key": []any{credentialtest.Canary}}},
		{Name: "no key", Type: "myrasec_settings", Item: map[string]any{"subdomain_name": "www.example.com"}},
	})
}
