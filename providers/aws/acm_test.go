// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"slices"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/acm"
	acmtypes "github.com/aws/aws-sdk-go-v2/service/acm/types"
	"github.com/chenrui333/terraformer/terraformutils"
)

func TestACMCertificateStatusImportable(t *testing.T) {
	tests := []struct {
		name   string
		status acmtypes.CertificateStatus
		want   bool
	}{
		{name: "validation timed out", status: acmtypes.CertificateStatusValidationTimedOut},
		{name: "failed", status: acmtypes.CertificateStatusFailed, want: true},
		{name: "expired", status: acmtypes.CertificateStatusExpired, want: true},
		{name: "revoked", status: acmtypes.CertificateStatusRevoked, want: true},
		{name: "pending validation", status: acmtypes.CertificateStatusPendingValidation, want: true},
		{name: "issued", status: acmtypes.CertificateStatusIssued, want: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := acmCertificateStatusImportable(tt.status); got != tt.want {
				t.Fatalf("acmCertificateStatusImportable(%q) = %t, want %t", tt.status, got, tt.want)
			}
		})
	}
}

func TestNewACMCertificateResourceUsesSummaryStatus(t *testing.T) {
	resource, ok := newACMCertificateResource(acmtypes.CertificateSummary{
		CertificateArn: aws.String("arn:aws:acm:us-east-1:123456789012:certificate/cert-1"),
		DomainName:     aws.String("example.com."),
		Status:         acmtypes.CertificateStatusIssued,
	})
	if !ok {
		t.Fatal("newACMCertificateResource() ok = false, want true")
	}
	if got := resource.InstanceState.ID; got != "arn:aws:acm:us-east-1:123456789012:certificate/cert-1" {
		t.Fatalf("InstanceState.ID = %q, want certificate ARN", got)
	}
	if got := resource.ResourceName; got != "tfer--cert-1_example-002E-com" {
		t.Fatalf("ResourceName = %q, want tfer--cert-1_example-002E-com", got)
	}
	if got := resource.InstanceState.Attributes["domain_name"]; got != "example.com" {
		t.Fatalf("domain_name = %q, want example.com", got)
	}

	_, ok = newACMCertificateResource(acmtypes.CertificateSummary{
		CertificateArn: aws.String("arn:aws:acm:us-east-1:123456789012:certificate/cert-2"),
		DomainName:     aws.String("timed-out.example.com"),
		Status:         acmtypes.CertificateStatusValidationTimedOut,
	})
	if ok {
		t.Fatal("newACMCertificateResource() ok = true for VALIDATION_TIMED_OUT, want false")
	}
}

func TestACMDiscoveryRequestsEveryKeyTypeAndSkipsForeignKeys(t *testing.T) {
	config := awsJSONConfig(t, func(_ string, request map[string]any) (any, string) {
		includes, _ := request["Includes"].(map[string]any)
		if keyTypes, _ := includes["keyTypes"].([]any); !slices.Contains(keyTypes, any("EC_prime256v1")) {
			t.Errorf("Includes = %v", request["Includes"])
		}
		certificate := func(arn string, fields map[string]any) map[string]any {
			fields["CertificateArn"], fields["DomainName"], fields["Status"] = arn, "example.test", "ISSUED"
			return fields
		}
		return map[string]any{"CertificateSummaryList": []any{
			certificate("imported", map[string]any{"Type": "IMPORTED"}),
			certificate("cloudfront", map[string]any{"Type": "AMAZON_ISSUED", "ManagedBy": "CLOUDFRONT"}),
			certificate("owned", map[string]any{"Type": "AMAZON_ISSUED"}),
		}}, ""
	})
	resources, err := (&ACMGenerator{}).createCertificatesResources((*acmSDKReader)(acm.NewFromConfig(config)))
	if err != nil {
		t.Fatal(err)
	}
	if got := awsResourceIDs(resources, "aws_acm_certificate"); !slices.Equal(got, []string{"owned"}) {
		t.Fatalf("certificates = %v", got)
	}
}

func TestACMPrivateCertificateOmitsValidationMethod(t *testing.T) {
	g := &ACMGenerator{}
	r := terraformutils.NewSimpleResource("arn", "private", "aws_acm_certificate", "aws", nil)
	r.Item = map[string]any{"validation_method": "NONE"}
	g.Resources = []terraformutils.Resource{r}
	if err := g.PostConvertHook(); err != nil || len(g.Resources[0].Item) != 0 {
		t.Fatalf("Item = %v, error = %v", g.Resources[0].Item, err)
	}
}
