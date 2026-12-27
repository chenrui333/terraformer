// SPDX-License-Identifier: Apache-2.0

package cloudflare

import (
	"context"

	cf "github.com/chenrui333/terraformer/providers/cloudflare/internal/cloudflarev7"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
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

// PostConvertHook skips projects with encrypted variables. Cloudflare returns
// an empty value for them, and an update would store that as the value.
func (g *PagesGenerator) PostConvertHook() error {
	return g.SkipRefreshed(importreport.ReasonCredential, "cloudflare_pages_project", "Cloudflare does not return its encrypted variables, and an update would overwrite them", func(r *terraformutils.Resource) bool {
		configs, _ := r.Item["deployment_configs"].(map[string]any)
		for _, environment := range []string{"preview", "production"} {
			config, _ := configs[environment].(map[string]any)
			variables, _ := config["env_vars"].(map[string]any)
			for _, variable := range variables {
				if fields, _ := variable.(map[string]any); fields["type"] == "secret_text" {
					return true
				}
			}
		}
		return false
	})
}
