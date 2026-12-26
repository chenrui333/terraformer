// SPDX-License-Identifier: Apache-2.0

package tencentcloud

import (
	"testing"

	"github.com/chenrui333/terraformer/internal/credentialtest"
	"github.com/chenrui333/terraformer/terraformutils"
)

func TestCDNDomainsWithKeysAreNotImported(t *testing.T) {
	const domain = "tencentcloud_cdn_domain"
	item := func(name string, block any) map[string]any {
		return map[string]any{"domain": "cdn.example.com", "https_config": []any{}, name: block}
	}
	cases := []credentialtest.Case{
		{Name: "no keys", Type: domain, Item: item("aws_private_access", []map[string]any{{"switch": "off"}})},
		{Name: "no signature", Type: domain, Item: item("authentication", []map[string]any{{"switch": "off"}})},
	}
	for _, access := range []string{"aws", "hw", "oss", "others", "qn"} {
		cases = append(cases, credentialtest.Case{Name: access, Type: domain, Skipped: true, Item: item(access+"_private_access", []map[string]any{
			{"switch": "on", "access_key": "id", "secret_key": "ca****al"},
		})})
	}
	for _, signature := range []string{"type_a", "type_b", "type_c", "type_d"} {
		cases = append(cases, credentialtest.Case{Name: signature, Type: domain, Skipped: true, Item: item("authentication", []map[string]any{
			{"switch": "on", signature: []map[string]any{{"secret_key": credentialtest.Canary}}},
		})})
	}
	credentialtest.Run(t, "tencentcloud", func() terraformutils.ServiceGenerator { return &CdnGenerator{} }, cases)
}
