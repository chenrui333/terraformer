// SPDX-License-Identifier: Apache-2.0

package gcp

import (
	"context"
	"fmt"

	"github.com/chenrui333/terraformer/terraformutils/importreport"
	"google.golang.org/api/compute/v1"
)

const regionSslCertificate = "compute_region_ssl_certificate"

type RegionSslCertificatesGenerator struct {
	GCPService
}

// skipCertificates reports each certificate and imports none.
// google_compute_region_ssl_certificate requires the private key, which Google
// never returns, and there is no resource for regional managed certificates.
func (g *RegionSslCertificatesGenerator) skipCertificates(ctx context.Context, list *compute.RegionSslCertificatesListCall) error {
	if err := list.Pages(ctx, func(page *compute.SslCertificateList) error {
		for _, certificate := range page.Items {
			name := certificate.Name
			if !g.selected(regionSslCertificate, name, "name", name) {
				continue
			}
			reason, detail := importreport.ReasonCredential, "Google does not return its private key"
			if certificate.Type == "MANAGED" {
				reason, detail = importreport.ReasonUnsupported, "the provider has no resource for Google-managed regional certificates"
			}
			if err := g.ineligible(reason, regionSslCertificate, name, detail, g.typed(regionSslCertificate, "id", "name")); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return fmt.Errorf("list regionSslCertificates: %w", err)
	}
	return nil
}

func (g *RegionSslCertificatesGenerator) InitResources() error {
	ctx := context.Background()
	client, err := compute.NewService(ctx)
	if err != nil {
		return err
	}
	args := g.GetArgs()
	return g.skipCertificates(ctx, client.RegionSslCertificates.List(args["project"].(string), args["region"].(compute.Region).Name))
}
