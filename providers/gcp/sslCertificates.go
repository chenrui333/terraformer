// SPDX-License-Identifier: Apache-2.0

package gcp

import (
	"context"
	"fmt"
	"log"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
	"google.golang.org/api/compute/v1"
)

type SslCertificatesGenerator struct {
	GCPService
}

func (g SslCertificatesGenerator) createResources(ctx context.Context, list *compute.SslCertificatesListCall) ([]terraformutils.Resource, error) {
	var resources []terraformutils.Resource
	seen := pageTokens{}
	if err := list.Pages(ctx, func(page *compute.SslCertificateList) error {
		for _, certificate := range page.Items {
			// A self-managed certificate needs its private key, which Google never
			// returns. Importing it as managed would plan to replace it.
			if certificate.Type != "MANAGED" {
				log.Printf("sslCertificates: skipping %s: only Google-managed certificates can be imported", certificate.Name)
				g.CountSkipped(importreport.ReasonCredential, "google_compute_ssl_certificate", certificate.Name)
				continue
			}
			resources = append(resources, terraformutils.NewResource(certificate.Name, certificate.Name, "google_compute_managed_ssl_certificate", g.ProviderName,
				map[string]string{"name": certificate.Name, "project": g.GetArgs()["project"].(string)}, nil, nil))
		}
		return seen.next(page.NextPageToken)
	}); err != nil {
		return nil, fmt.Errorf("list sslCertificates: %w", err)
	}
	return resources, nil
}

func (g *SslCertificatesGenerator) InitResources() error {
	ctx := context.Background()
	client, err := newComputeService(ctx)
	if err != nil {
		return err
	}
	resources, err := g.createResources(ctx, client.SslCertificates.List(g.GetArgs()["project"].(string)))
	if err != nil {
		return err
	}
	g.Resources = resources
	return nil
}
