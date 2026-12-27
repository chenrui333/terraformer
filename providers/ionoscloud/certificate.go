package ionoscloud

import (
	"context"
	"log"

	"github.com/chenrui333/terraformer/providers/ionoscloud/helpers"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
	certificateManager "github.com/ionos-cloud/sdk-go-cert-manager"
)

type CertificateGenerator struct {
	Service
}

func (g *CertificateGenerator) InitResources() error {
	client := g.generateClient()
	certManagerAPIClient := client.CertificateManagerAPIClient
	resourceType := "ionoscloud_certificate"

	certificates, err := helpers.AllItems(g.unreadList, certManagerAPIClient.CertificateApi.CertificatesGet(context.TODO()), (*certificateManager.CertificateReadList).GetItems, (*certificateManager.CertificateReadList).GetLinks)
	if err != nil {
		return err
	}
	for _, certificate := range certificates {
		if certificate.Properties == nil || certificate.Properties.Name == nil {
			log.Printf("[WARNING] 'nil' values in the response for the certificate with ID %v, skipping this resource.", *certificate.Id)
			g.CountObjects(importreport.ReasonIncompleteDiscovery, "", 1)
			continue
		}
		g.Resources = append(g.Resources, terraformutils.NewResource(
			*certificate.Id,
			*certificate.Properties.Name+"-"+*certificate.Id,
			resourceType,
			helpers.Ionos,
			map[string]string{},
			[]string{},
			map[string]interface{}{}))
	}
	return nil
}
