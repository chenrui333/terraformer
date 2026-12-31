// SPDX-License-Identifier: Apache-2.0

package github

type OrganizationGenerator struct {
	GithubService
}

// Generate TerraformResources from Github API
func (g *OrganizationGenerator) InitResources() error {
	ctx := g.context()
	client, err := g.createClient()
	if err != nil {
		return err
	}

	owner := g.Args["owner"].(string)
	membershipResources, err := createMembershipsResources(ctx, client, owner)
	if err != nil {
		return err
	}
	g.Resources = append(g.Resources, membershipResources...)
	blockResources, err := createOrganizationBlocksResources(ctx, client, owner)
	if err != nil {
		return err
	}
	g.Resources = append(g.Resources, blockResources...)

	return nil
}
