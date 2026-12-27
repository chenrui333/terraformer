// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"bytes"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/service/appsync"
	"github.com/aws/aws-sdk-go-v2/service/cognitoidentityprovider"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat"
	"github.com/zclconf/go-cty/cty"
)

const plantedSecret = "synthetic-secret-value"

func assertSecretUnreported(t *testing.T, err error) {
	t.Helper()
	if output := log.Writer().(*bytes.Buffer).String(); strings.Contains(output, plantedSecret) {
		t.Fatalf("logged a secret value: %s", output)
	}
	if err != nil && strings.Contains(err.Error(), plantedSecret) {
		t.Fatalf("secret value in error: %v", err)
	}
}

func TestSecureStringParametersAreNotImported(t *testing.T) {
	checkDiscoverySkip(t, "ssm_parameter", "/app/password", func(t *testing.T, filter string) error {
		g := SsmGenerator{AWSService: discoveryService(func(r *http.Request) (*http.Response, error) {
			body := `{}`
			switch _, action, _ := strings.Cut(r.Header.Get("X-Amz-Target"), "."); action {
			case "DescribeParameters":
				body = `{"Parameters":[{"Name":"/app/region","Type":"String"},{"Name":"/app/password","Type":"SecureString"},
					{"Name":"/app/hosts","Type":"StringList"}]}`
			case "GetParameter", "GetParameters", "GetParametersByPath":
				t.Fatalf("discovery called %s", action)
			}
			return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}, nil
		})}
		if err := g.ParseFilters([]string{filter}); err != nil {
			t.Fatal(err)
		}
		err := g.InitResources()
		if err == nil {
			assertResourceIDs(t, g.Resources, "aws_ssm_parameter /app/region", "aws_ssm_parameter /app/hosts")
		}
		return err
	})
}

// The provider reads an object again after discovery, and can then return a
// value that discovery did not see.
func TestRefreshedSecretsAreNotPublished(t *testing.T) {
	refreshed := func(kind, id string, attrs map[string]cty.Value) terraformutils.Resource {
		attrs["id"] = cty.StringVal(id)
		r := terraformutils.NewSimpleResource(id, id, kind, "aws", nil)
		r.InstanceState = tfcompat.NewInstanceStateShimmedFromValue(cty.ObjectVal(attrs), cty.ObjectVal(attrs).Type(), 0)
		return r
	}
	parameter := func(kind string) terraformutils.Resource {
		return refreshed("aws_ssm_parameter", "/app/setting", map[string]cty.Value{
			"type": cty.StringVal(kind), "value": cty.StringVal(plantedSecret),
		})
	}
	distribution := func(headers cty.Value) terraformutils.Resource {
		return refreshed("aws_cloudfront_distribution", "EDIST", map[string]cty.Value{
			"origin": cty.SetVal([]cty.Value{cty.ObjectVal(map[string]cty.Value{"origin_id": cty.StringVal("app"), "custom_header": headers})}),
		})
	}
	identityProvider := func(kind, detail string) terraformutils.Resource {
		return refreshed("aws_cognito_identity_provider", "us-east-1_abc:idp", map[string]cty.Value{
			"provider_type":    cty.StringVal(kind),
			"provider_details": cty.MapVal(map[string]cty.Value{detail: cty.StringVal(plantedSecret)}),
		})
	}
	configured := func(kind string, item map[string]any) terraformutils.Resource {
		r := terraformutils.NewSimpleResource("requested", "requested", kind, "aws", nil)
		r.Item = item
		return r
	}
	header := map[string]cty.Value{"name": cty.StringVal("X-Origin-Verify"), "value": cty.StringVal(plantedSecret)}
	for _, tc := range []struct {
		name     string
		resource terraformutils.Resource
		refused  bool
	}{
		{"String", parameter("String"), false},
		{"StringList", parameter("StringList"), false},
		{"SecureString", parameter("SecureString"), true},
		{"SAML", identityProvider("SAML", "MetadataURL"), false},
		{"OIDC", identityProvider("OIDC", "client_secret"), true},
		{"no header", distribution(cty.SetValEmpty(cty.Object(map[string]cty.Type{"name": cty.String, "value": cty.String}))), false},
		{"header", distribution(cty.SetVal([]cty.Value{cty.ObjectVal(header)})), true},
		{"Splunk token", configured("aws_kinesis_firehose_delivery_stream", map[string]any{"splunk_configuration": []any{map[string]any{"hec_token": plantedSecret}}}), true},
		{"Splunk without token", configured("aws_kinesis_firehose_delivery_stream", map[string]any{"splunk_configuration": []any{map[string]any{"hec_endpoint": "https://example.com"}}}), false},
		{"pre-shared key", configured("aws_vpn_connection", map[string]any{"tunnel2_preshared_key": plantedSecret}), true},
		{"BGP key", configured("aws_dx_private_virtual_interface", map[string]any{"bgp_auth_key": plantedSecret}), true},
		{"API key", configured("aws_api_gateway_api_key", map[string]any{"value": plantedSecret}), true},
		{"client key", configured("aws_dms_endpoint", map[string]any{"kafka_settings": map[string]any{"ssl_client_key_password": plantedSecret}}), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := terraformutils.CheckCredentials(map[string][]terraformutils.Resource{"service": {tc.resource}}, nil)
			if !tc.refused {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.resource.InstanceState.ID) || strings.Contains(err.Error(), plantedSecret) {
				t.Fatalf("wanted refusal identifying %s without its value, got %v", tc.resource.InstanceState.ID, err)
			}
		})
	}
}

