// SPDX-License-Identifier: Apache-2.0

// Package credentialtest checks what a service does with refreshed resources
// that hold a credential.
package credentialtest

import (
	"bytes"
	"encoding/json"
	"log"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils"
)

// Secret stands for a credential. No output may contain it.
const Secret = "canary-credential"

// Case is one refreshed resource. Skipped tells if it must not be imported.
type Case struct {
	Name, Type string
	Item       map[string]any
	Skipped    bool
}

// Run passes each case through the service, once as part of a full inventory
// and once selected by its ID.
func Run(t *testing.T, provider string, newService func() terraformutils.ServiceGenerator, cases []Case) {
	t.Helper()
	for _, tc := range cases {
		t.Run(tc.Name, func(t *testing.T) {
			for _, filter := range []string{"", strings.TrimPrefix(tc.Type, provider+"_") + "=requested"} {
				kept, output, err := convert(t, provider, newService(), tc, filter)
				if strings.Contains(output, Secret) || err != nil && strings.Contains(err.Error(), Secret) {
					t.Errorf("filter %q: a message contains the credential", filter)
				}
				if refused := err != nil; refused != (tc.Skipped && filter != "") {
					t.Fatalf("filter %q: error = %v", filter, err)
				} else if refused {
					if !strings.Contains(err.Error(), tc.Type+` "requested"`) {
						t.Errorf("error = %v, want the resource", err)
					}
					continue
				}
				if (len(kept) == 0) != tc.Skipped {
					t.Fatalf("filter %q: kept %d resources, want skipped = %t", filter, len(kept), tc.Skipped)
				}
				if tc.Skipped && !strings.Contains(output, "Skipping "+tc.Type) {
					t.Errorf("log = %q, want the skipped resource", output)
				}
			}
		})
	}
}

func convert(t *testing.T, provider string, service terraformutils.ServiceGenerator, tc Case, filter string) ([]terraformutils.Resource, string, error) {
	t.Helper()
	service.SetProviderName(provider)
	if filter != "" {
		if err := service.ParseFilters([]string{filter}); err != nil {
			t.Fatal(err)
		}
	}
	r := terraformutils.NewSimpleResource("requested", "requested", tc.Type, provider, nil)
	raw, err := json.Marshal(tc.Item)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &r.Item); err != nil {
		t.Fatal(err)
	}
	service.SetResources([]terraformutils.Resource{r})
	var output bytes.Buffer
	defer log.SetOutput(log.Writer())
	log.SetOutput(&output)
	err = service.PostConvertHook()
	return service.GetResources(), output.String(), err
}
