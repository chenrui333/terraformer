// SPDX-License-Identifier: Apache-2.0

package terraformutils_test

import (
	"bytes"
	"encoding/json"
	"log"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/internal/credentialtest"
	"github.com/chenrui333/terraformer/terraformutils"
)

// Every rule must have the same effect on an import and on a saved plan, in
// whatever form the resource holds the value.
func TestCredentialRules(t *testing.T) {
	var output bytes.Buffer
	defer log.SetOutput(log.Writer())
	log.SetOutput(&output)
	for _, tc := range credentialtest.RuleCases(t) {
		for form, r := range tc.Resources(t) {
			t.Run(tc.Name+" in "+form, func(t *testing.T) {
				output.Reset()
				kind := strings.TrimPrefix(tc.Type, r.Provider+"_")
				id := r.InstanceState.ID
				filters := func(value string) []terraformutils.ResourceFilter {
					return []terraformutils.ResourceFilter{{ServiceName: kind, FieldPath: "id", AcceptableValues: []string{value}}}
				}
				replay := func(filters []terraformutils.ResourceFilter, rows ...terraformutils.Resource) error {
					err := terraformutils.CheckCredentials(map[string][]terraformutils.Resource{"svc": rows}, filters)
					if err != nil && strings.Contains(err.Error(), credentialtest.Canary) {
						t.Errorf("the error has the credential: %v", err)
					}
					return err
				}
				if refused := replay(nil, r) != nil; refused != (tc.Skipped || tc.Cleared) {
					t.Errorf("replay refused = %t", refused)
				}
				if tc.Skipped && replay(filters("another"), r) == nil {
					t.Error("replay accepted a resource that the filter does not name")
				}
				if tc.Skipped {
					if refused := replay(filters(id), r) != nil; refused == tc.OnRequest {
						t.Errorf("replay refused a requested resource = %t", refused)
					}
				}

				for _, requested := range []bool{true, false} {
					s := terraformutils.Service{ProviderName: r.Provider, Resources: []terraformutils.Resource{r}}
					if requested {
						s.Filter = filters(id)
					}
					err := s.ApplyCredentialRules()
					if err != nil && strings.Contains(err.Error(), credentialtest.Canary) || strings.Contains(output.String(), credentialtest.Canary) {
						t.Errorf("a message has the credential: %v, %s", err, &output)
					}
					skipped := tc.Skipped && (!requested || !tc.OnRequest)
					if refused := err != nil; refused != (skipped && requested) {
						t.Fatalf("import error = %v, requested = %t", err, requested)
					}
					if err != nil {
						continue
					}
					if kept := len(s.Resources) != 0; kept == skipped {
						t.Fatalf("import kept = %t, requested = %t", kept, requested)
					}
					if skipped {
						continue
					}
					if err := replay(s.Filter, s.Resources...); err != nil {
						t.Errorf("replay refused what the import kept: %v", err)
					}
					if tc.Cleared {
						if saved, err := json.Marshal(s.Resources); err != nil || bytes.Contains(saved, []byte(credentialtest.Canary)) {
							t.Errorf("the import kept the credential: %s, %v", saved, err)
						}
					}
				}
			})
		}
	}
}

func TestCheckCredentialsRejectsUnreadableState(t *testing.T) {
	r := terraformutils.NewSimpleResource("one", "one", "heroku_addon", "heroku", nil)
	r.InstanceState.TypedAttributes = json.RawMessage(`{"config_var_values":` + credentialtest.Canary)
	err := terraformutils.CheckCredentials(map[string][]terraformutils.Resource{"addon": {r}}, nil)
	if err == nil || strings.Contains(err.Error(), credentialtest.Canary) {
		t.Fatalf("got %v", err)
	}
}

func TestFiltersCannotHoldCredentials(t *testing.T) {
	const secret = credentialtest.Canary
	for _, tc := range []struct {
		provider, filter string
		refused          bool
	}{
		{"aws", "Name=client_secret;Value=" + secret, true},
		{"aws", "Type=cognito_user_pool_client;Name=client_secret;Value=" + secret, true},
		{"launchdarkly", "Type=project;Name=environments.production.api_key;Value=" + secret, true},
		{"kubernetes", "Type=secret_v1;Name=data.password;Value=" + secret, true},
		{"aws", "Name=client_secret", false}, // Only whether it is set.
		{"aws", "Type=ssm_parameter;Name=type;Value=String", false},
		{"aws", "Type=cognito_user_pool;Name=client_secret;Value=other", false},
		{"aws", "cognito_user_pool_client=client", false},
	} {
		filters, err := terraformutils.ParseFilter(tc.filter)
		if err != nil {
			t.Fatal(err)
		}
		err = terraformutils.CheckFilters(tc.provider, filters)
		if (err != nil) != tc.refused || err != nil && strings.Contains(err.Error(), secret) {
			t.Errorf("%s: %v", tc.filter, err)
		}
	}
}
