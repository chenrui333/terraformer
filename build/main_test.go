// SPDX-License-Identifier: Apache-2.0

package main

import "testing"

func TestOperationsProfileOptions(t *testing.T) {
	for _, tc := range []struct{ profile, with string }{
		{"aws", ""}, {"infra", "vault,vault"}, {"infra", "okta,"},
		{"cluster", "aws"}, {"cluster", "vault,tfm_google"},
	} {
		if _, _, err := operationsProfile("..", tc.profile, tc.with); err == nil {
			t.Errorf("accepted profile %q with %q", tc.profile, tc.with)
		}
	}
	for _, profile := range []string{"infra", "cluster"} {
		tags, name, err := operationsProfile("..", profile, "vault,okta")
		if err != nil {
			t.Fatal(err)
		}
		reversed, other, err := operationsProfile("..", profile, "okta,vault")
		if err != nil || reversed != tags || other != name || name != "terraformer-"+profile+"-okta-vault" {
			t.Errorf("unstable selection: %s %s vs %s %s: %v", name, tags, other, reversed, err)
		}
	}
}
