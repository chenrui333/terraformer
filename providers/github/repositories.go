// SPDX-License-Identifier: Apache-2.0

package github

import (
	"context"
	"fmt"
	"log"
	"strconv"
	"strings"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
	githubAPI "github.com/google/go-github/v93/github"
)

type RepositoriesGenerator struct {
	GithubService
}

// Generate TerraformResources from github API,
func (g *RepositoriesGenerator) InitResources() error {
	ctx := context.Background()
	client, err := g.createClient()
	if err != nil {
		return err
	}

	owner := g.Args["owner"].(string)
	loaders := []struct {
		name string
		load func(context.Context, *githubAPI.Client, *githubAPI.Repository) ([]terraformutils.Resource, error)
	}{
		{"repository_webhook", g.createRepositoryWebhookResources},
		{"branch_protection", g.createRepositoryBranchProtectionResources},
		{"repository_collaborator", g.createRepositoryCollaboratorResources},
		{"repository_deploy_key", g.createRepositoryDeployKeyResources},
	}
	selected := g.selectInventory("repository", "repository_webhook", "branch_protection", "repository_collaborator", "repository_deploy_key")
	load := func(repo *githubAPI.Repository) error {
		if !g.ownsRepository(repo) {
			return fmt.Errorf("github: repository does not belong to the requested organization")
		}
		name := repo.GetName()
		if selected.includes("repository", name) {
			resource := terraformutils.NewSimpleResource(name, name, "github_repository", "github", nil)
			resource.SlowQueryRequired = true
			g.Resources = append(g.Resources, resource)
		}
		for _, loader := range loaders {
			if !selected.needsParent(loader.name, name) {
				continue
			}
			children, err := loader.load(ctx, client, repo)
			if err != nil {
				return err
			}
			g.Resources = append(g.Resources, children...)
		}
		return nil
	}
	if names := selected.parents("repository"); names != nil {
		for _, name := range names {
			if name == "." || name == ".." || strings.ContainsAny(name, `/\?#%`) {
				return fmt.Errorf("github: expected a repository name, not a path")
			}
			repo, _, err := client.Repositories.Get(ctx, owner, name)
			if isNotFound(err) {
				// Filters apply to every --owner. GitHub also returns 404
				// when the token cannot see a private repository.
				log.Printf("[WARN] github: no visible repository %q in %s", name, owner)
				continue
			}
			if err != nil {
				return fmt.Errorf("get github repository for %s: %w", owner, err)
			}
			if repo.GetName() != name {
				return fmt.Errorf("github: repository does not match requested name")
			}
			if err := load(repo); err != nil {
				return err
			}
		}
		return nil
	}

	opt := &githubAPI.RepositoryListByOrgOptions{ListOptions: githubAPI.ListOptions{PerPage: 100}}
	for {
		repos, resp, err := client.Repositories.ListByOrg(ctx, owner, opt)
		if err != nil {
			return fmt.Errorf("list github repositories for %s: %w", owner, err)
		}
		for _, repo := range repos {
			if err := load(repo); err != nil {
				return err
			}
		}
		if resp.NextPage == 0 {
			return nil
		}
		opt.Page = resp.NextPage
	}
}

func (g *RepositoriesGenerator) createRepositoryWebhookResources(ctx context.Context, client *githubAPI.Client, repo *githubAPI.Repository) ([]terraformutils.Resource, error) {
	resources := []terraformutils.Resource{}
	opt := &githubAPI.ListOptions{PerPage: 100}
	for {
		hooks, resp, err := client.Repositories.ListHooks(ctx, g.GetArgs()["owner"].(string), repo.GetName(), opt)
		if err != nil {
			return nil, fmt.Errorf("list github repository webhooks for %s: %w", repo.GetName(), err)
		}
		for _, hook := range hooks {
			if !importableWebhook(repo.GetName(), hook) {
				g.CountSkipped(importreport.ReasonCredential, "github_repository_webhook", strconv.FormatInt(hook.GetID(), 10))
				continue
			}
			resources = append(resources, terraformutils.NewResource(
				strconv.FormatInt(hook.GetID(), 10),
				repo.GetName()+"_"+strconv.FormatInt(hook.GetID(), 10),
				"github_repository_webhook",
				"github",
				map[string]string{
					"repository": repo.GetName(),
				},
				[]string{},
				map[string]interface{}{},
			))
		}
		if resp.NextPage == 0 {
			break
		}
		opt.Page = resp.NextPage
	}
	return resources, nil
}

