// SPDX-License-Identifier: Apache-2.0

package terraformutils_test

import (
	"bytes"
	"encoding/json"
	"io"
	"log"
	"slices"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/internal/credentialtest"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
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
				// Saved filters keep the spelling of the command line.
				full := filters(id)
				full[0].ServiceName = tc.Type
				if tc.Skipped && (replay(full, r) == nil) != tc.OnRequest {
					t.Error("replay does not know the filter by its full type")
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

// An import, its hooks, the check before publication and a replay see the same
// resource in different states. They must agree, or an import stops with a
// refusal that no new import can fix, or a plan publishes what it skipped.
func TestCredentialDecisionsAgree(t *testing.T) {
	defer log.SetOutput(log.Writer())
	log.SetOutput(io.Discard)
	check := func(r terraformutils.Resource) error {
		return terraformutils.CheckCredentials(map[string][]terraformutils.Resource{"svc": {r}}, nil)
	}
	saved := func(r terraformutils.Resource) terraformutils.Resource {
		raw, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		var loaded terraformutils.Resource
		if err := json.Unmarshal(raw, &loaded); err != nil {
			t.Fatal(err)
		}
		return loaded
	}
	failures := 0
	for _, tc := range slices.Concat(credentialtest.RuleCases(t), credentialtest.Values()) {
		forms := tc.Resources(t)
		// A refreshed resource has the value in every representation.
		all := saved(forms["configuration"])
		all.InstanceState.TypedAttributes = forms["typed state"].InstanceState.TypedAttributes
		all.InstanceState.Attributes = forms["flat state"].InstanceState.Attributes
		forms["all"] = all
		for form, r := range forms {
			disagree := func(step string, err error) {
				if failures++; failures <= 20 {
					t.Errorf("%s in %s: %s: %v", tc.Name, form, step, err)
				}
			}
			refused := saved(r)
			s := terraformutils.Service{ProviderName: r.Provider, Resources: []terraformutils.Resource{r}}
			if err := s.ApplyCredentialRules(); err != nil {
				t.Fatal(err)
			}
			if len(s.Resources) == 0 {
				rows := []terraformutils.Resource{refused}
				if check(rows[0]) == nil {
					disagree("replay accepts what the import skips", nil)
				}
				terraformutils.EscapeResourceLiterals(rows)
				if check(saved(rows[0])) == nil {
					disagree("replay accepts what the import skips, once escaped", nil)
				}
				continue
			}
			if err := check(s.Resources[0]); err != nil {
				disagree("check after the import", err)
			}
			terraformutils.EscapeResourceLiterals(s.Resources)
			if err := check(s.Resources[0]); err != nil {
				disagree("check after escaping", err)
			}
			if err := check(saved(s.Resources[0])); err != nil {
				disagree("replay", err)
			}
		}
	}
	if failures > 20 {
		t.Errorf("and %d more", failures-20)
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
		{"aws", "Type=aws_cognito_user_pool_client;Name=client_secret;Value=" + secret, true},
		{"google-beta", "Type=container_cluster;Name=master_auth.client_key;Value=" + secret, true},
		{"google", "Type=container_cluster;Name=master_auth.client_key;Value=" + secret, true},
		{"datadog", "Type=synthetics_test;Name=request_basicauth.password;Value=" + secret, true},
		{"datadog", "Type=synthetics_test;Name=request_basicauth.password;Value='{{ PASSWORD }}'", false},
		{"ibm", "Type=cd_toolchain_tool_gitlab;Name=parameters.api_token;Value=" + secret, true},
		{"mackerel", "Type=monitor;Name=external.headers.Authorization;Value=" + secret, true},
		{"mackerel", "Type=monitor;Name=external.headers.Accept;Value=text/plain", false},
		{"aws", "Type=api_gateway_stage;Name=variables.dbPassword;Value=" + secret, true},
		{"aws", "Type=codepipeline_webhook;Name=authentication;Value=GITHUB_HMAC", false},
		{"aws", "Type=ssm_parameter;Name=value;Value='postgres://app:" + secret + "@db/x'", true},
		{"aws", "Type=ssm_parameter;Name=value;Value=blue", false},
		{"fastly", "Type=service_vcl;Name=logging_https.header_value;Value=" + secret, true},
		{"fastly", "Type=service_compute;Name=logging_syslog.token;Value=" + secret, true},
		{"fastly", "Type=service_vcl;Name=logging_https.url;Value=https://logs.example.com/", false},
		// These names are clear only with the type.
		{"aws", "Name=value;Value=blue", false},
		{"azurerm", "Name=logs;Value=blue", false},
		{"datadog", "Name=key;Value=blue", false},
	} {
		filters, err := terraformutils.ParseFilter(tc.filter)
		if err != nil {
			t.Fatal(err)
		}
		err = terraformutils.CheckFilters(tc.provider, filters, nil)
		if (err != nil) != tc.refused || err != nil && strings.Contains(err.Error(), secret) {
			t.Errorf("%s: %v", tc.filter, err)
		}
		if err != nil && importreport.ReasonFor(err, importreport.ReasonIncompleteDiscovery) != importreport.ReasonOperatorInput {
			t.Errorf("%s: the report asks the user to run the import again", tc.filter)
		}
	}
	filters, err := terraformutils.ParseFilter("Name=value;Value=" + secret)
	if err != nil {
		t.Fatal(err)
	}
	for kind, refused := range map[string]bool{"aws_ssm_parameter": false, "aws_api_gateway_api_key": true} {
		types := terraformutils.ResourceTypes([]terraformutils.Resource{terraformutils.NewSimpleResource("one", "one", kind, "aws", nil)})
		if err := terraformutils.CheckFilters("aws", filters, types); (err != nil) != refused {
			t.Errorf("with %s discovered: %v", kind, err)
		}
	}
}

// A resource that the rules leave out has a reason, so it is not lost.
func TestCredentialSkipsAreNotLosses(t *testing.T) {
	defer log.SetOutput(log.Writer())
	log.SetOutput(io.Discard)
	for _, tc := range credentialtest.RuleCases(t) {
		if !tc.Skipped {
			continue
		}
		for form, r := range tc.Resources(t) {
			service := &terraformutils.Service{ProviderName: r.Provider, Resources: []terraformutils.Resource{r}}
			report := importreport.New()
			report.BeginScope(r.Provider, 0, importreport.Output{})
			skips := report.RecognizeService("svc")
			service.CollectSkips(skips)
			mapping := terraformutils.NewProvidersMapping(nil)
			mapping.AddService("svc", service)
			mapping.CleanupProviders(t.Context(), report, 0)
			want := []importreport.Skip{{Reason: importreport.ReasonCredential, Type: tc.Type, Objects: 1}}
			if got := skips.All(); !slices.Equal(got, want) {
				t.Errorf("%s in %s: got %v, want %v", tc.Name, form, got, want)
			}
		}
	}
}
