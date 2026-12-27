// SPDX-License-Identifier: Apache-2.0

package panos

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/internal/credentialtest"
	"github.com/chenrui333/terraformer/terraformutils"
)

func TestNTPKeysAreNotExported(t *testing.T) {
	r := terraformutils.NewSimpleResource("fw", "fw", "panos_general_settings", "panos", nil)
	r.Item = map[string]any{"hostname": "fw"}
	attrs := map[string]string{"hostname": "fw"}
	for _, key := range []string{"ntp_primary_auth_key", "ntp_secondary_auth_key"} {
		r.Item[key], attrs[key] = credentialtest.Canary, credentialtest.Canary
	}
	raw, err := json.Marshal(attrs)
	if err != nil {
		t.Fatal(err)
	}
	r.InstanceState.Attributes = attrs
	r.InstanceState.SetTypedAttributes(raw)
	var g FirewallDeviceConfigGenerator
	g.Resources = []terraformutils.Resource{r}
	if err := credentialtest.Convert(&g); err != nil {
		t.Fatal(err)
	}
	output, err := json.Marshal(g.Resources)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(output), credentialtest.Canary) || !strings.Contains(string(output), "hostname") {
		t.Fatalf("exported %s", output)
	}
}

func TestGeneralSettingsWithProxyPasswordAreNotImported(t *testing.T) {
	const settings = "panos_general_settings"
	credentialtest.Run(t, "panos", func() terraformutils.ServiceGenerator { return &FirewallDeviceConfigGenerator{} }, []credentialtest.Case{
		{Name: "proxy password", Type: settings, Skipped: true, Item: map[string]any{"hostname": "fw", "proxy_password": "(incorrect proxy password)"}},
		{Name: "proxy without password", Type: settings, Item: map[string]any{"hostname": "fw", "proxy_server": "proxy.example.com"}},
	})
}