func (g *RepositoriesGenerator) createRepositoryCollaboratorResources(ctx context.Context, client *githubAPI.Client, repo *githubAPI.Repository) ([]terraformutils.Resource, error) {
	resources := []terraformutils.Resource{}
	opt := &githubAPI.ListCollaboratorsOptions{
		// The default also lists organization owners and access inherited
		// from teams or the organization's base permission.
		Affiliation: "direct",
		ListOptions: githubAPI.ListOptions{PerPage: 100},
	}
	for {
		collaborators, resp, err := client.Repositories.ListCollaborators(ctx, g.GetArgs()["owner"].(string), repo.GetName(), opt)
		if err != nil {
			return nil, fmt.Errorf("list github repository collaborators for %s: %w", repo.GetName(), err)
		}
		for _, collaborator := range collaborators {
			resources = append(resources, terraformutils.NewSimpleResource(
				repo.GetName()+":"+collaborator.GetLogin(),
				repo.GetName()+":"+collaborator.GetLogin(),
				"github_repository_collaborator",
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

func (g *RepositoriesGenerator) createRepositoryDeployKeyResources(ctx context.Context, client *githubAPI.Client, repo *githubAPI.Repository) ([]terraformutils.Resource, error) {
	resources := []terraformutils.Resource{}
	opt := &githubAPI.ListOptions{PerPage: 100}
	for {
		deployKeys, resp, err := client.Repositories.ListKeys(ctx, g.GetArgs()["owner"].(string), repo.GetName(), opt)
		if err != nil {
			return nil, fmt.Errorf("list github repository deploy keys for %s: %w", repo.GetName(), err)
		}
		for _, key := range deployKeys {
			resources = append(resources, terraformutils.NewSimpleResource(
				repo.GetName()+":"+strconv.FormatInt(key.GetID(), 10),
				repo.GetName()+":"+key.GetTitle(),
				"github_repository_deploy_key",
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

// PostConvertHook normalizes repository configuration and links child resources.
func (g *RepositoriesGenerator) PostConvertHook() error {
	for _, repo := range g.Resources {
		if repo.InstanceInfo.Type != "github_repository" {
			continue
		}
		// The provider reads both attributes but rejects configuring both.
		// Only visibility can represent internal repositories.
		if visibility, _ := repo.Item["visibility"].(string); visibility != "" {
			delete(repo.Item, "private")
		}
		for i, member := range g.Resources {
			if member.InstanceInfo.Type != "github_repository_webhook" {
				continue
			}
			if member.InstanceState.Attributes["repository"] == repo.InstanceState.Attributes["name"] {
				g.Resources[i].Item["repository"] = "${github_repository." + repo.ResourceName + ".name}"
			}
		}
		for i, branch := range g.Resources {
			if branch.InstanceInfo.Type != "github_branch_protection" {
				continue
			}
			if id := repo.InstanceState.Attributes["node_id"]; id != "" && branch.InstanceState.Attributes["repository_id"] == id {
				g.Resources[i].Item["repository_id"] = "${github_repository." + repo.ResourceName + ".node_id}"
			}
		}
		for i, collaborator := range g.Resources {
			if collaborator.InstanceInfo.Type != "github_repository_collaborator" {
				continue
			}
			if collaborator.InstanceState.Attributes["repository"] == repo.InstanceState.Attributes["name"] {
				g.Resources[i].Item["repository"] = "${github_repository." + repo.ResourceName + ".name}"
			}
		}
		for i, key := range g.Resources {
			if key.InstanceInfo.Type != "github_repository_deploy_key" {
				continue
			}
			if key.InstanceState.Attributes["repository"] == repo.InstanceState.Attributes["name"] {
				g.Resources[i].Item["repository"] = "${github_repository." + repo.ResourceName + ".name}"
			}
		}
	}
	return nil
}
