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
		r.InstanceState = tfcompat.NewInstanceStateShimmedFromValue(cty.ObjectVal(attrs), 0)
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
	header := map[string]cty.Value{"name": cty.StringVal("X-Origin-Verify"), "value": cty.StringVal(plantedSecret)}
	for _, tc := range []struct {
		name     string
		resource terraformutils.Resource
		refused  bool
	}{
		{"String", parameter("String"), false},
		{"StringList", parameter("StringList"), false},
		{"SecureString", parameter("SecureString"), true},
		{"no header", distribution(cty.SetValEmpty(cty.Object(map[string]cty.Type{"name": cty.String, "value": cty.String}))), false},
		{"header", distribution(cty.SetVal([]cty.Value{cty.ObjectVal(header)})), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := (&AWSProvider{}).ValidateImportPlan(map[string][]terraformutils.Resource{"service": {tc.resource}})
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