func TestIdentityProvidersWithClientSecretsAreNotImported(t *testing.T) {
	checkDiscoverySkip(t, "cognito_identity_provider", "us-east-1_abc:Google", func(t *testing.T, filter string) error {
		g := CognitoGenerator{AWSService: discoveryService(func(r *http.Request) (*http.Response, error) {
			if _, action, _ := strings.Cut(r.Header.Get("X-Amz-Target"), "."); action != "ListIdentityProviders" {
				t.Fatalf("unexpected call %s", action)
			}
			body := `{"Providers":[{"ProviderName":"Google","ProviderType":"Google"},{"ProviderName":"Corp","ProviderType":"SAML"}]}`
			return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}, nil
		})}
		if err := g.ParseFilters([]string{filter}); err != nil {
			t.Fatal(err)
		}
		cfg, err := g.generateConfig()
		if err != nil {
			t.Fatal(err)
		}
		svc := (*cognitoidentityproviderSDKReader)(cognitoidentityprovider.NewFromConfig(cfg))
		err = g.loadIdentityProviders(svc, []cognitoUserPoolRef{{id: "us-east-1_abc"}})
		if err == nil {
			assertResourceIDs(t, g.Resources, "aws_cognito_identity_provider us-east-1_abc:Corp")
		}
		return err
	})
}

// The ID of an AppSync API key is the key, so unlike other skips the message
// can only name the API.
func TestAppSyncKeysAreNotImportedOrLogged(t *testing.T) {
	for _, exact := range []bool{false, true} {
		t.Run(fmt.Sprintf("exact=%t", exact), func(t *testing.T) {
			output := captureDiscoveryLog(t)
			g := AppSyncGenerator{AWSService: discoveryService(func(*http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(
					`{"apiKeys":[{"id":"` + plantedSecret + `"},{"id":"other"}]}`))}, nil
			})}
			if exact {
				if err := g.ParseFilters([]string{"appsync_api_key='api1:" + plantedSecret + "'"}); err != nil {
					t.Fatal(err)
				}
			}
			cfg, err := g.generateConfig()
			if err != nil {
				t.Fatal(err)
			}
			err = g.addAPIKeys((*appsyncSDKReader)(appsync.NewFromConfig(cfg)), "api1")
			assertSecretUnreported(t, err)
			if len(g.Resources) != 0 {
				t.Fatalf("imported %d API keys", len(g.Resources))
			}
			if exact {
				if err == nil || !strings.Contains(err.Error(), "api1") {
					t.Fatalf("wanted refusal naming the API, got %v", err)
				}
			} else if err != nil || !strings.Contains(output.String(), "api1") {
				t.Fatalf("wanted a message naming the API, got %q, error %v", output, err)
			}
		})
	}
}

func TestDistributionsWithOriginHeadersAreNotImported(t *testing.T) {
	distribution := func(id, headers string) string {
		return fmt.Sprintf(`<DistributionSummary><Id>%s</Id><Status>Deployed</Status><Origins><Quantity>2</Quantity><Items>
			<Origin><Id>assets</Id><CustomHeaders><Quantity>0</Quantity></CustomHeaders></Origin>
			<Origin><Id>app</Id>%s</Origin></Items></Origins></DistributionSummary>`, id, headers)
	}
	header := `<CustomHeaders><Quantity>1</Quantity><Items><OriginCustomHeader><HeaderName>X-Origin-Verify</HeaderName>
		<HeaderValue>` + plantedSecret + `</HeaderValue></OriginCustomHeader></Items></CustomHeaders>`
	checkDiscoverySkip(t, "cloudfront_distribution", "EHEADER", func(t *testing.T, filter string) error {
		svc := cloudFrontTestReader(t, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/xml")
			if r.URL.Path != "/2020-05-31/distribution" {
				t.Errorf("unexpected CloudFront request: %s", r.URL)
			}
			fmt.Fprintf(w, `<DistributionList><Items>%s%s</Items><IsTruncated>false</IsTruncated></DistributionList>`,
				distribution("EHEADER", header), distribution("EPLAIN", ""))
		})
		var g CloudFrontGenerator
		if err := g.ParseFilters([]string{filter}); err != nil {
			t.Fatal(err)
		}
		err := g.loadResources(svc)
		assertSecretUnreported(t, err)
		if err == nil {
			assertResourceIDs(t, g.Resources, "aws_cloudfront_distribution EPLAIN")
		}
		return err
	})
}
