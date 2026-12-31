// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/version"
)

// Exercise the real wire decoder and provider preflight without calling a cloud
// adapter. Even a rejected plan must never reach the provider's Init hook.
func FuzzSavedPlanReplay(f *testing.F) {
	const selection = `,"Options":{"Resources":["networks"],"PathPattern":"out","Output":"hcl"},"ImportedResource":{"networks":[]}}`
	prefix := `{"Version":"` + version.Version + `","Provider":"google-beta","Args":`
	for _, args := range []string{`["global","demo","beta"]`, `[]`, `null`, `[1]`, `["global",null,"beta"]`} {
		f.Add([]byte(prefix + args + selection))
	}
	f.Add([]byte(`{"Version":"0.13.20","Provider":"metal"}`))
	f.Add([]byte(`{"Version":"` + version.Version + `","Provider":"aws","Args":["",""],"ProviderSource":"old/aws"` + selection))
	f.Add([]byte(prefix + `["global","demo","beta"]` + selection + `{}`))
	f.Fuzz(func(t *testing.T, data []byte) {
		plan, err := decodePlan(bytes.NewReader(data))
		if err != nil {
			return
		}
		if !json.Valid(data) || plan.Version != version.Version ||
			(plan.ProviderSource != "" && !strings.EqualFold(plan.ProviderSource, terraformutils.ProviderSource(plan.Provider))) {
			t.Fatal("accepted trailing content, wrong version or incompatible publisher")
		}
		p := &initializationTrackingProvider{}
		create := func() terraformutils.ProviderGenerator { return p }
		_, err = initSavedPlan(plan, map[string]func() terraformutils.ProviderGenerator{"google": create, "aws": create})
		if err != nil {
			if p.initCalled {
				t.Fatal("rejected plan initialized a provider")
			}
			return
		}
		switch plan.Provider {
		case "google-beta":
			if len(plan.Args) != 3 || plan.Args[2] != "beta" {
				t.Fatal("incorrect beta provider routing")
			}
		case "google":
			if len(plan.Args) != 2 && (len(plan.Args) != 3 || plan.Args[2] != "") {
				t.Fatal("incorrect stable provider routing")
			}
		case "aws":
			if len(plan.Args) != 2 {
				t.Fatal("incomplete AWS scope")
			}
		default:
			t.Fatal("accepted an unavailable provider")
		}
	})
}

func FuzzSavedPlanSelection(f *testing.F) {
	f.Add("svc", "svc", "other", false)
	f.Add("svc", "other", "", true)
	f.Add("svc", "svc", "svc", true)
	f.Add("*", "svc", "", false)
	f.Fuzz(func(t *testing.T, selected, service, excluded string, duplicate bool) {
		plan := ImportPlan{
			Options:          ImportOptions{Resources: []string{selected}, Excludes: []string{excluded}},
			ImportedResource: map[string][]terraformutils.Resource{service: nil},
		}
		if duplicate {
			// A repeated selection must not hide an extra service by making the
			// slice length equal the inventory size.
			plan.Options.Resources = append(plan.Options.Resources, selected)
			plan.ImportedResource[selected] = nil
		}
		err := plan.validateResources()
		if selected != service || service == excluded || selected == "*" {
			if err == nil {
				t.Fatal("accepted an incomplete or unselected service")
			}
		} else if service == "svc" && err != nil {
			t.Fatalf("rejected an explicitly selected empty service: %v", err)
		}
	})
}
