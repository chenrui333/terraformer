package aws

import (
	"context"

	"github.com/aws/aws-sdk-go-v2/service/swf"
	"github.com/aws/aws-sdk-go-v2/service/swf/types"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

type SWFGenerator struct {
	AWSService
}

func (g *SWFGenerator) InitResources() error {
	// SWF never deletes a domain, and the provider cannot read deprecated ones.
	// Look at them only to explain why a selected domain cannot be imported.
	regStatuses := []types.RegistrationStatus{types.RegistrationStatusRegistered}
	if g.selectsID("swf_domain") {
		regStatuses = append(regStatuses, types.RegistrationStatusDeprecated)
	}
	config, e := g.generateConfig()
	if e != nil {
		return e
	}
	svc := (*swfSDKReader)(swf.NewFromConfig(config))
	for _, status := range regStatuses {
		seen := awsPageTokens{}
		p := swf.NewListDomainsPaginator(svc, &swf.ListDomainsInput{RegistrationStatus: status})
		for p.HasMorePages() {
			page, err := p.NextPage(context.TODO())
			if err != nil {
				return err
			}
			if err := seen.check("ListDomains", page.NextPageToken, false); err != nil {
				return err
			}
			for _, domain := range page.DomainInfos {
				if status == types.RegistrationStatusDeprecated {
					if err := g.skipResource(importreport.ReasonDeleted, "swf_domain", *domain.Name, "it is deprecated"); err != nil {
						return err
					}
					continue
				}
				g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
					*domain.Name,
					*domain.Name,
					"aws_swf_domain",
					"aws",
					[]string{},
				))
			}
		}
	}
	return nil
}
