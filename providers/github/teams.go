// SPDX-License-Identifier: Apache-2.0

package github

import (
	"context"
	"fmt"
	"strconv"

	"github.com/chenrui333/terraformer/terraformutils"

	githubAPI "github.com/google/go-github/v93/github"
)

type TeamsGenerator struct {
	GithubService
}

func (g *TeamsGenerator) createTeamsResources(ctx context.Context, teams []*githubAPI.Team, client *githubAPI.Client) ([]terraformutils.Resource, error) {
	resources := []terraformutils.Resource{}
	selected := g.selectInventory("team", "team_membership", "team_repository")
	for _, team := range teams {
		if team.GetID() <= 0 || team.GetSlug() == "" || !g.matchesOrg(team.GetOrganization()) {
			return nil, fmt.Errorf("github: invalid or out-of-scope team")
		}
		id := strconv.FormatInt(team.GetID(), 10)
		if selected.includes("team", id) {
			resource := terraformutils.NewSimpleResource(id, team.GetName(), "github_team", "github", nil)
			resource.SlowQueryRequired = true
			resources = append(resources, resource)
		}
		if selected.needsParent("team_membership", id) {
			members, err := g.createTeamMembersResources(ctx, team, client)
			if err != nil {
				return nil, err
			}
			resources = append(resources, members...)
		}
		if selected.needsParent("team_repository", id) {
			repos, err := g.createTeamRepositoriesResources(ctx, team, client)
			if err != nil {
				return nil, err
			}
			resources = append(resources, repos...)
		}
	}
	return resources, nil
}

func (g *TeamsGenerator) createTeamMembersResources(ctx context.Context, team *githubAPI.Team, client *githubAPI.Client) ([]terraformutils.Resource, error) {
	resources := []terraformutils.Resource{}
	opt := &githubAPI.TeamListTeamMembersOptions{
		ListOptions: githubAPI.ListOptions{PerPage: 100},
	}
	for {
		members, resp, err := client.Teams.ListTeamMembersBySlug(ctx, g.Args["owner"].(string), team.GetSlug(), opt)
		if err != nil {
			return nil, fmt.Errorf("list github team members for %s: %w", team.GetSlug(), err)
		}
		for _, member := range members {
			resources = append(resources, terraformutils.NewSimpleResource(
				strconv.FormatInt(team.GetID(), 10)+":"+member.GetLogin(),
				team.GetName()+"_"+member.GetLogin(),
				"github_team_membership",
				"github",
				[]string{},
			))
		}
		if resp.NextPage == 0 {
			break
		}
		opt.Page = resp.NextPage
	}
	return resources, nil
}

func (g *TeamsGenerator) createTeamRepositoriesResources(ctx context.Context, team *githubAPI.Team, client *githubAPI.Client) ([]terraformutils.Resource, error) {
	resources := []terraformutils.Resource{}
	opt := &githubAPI.ListOptions{PerPage: 100}
	for {
		repos, resp, err := client.Teams.ListTeamReposBySlug(ctx, g.Args["owner"].(string), team.GetSlug(), opt)
		if err != nil {
			return nil, fmt.Errorf("list github team repositories for %s: %w", team.GetSlug(), err)
		}
		for _, repo := range repos {
			// Team grants can point outside the organization. The provider
			// reconstructs the owner from its configuration, not the ID.
			if !g.ownsRepository(repo) {
				continue
			}
			resources = append(resources, terraformutils.NewSimpleResource(
				strconv.FormatInt(team.GetID(), 10)+":"+repo.GetName(),
				team.GetName()+"_"+repo.GetName(),
				"github_team_repository",
				"github",
				[]string{},
			))
		}
		if resp.NextPage == 0 {
			break
		}
		opt.Page = resp.NextPage
	}
	return resources, nil
}

// InitResources generates TerraformResources from Github API,
func (g *TeamsGenerator) InitResources() error {
	ctx := context.Background()
	client, err := g.createClient()
	if err != nil {
		return err
	}

	selected := g.selectInventory("team", "team_membership", "team_repository")
	if ids := selected.parents("team"); ids != nil {
		orgID, _ := g.Args["org_id"].(int64)
		for _, id := range ids {
			n, err := strconv.ParseInt(id, 10, 64)
			if err != nil || n <= 0 || orgID <= 0 {
				return fmt.Errorf("github: expected numeric team ID and verified organization")
			}
			team, _, err := client.Teams.GetTeamByID(ctx, orgID, n)
			if err != nil {
				return fmt.Errorf("get github team: %w", err)
			}
			if team.GetID() != n {
				return fmt.Errorf("github: team does not match requested ID")
			}
			resources, err := g.createTeamsResources(ctx, []*githubAPI.Team{team}, client)
			if err != nil {
				return err
			}
			g.Resources = append(g.Resources, resources...)
		}
		return nil
	}
	opt := &githubAPI.ListOptions{PerPage: 100}

	for {
		teams, resp, err := client.Teams.ListTeams(ctx, g.Args["owner"].(string), opt)
		if err != nil {
			return fmt.Errorf("list github teams for %s: %w", g.Args["owner"].(string), err)
		}

		resources, err := g.createTeamsResources(ctx, teams, client)
		if err != nil {
			return err
		}
		g.Resources = append(g.Resources, resources...)

		if resp.NextPage == 0 {
			break
		}
		opt.Page = resp.NextPage
	}

	return nil
}

// PostConvertHook for connect between team and members
func (g *TeamsGenerator) PostConvertHook() error {
	for _, team := range g.Resources {
		if team.InstanceInfo.Type != "github_team" {
			continue
		}
		for i, member := range g.Resources {
			if member.InstanceInfo.Type != "github_team_membership" {
				continue
			}
			if member.InstanceState.Attributes["team_id"] == team.InstanceState.Attributes["id"] {
				g.Resources[i].Item["team_id"] = "${github_team." + team.ResourceName + ".id}"
			}
		}
		for i, repo := range g.Resources {
			if repo.InstanceInfo.Type != "github_team_repository" {
				continue
			}
			if repo.InstanceState.Attributes["team_id"] == team.InstanceState.Attributes["id"] {
				g.Resources[i].Item["team_id"] = "${github_team." + team.ResourceName + ".id}"
			}
		}
	}
	return nil
}
