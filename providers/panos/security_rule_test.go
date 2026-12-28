// SPDX-License-Identifier: Apache-2.0

package panos

import (
	"reflect"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils"
)

// PAN-OS returns no HIP profiles for a rule without them. Any value would be a
// change in the next plan.
func TestSecurityRuleWithoutHIPProfiles(t *testing.T) {
	for kind, service := range map[string]terraformutils.ServiceGenerator{
		"panos_security_rule_group": &FirewallPolicyGenerator{}, "panos_panorama_security_rule_group": &PanoramaPolicyGenerator{},
	} {
		r := terraformutils.NewSimpleResource("rules", "rules", kind, "panos", nil)
		r.Item = map[string]any{"rule": []any{map[string]any{"name": "web"}}}
		service.SetResources([]terraformutils.Resource{r})
		if err := service.PostConvertHook(); err != nil {
			t.Fatal(err)
		}
		if got, want := r.Item["rule"], []any{map[string]any{"name": "web"}}; !reflect.DeepEqual(got, want) {
			t.Errorf("%s: got %v", kind, got)
		}
	}
}
