//go:build !tfm_select || tfm_google

// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"strings"
	"testing"
)

func TestGoogleScopeDestinations(t *testing.T) {
	options := ImportOptions{
		Projects: []string{"one", "two"}, Regions: []string{"east", "west"}, PathPattern: DefaultPathPattern,
	}
	scopes, err := planGoogleImports(options)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{"one/east": true, "one/west": true, "two/east": true, "two/west": true}
	for _, scope := range scopes {
		key := scope.project + "/" + scope.region
		if !want[key] {
			t.Fatalf("unexpected or repeated scope %q", key)
		}
		delete(want, key)
		for _, service := range []string{"networks", "terraformer"} {
			got := Path(scope.pattern, "google-beta", service, "out")
			if got != "out/google-beta/"+scope.project+"/"+service+"/"+scope.region+"/" {
				t.Fatalf("wrong destination for %s: %s", key, got)
			}
		}
	}
	if len(want) != 0 {
		t.Fatalf("missing scopes: %v", want)
	}
}

func TestGoogleScopePreflight(t *testing.T) {
	for _, tc := range []struct {
		name string
		plan bool
		args []string
		want string
	}{
		{"shared plan", true, []string{"--projects=one,two", "--path-pattern={output}/{provider}"}, "collision"},
		{"shared state", false, []string{"--projects=one,two", "--path-pattern={output}/{service}"}, "collision"},
		{"collapsed region", true, []string{"--projects=one", "--regions=europe-west1,europe-west2", "--path-pattern={output}/{provider}/{service}/../shared"}, "collision"},
		{"duplicate region", false, []string{"--projects=one", "--regions=global,global"}, "collision"},
		{"invalid project", false, []string{"--projects=one,../two"}, "project"},
		{"empty region", false, []string{"--projects=one", "--regions=global,"}, "region"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cmd := newCmdGoogleImporter(ImportOptions{Plan: tc.plan})
			cmd.SilenceUsage, cmd.SilenceErrors = true, true
			// Invalid provider type prevents network access if preflight regresses.
			cmd.SetArgs(append([]string{"--resources=networks", "--provider-type=invalid"}, tc.args...))
			if err := cmd.Execute(); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("want %s error before Google initialization; got %v", tc.want, err)
			}
		})
	}
}
