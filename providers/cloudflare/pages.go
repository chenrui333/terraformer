// SPDX-License-Identifier: Apache-2.0

package cloudflare

import (
	"context"

	cf "github.com/chenrui333/terraformer/providers/cloudflare/internal/cloudflarev7"
	"github.com/chenrui333/terraformer/terraformutils"
)

type PagesGenerator struct {
	CloudflareService
}

func (g *PagesGenerator) InitResources() error {
	ctx := context.Background()
	api, err := g.initializeAPI()
	if err != nil {
		return err
	}
	account, err := g.accountResourceContainer()
	if err != nil {
		return err
	}
	accountID := account.Identifier

	projects, _, err := api.ListPagesProjects(ctx, account, cf.ListPagesProjectsParams{})
	if err != nil {
		return err
	}
	for _, project := range projects {
		projectResource := terraformutils.NewResource(
			project.Name,
			cloudflareResourceName(accountID, project.Name),
			"cloudflare_pages_project",
			"cloudflare",
			map[string]string{"account_id": accountID, "name": project.Name},
			[]string{},
			map[string]interface{}{},
		)
		setCloudflareImportID(&projectResource, accountID+"/"+project.Name)
		g.Resources = append(g.Resources, projectResource)

		domains, err := api.ListPagesDomains(ctx, account, project.Name)
		if err != nil {
			return err
		}
		for _, domain := range domains {
			domainResource := terraformutils.NewResource(
				domain.Name,
				cloudflareResourceName(accountID, project.Name, domain.Name),
				"cloudflare_pages_domain",
				"cloudflare",
				map[string]string{"account_id": accountID, "project_name": project.Name, "name": domain.Name},
				[]string{},
				map[string]interface{}{},
			)
			setCloudflareImportID(&domainResource, accountID+"/"+project.Name+"/"+domain.Name)
			g.Resources = append(g.Resources, domainResource)
		}
	}
	return nil
}
