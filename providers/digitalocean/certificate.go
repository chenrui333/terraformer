// SPDX-License-Identifier: Apache-2.0

package digitalocean

import (
	"context"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
	"github.com/digitalocean/godo"
)

type CertificateGenerator struct {
	DigitalOceanService
}

func (g CertificateGenerator) listCertificates(ctx context.Context, client *godo.Client) ([]godo.Certificate, error) {
	list := []godo.Certificate{}

	// create options. initially, these will be blank
	opt := &godo.ListOptions{}
	for {
		certificates, resp, err := client.Certificates.List(ctx, opt)
		if err != nil {
			return nil, err
		}

		list = append(list, certificates...)

		// if we are at the last page, break out the for loop
		if resp.Links == nil || resp.Links.IsLastPage() {
			break
		}

		page, err := resp.Links.CurrentPage()
		if err != nil {
			return nil, err
		}

		// set the page we want for the next request
		opt.Page = page + 1
	}

	return list, nil
}

// createResources uses the name as ID, as the provider has done since 2.0.0.
// The UUID changes when a Let's Encrypt certificate is renewed. The provider
// takes the first certificate with the name, so a shared name identifies none.
func (g *CertificateGenerator) createResources(certificates []godo.Certificate) error {
	owners := make(map[string]int)
	for _, certificate := range certificates {
		owners[certificate.Name]++
	}
	for _, certificate := range certificates {
		if owners[certificate.Name] > 1 {
			if err := g.SkipResource(importreport.ReasonUnsupported, "digitalocean_certificate", certificate.Name,
				"the provider finds certificates by name, and several have this one"); err != nil {
				return err
			}
			continue
		}
		g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
			certificate.Name,
			certificate.Name,
			"digitalocean_certificate",
			"digitalocean",
			[]string{}))
	}
	return nil
}

func (g *CertificateGenerator) InitResources() error {
	certificates, err := g.listCertificates(context.TODO(), g.generateClient())
	if err != nil {
		return err
	}
	return g.createResources(certificates)
}
