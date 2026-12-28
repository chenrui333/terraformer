// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"fmt"
	"log"
	"strings"

	"github.com/aws/aws-sdk-go-v2/service/acm"
	acmtypes "github.com/aws/aws-sdk-go-v2/service/acm/types"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

var acmAllowEmptyValues = []string{}

var acmAdditionalFields = map[string]interface{}{}

type ACMGenerator struct {
	AWSService
}

func (g *ACMGenerator) createCertificatesResources(svc *acmSDKReader) ([]terraformutils.Resource, error) {
	var resources []terraformutils.Resource
	seen := awsPageTokens{}
	// ACM omits certificates with other key types unless they are requested.
	p := acm.NewListCertificatesPaginator(svc, &acm.ListCertificatesInput{
		Includes: &acmtypes.Filters{KeyTypes: acmtypes.KeyAlgorithm("").Values()},
	})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return nil, fmt.Errorf("list ACM certificates: %w", err)
		}
		if err := seen.check("ListCertificates", page.NextToken, false); err != nil {
			return nil, err
		}
		for _, cert := range page.CertificateSummaryList {
			if cert.Type == acmtypes.CertificateTypeImported {
				log.Printf("skipping ACM certificate %s: an imported private key cannot be read back", StringValue(cert.CertificateArn))
				g.CountSkipped(importreport.ReasonCredential, "aws_acm_certificate", StringValue(cert.CertificateArn))
				continue
			}
			g.countUnready(cert.ManagedBy != "" || acmCertificateStatusImportable(cert.Status), "aws_acm_certificate", StringValue(cert.CertificateArn), awsStateReason(string(cert.Status)))
			resource, ok := newACMCertificateResource(cert)
			if !ok {
				continue
			}
			resources = append(resources, resource)
		}
	}
	return resources, nil
}

func newACMCertificateResource(cert acmtypes.CertificateSummary) (terraformutils.Resource, bool) {
	certArn := StringValue(cert.CertificateArn)
	domainName := strings.TrimSuffix(StringValue(cert.DomainName), ".")
	// Another service owns the lifecycle of a certificate that it manages.
	if certArn == "" || domainName == "" || cert.ManagedBy != "" || !acmCertificateStatusImportable(cert.Status) {
		return terraformutils.Resource{}, false
	}
	certID := extractCertificateUUID(certArn)
	return terraformutils.NewResource(
		certArn,
		certID+"_"+domainName,
		"aws_acm_certificate",
		"aws",
		map[string]string{
			"domain_name": domainName,
		},
		acmAllowEmptyValues,
		acmAdditionalFields,
	), true
}

func acmCertificateStatusImportable(status acmtypes.CertificateStatus) bool {
	return status != acmtypes.CertificateStatusValidationTimedOut
}

// Generate TerraformResources from AWS API,
// create terraform resource for each certificates
func (g *ACMGenerator) InitResources() error {
	config, e := g.generateConfig()
	if e != nil {
		return e
	}
	svc := (*acmSDKReader)(acm.NewFromConfig(config))

	resources, err := g.createCertificatesResources(svc)
	if err != nil {
		return err
	}
	g.Resources = resources
	return nil
}

func (g *ACMGenerator) PostConvertHook() error {
	for _, resource := range g.Resources {
		// Certificates from a private authority are not validated. The provider
		// reports NONE but rejects that value in configuration.
		if resource.Item["validation_method"] == "NONE" {
			delete(resource.Item, "validation_method")
		}
	}
	return nil
}

// extractCertificateUUID extracts UUID from ARN
func extractCertificateUUID(arn string) string {
	if i := strings.Index(arn, "/"); i != -1 {
		return arn[i+1:]
	}
	return arn
}
