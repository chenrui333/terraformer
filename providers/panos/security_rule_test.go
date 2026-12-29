// SPDX-License-Identifier: Apache-2.0

package panos

import (
	"reflect"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils"
)

// Before version 1.9.0 the provider requires HIP profiles, so the conversion
// keeps an empty list. Later versions leave it out, and any value would be a
// change in the next plan.
func TestSecurityRuleWithoutHIPProfiles(t *testing.T) {
	for kind, service := range map[string]terraformutils.ServiceGenerator{
		"panos_security_rule_group": &FirewallPolicyGenerator{}, "panos_panorama_security_rule_group": &PanoramaPolicyGenerator{},
	} {
		r := terraformutils.NewSimpleResource("rules", "rules", kind, "panos", nil)
		r.Item = map[string]any{"rule": []any{
			map[string]any{"name": "optional"}, map[string]any{"name": "required", "hip_profiles": []any{}}, map[string]any{"name": "set", "hip_profiles": []any{"laptops"}},
		}}
		service.SetResources([]terraformutils.Resource{r})
		if err := service.PostConvertHook(); err != nil {
			t.Fatal(err)
		}
		want := []any{
			map[string]any{"name": "optional"}, map[string]any{"name": "required", "hip_profiles": []any{"any"}}, map[string]any{"name": "set", "hip_profiles": []any{"laptops"}},
		}
		if got := r.Item["rule"]; !reflect.DeepEqual(got, want) {
			t.Errorf("%s: got %v", kind, got)
		}
	}
}
