// SPDX-License-Identifier: Apache-2.0

package main

import (
	"slices"
	"testing"

	"github.com/chenrui333/terraformer/build/internal/selection"
)

func TestOperationsProfileOptions(t *testing.T) {
	for _, tc := range []struct{ profile, with string }{
		{"aws", ""}, {"infra", "vault,vault"}, {"infra", "okta,"},
		{"cluster", "aws"}, {"cluster", "vault,tfm_google"},
	} {
		providers, _, err := operationsProfile(tc.profile, tc.with, false)
		if err == nil {
			_, _, err = selection.Profile("..", providers)
		}
		if err == nil {
			t.Errorf("accepted profile %q with %q", tc.profile, tc.with)
		}
	}
	for _, profile := range []string{"infra", "cluster"} {
		providers, name, err := operationsProfile(profile, "vault,okta", false)
		if err != nil {
			t.Fatal(err)
		}
		reversed, other, err := operationsProfile(profile, "okta,vault", false)
		if err != nil || !slices.Equal(reversed, providers) || other != name || name != "terraformer-"+profile+"-okta-vault" {
			t.Errorf("unstable selection: %s %v vs %s %v: %v", name, providers, other, reversed, err)
		}
	}
	if _, _, err := operationsProfile("cluster", "", true); err == nil {
		t.Fatal("cluster accepted the AWS-only restriction")
	}
	if _, name, err := operationsProfile("infra", "vault", true); err != nil || name != "terraformer-infra-core-vault" {
		t.Fatalf("core build would overwrite the wrong variant: %q (%v)", name, err)
	}
}
