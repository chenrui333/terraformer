// SPDX-License-Identifier: Apache-2.0

package okta

import (
	"testing"

	"github.com/chenrui333/terraformer/terraformutils"
	oktasdk "github.com/okta/okta-sdk-golang/v9/okta"
)

func TestPolicyAddressesAreStable(t *testing.T) {
	var policies []oktasdk.ListPolicies200ResponseInner
	for _, id := range []string{"00pAbC", "00pabc"} {
		policy := oktasdk.NewAccessPolicy("Any two factors", "ACCESS_POLICY")
		policy.SetId(id)
		policies = append(policies, oktasdk.ListPolicies200ResponseInner{AccessPolicy: policy})
	}
	first := AppSignOnPolicyGenerator{}.createResources(policies)
	second := AppSignOnPolicyGenerator{}.createResources(policies)
	for i, want := range []string{"any_two_factors_00pAbC", "any_two_factors_00pabc"} {
		want = terraformutils.TfSanitize(want)
		if first[i].ResourceName != want || second[i].ResourceName != want {
			t.Errorf("addresses = %s and %s, want %s twice", first[i].ResourceName, second[i].ResourceName, want)
		}
	}
}
