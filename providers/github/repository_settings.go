// SPDX-License-Identifier: Apache-2.0

package github

import (
	"context"
	"errors"
	"fmt"
	"log"
	"maps"
	"net/http"
	"strconv"
	"strings"

	"github.com/chenrui333/terraformer/internal/lazyregexp"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat"
	githubAPI "github.com/google/go-github/v94/github"
)

const (
	organizationRuleset  = "organization_ruleset"
	organizationVariable = "actions_organization_variable"
)

// TfSanitize encodes punctuation as -HEX-. Escape a literal introduction first
// so e.g. release/next and release-002F-next get different addresses.
var escapePrefix = lazyregexp.New(`-([0-9A-F]{4})`)

// RepositorySettingsGenerator imports one family of settings that GitHub
// stores beside repositories, plus its organization-wide counterpart.
type RepositorySettingsGenerator struct {
	GithubService
	types []string
}

type repositorySettingsLoader func(context.Context, *githubAPI.Client, *githubAPI.Repository, inventorySelection) error

func (g *RepositorySettingsGenerator) loaders() map[string]repositorySettingsLoader {
	return map[string]repositorySettingsLoader{
		"repository_ruleset":     g.loadRepositoryRulesets,
		"repository_environment": g.loadEnvironments,
		"actions_variable":       g.loadRepositoryVariables,
		environmentVariable:      g.loadEnvironmentVariables,
		"issue_label":            g.loadLabels,
	}
}

func (g *RepositorySettingsGenerator) InitResources() error {
	ctx := context.Background()
	client, err := g.createClient()
	if err != nil {
		return err
	}
	selected := g.selectInventory(g.types...)
	children := maps.Clone(selected)
	for name, load := range map[string]func(context.Context, *githubAPI.Client) error{
		organizationRuleset:  g.loadOrganizationRulesets,
		organizationVariable: g.loadOrganizationVariables,
		actionsPermissions:   g.loadActionsPermissions,
		workflowPermissions:  g.loadWorkflowPermissions,
		runnerGroup:          g.loadRunnerGroups,
	} {
		if ids, ok := selected[name]; ok {
			delete(children, name)
			if name == actionsPermissions || name == workflowPermissions {
				owner := g.Args["owner"].(string)
				if ids == nil {
					log.Printf("[WARN] github: skipping %s; use --filter=%s=<owner> to import the effective policy", name, name)
					g.CountUnread(importreport.ReasonOperatorInput, "github_"+name)
					continue
				}
				if !selected.includes(name, owner) {
					// One filter can target another owner in the same command.
					for _, id := range ids {
						if strings.EqualFold(id, owner) {
							return fmt.Errorf("github: %s filter must match --owner exactly, including case", name)
						}
					}
					log.Printf("[WARN] github: skipping %s; filter does not select this owner", name)
					continue
				}
			}
			if err := load(ctx, client); err != nil {
				return err
			}
		}
	}
	if len(children) == 0 {
		return nil
	}
	return g.eachRepository(ctx, client, children.parents(""), func(repo *githubAPI.Repository) error {
		for name, load := range g.loaders() {
			wanted := children.needsParent(name, repo.GetName())
			if name == "repository_environment" {
				wanted = wanted || children.needsParent("repository_environment_deployment_policy", repo.GetName())
			}
			if !wanted {
				continue
			}
			if err := load(ctx, client, repo, children); err != nil {
				return err
			}
		}
		return nil
	})
}

func (g *RepositorySettingsGenerator) eachRepository(ctx context.Context, client *githubAPI.Client, names []string, visit func(*githubAPI.Repository) error) error {
	owner := g.Args["owner"].(string)
	check := func(repo *githubAPI.Repository) error {
		if !g.ownsRepository(repo) {
			return errors.New("github: repository does not belong to the requested organization")
		}
		return visit(repo)
	}
	if names != nil {
		for _, name := range names {
			if name == "." || name == ".." || strings.ContainsAny(name, `/\?#%`) {
				return errors.New("github: expected a repository name, not a path")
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
				return errors.New("github: repository does not match requested name")
			}
			if err := check(repo); err != nil {
				return err
			}
		}
		return nil
	}
	return eachPage("repositories for "+owner, func(page githubAPI.ListOptions) (*githubAPI.Response, error) {
		repos, resp, err := client.Repositories.ListByOrg(ctx, owner, &githubAPI.RepositoryListByOrgOptions{ListOptions: page})
		if err != nil {
			return resp, err
		}
		for _, repo := range repos {
			if err := check(repo); err != nil {
				return resp, err
			}
		}
		return resp, nil
	})
}

func eachPage(what string, list func(githubAPI.ListOptions) (*githubAPI.Response, error)) error {
	page := githubAPI.ListOptions{PerPage: 100}
	for {
		resp, err := list(page)
		if err != nil {
			return fmt.Errorf("list github %s: %w", what, err)
		}
		if resp.NextPage == 0 {
			return nil
		}
		if resp.NextPage <= page.Page {
			return fmt.Errorf("list github %s: repeated page", what)
		}
		page.Page = resp.NextPage
	}
}

func (g *RepositorySettingsGenerator) add(id, name, typ, importID string) {
	var allowEmpty []string
	if strings.HasSuffix(typ, "variable") {
		allowEmpty = []string{"^value$"} // required, and may be empty
	} else if typ == actionsPermissions {
		allowEmpty = []string{`^allowed_actions_config\.0\.github_owned_allowed$`}
	}
	resource := terraformutils.NewSimpleResource(id, escapePrefix.ReplaceAllString(name, "-002D-$1"), "github_"+typ, "github", allowEmpty)
	// These importers resolve the parent repository and seed every key that
	// the following read needs.
	resource.InstanceState.Meta = map[string]any{tfcompat.MetaKeyImportBeforeRead: true, "import_id": importID}
	// Only a cache validator, never configuration.
	resource.IgnoreKeys = []string{"^etag$"}
	g.Resources = append(g.Resources, resource)
}

func (g *RepositorySettingsGenerator) loadOrganizationRulesets(ctx context.Context, client *githubAPI.Client) error {
	owner := g.Args["owner"].(string)
	return eachPage("rulesets for "+owner, func(page githubAPI.ListOptions) (*githubAPI.Response, error) {
		rulesets, resp, err := client.Organizations.ListAllRepositoryRulesets(ctx, owner, &page)
		if missingPlanFeature(err) {
			log.Printf("github: skipping rulesets for %s: not available on the organization's plan", owner)
			g.CountUnread(importreport.ReasonUnavailable, "github_"+organizationRuleset)
			return &githubAPI.Response{}, nil
		}
		if err != nil {
			return resp, err
		}
		for _, ruleset := range rulesets {
			// An enterprise can also apply its own rulesets to the organization.
			if source := ruleset.SourceType; source != nil && *source != githubAPI.RulesetSourceTypeOrganization {
				g.CountSkipped(importreport.ReasonOwnership, "github_"+organizationRuleset, strconv.FormatInt(ruleset.GetID(), 10))
				continue
			}
			g.addRuleset(ruleset, "", organizationRuleset)
		}
		return resp, nil
	})
}

func (g *RepositorySettingsGenerator) loadRepositoryRulesets(ctx context.Context, client *githubAPI.Client, repo *githubAPI.Repository, _ inventorySelection) error {
	return eachPage("rulesets for "+repo.GetName(), func(page githubAPI.ListOptions) (*githubAPI.Response, error) {
		opts := &githubAPI.RepositoryListRulesetsOptions{IncludesParents: new(false), ListOptions: page}
		rulesets, resp, err := client.Repositories.GetAllRulesets(ctx, g.Args["owner"].(string), repo.GetName(), opts)
		if missingPlanFeature(err) {
			log.Printf("github: skipping rulesets for %s: not available on the organization's plan", repo.GetName())
			g.CountUnread(importreport.ReasonUnavailable, "github_repository_ruleset")
			return &githubAPI.Response{}, nil
		}
		if err != nil {
			return resp, err
		}
		for _, ruleset := range rulesets {
			if source := ruleset.SourceType; source != nil && *source != githubAPI.RulesetSourceTypeRepository {
				continue
			}
			g.addRuleset(ruleset, repo.GetName()+":", "repository_ruleset")
		}
		return resp, nil
	})
}

func (g *RepositorySettingsGenerator) addRuleset(ruleset *githubAPI.RepositoryRuleset, prefix, typ string) {
	id := strconv.FormatInt(ruleset.GetID(), 10)
	if target := ruleset.Target; target != nil {
		switch *target {
		case githubAPI.RulesetTargetBranch, githubAPI.RulesetTargetTag, githubAPI.RulesetTargetPush:
		default:
			log.Printf("github: skipping ruleset %s: the provider does not support its %s target", id, *target)
			g.CountSkipped(importreport.ReasonUnsupported, "github_"+typ, prefix+id)
			return
		}
	}
	g.add(id, prefix+id, typ, prefix+id)
}

// Organizations and private repositories on a plan without rulesets reject the
// request itself. No ruleset can be in force there, so this is not a permission
// failure.
func missingPlanFeature(err error) bool {
	var response *githubAPI.ErrorResponse
	return errors.As(err, &response) && response.Response != nil && response.Response.StatusCode == http.StatusForbidden &&
		strings.HasPrefix(response.Message, "Upgrade to ")
}

func (g *RepositorySettingsGenerator) loadEnvironments(ctx context.Context, client *githubAPI.Client, repo *githubAPI.Repository, selected inventorySelection) error {
	return eachPage("environments for "+repo.GetName(), func(page githubAPI.ListOptions) (*githubAPI.Response, error) {
		list, resp, err := client.Repositories.ListEnvironments(ctx, g.Args["owner"].(string), repo.GetName(), &githubAPI.EnvironmentListOptions{ListOptions: page})
		if err != nil {
			return resp, err
		}
		for _, environment := range list.Environments {
			// The provider escapes its own ID separator in environment names.
			id := repo.GetName() + ":" + strings.ReplaceAll(environment.GetName(), ":", "??")
			if selected.includes("repository_environment", id) {
				g.add(id, id, "repository_environment", id)
			}
			if !environment.GetDeploymentBranchPolicy().GetCustomBranchPolicies() || !selected.needsParent("repository_environment_deployment_policy", repo.GetName()) {
				continue
			}
			if err := g.loadDeploymentPolicies(ctx, client, repo.GetName(), environment.GetName(), id, selected); err != nil {
				return resp, err
			}
		}
		return resp, nil
	})
}

func (g *RepositorySettingsGenerator) loadDeploymentPolicies(ctx context.Context, client *githubAPI.Client, repo, environment, parent string, selected inventorySelection) error {
	const typ = "repository_environment_deployment_policy"
	return eachPage("deployment policies for "+repo, func(page githubAPI.ListOptions) (*githubAPI.Response, error) {
		list, resp, err := client.Repositories.ListDeploymentBranchPolicies(ctx, g.Args["owner"].(string), repo, environment, &page)
		if err != nil {
			return resp, err
		}
		for _, policy := range list.BranchPolicies {
			id := parent + ":" + strconv.FormatInt(policy.GetID(), 10)
			if selected.includes(typ, id) {
				g.add(id, id, typ, id)
			}
		}
		return resp, nil
	})
}

func (g *RepositorySettingsGenerator) loadOrganizationVariables(ctx context.Context, client *githubAPI.Client) error {
	owner := g.Args["owner"].(string)
	return eachPage("actions variables for "+owner, func(page githubAPI.ListOptions) (*githubAPI.Response, error) {
		list, resp, err := client.Actions.ListOrgVariables(ctx, owner, &page)
		if err != nil {
			return resp, err
		}
		for _, variable := range list.Variables {
			g.add(variable.Name, variable.Name, organizationVariable, variable.Name)
		}
		return resp, nil
	})
}

func (g *RepositorySettingsGenerator) loadRepositoryVariables(ctx context.Context, client *githubAPI.Client, repo *githubAPI.Repository, selected inventorySelection) error {
	return eachPage("actions variables for "+repo.GetName(), func(page githubAPI.ListOptions) (*githubAPI.Response, error) {
		list, resp, err := client.Actions.ListRepoVariables(ctx, g.Args["owner"].(string), repo.GetName(), &page)
		if err != nil {
			return resp, err
		}
		for _, variable := range list.Variables {
			if id := repo.GetName() + ":" + variable.Name; selected.includes("actions_variable", id) {
				g.add(id, id, "actions_variable", id)
			}
		}
		return resp, nil
	})
}

func (g *RepositorySettingsGenerator) loadLabels(ctx context.Context, client *githubAPI.Client, repo *githubAPI.Repository, selected inventorySelection) error {
	return eachPage("labels for "+repo.GetName(), func(page githubAPI.ListOptions) (*githubAPI.Response, error) {
		labels, resp, err := client.Issues.ListLabels(ctx, g.Args["owner"].(string), repo.GetName(), &page)
		if err != nil {
			return resp, err
		}
		for _, label := range labels {
			id := repo.GetName() + ":" + label.Name
			// GitHub creates its default labels with every repository.
			if selected.includes("issue_label", id) && (!label.Default || selected["issue_label"] != nil) {
				g.add(id, id, "issue_label", id)
			}
		}
		return resp, nil
	})
}

// PostConvertHook keeps empty ref lists, which the ruleset schema requires.
func (g *RepositorySettingsGenerator) PostConvertHook() error {
	terraformutils.EscapeResourceLiterals(g.Resources)
	for i := range g.Resources {
		r := &g.Resources[i]
		// With no enabled repositories the provider reads no configuration
		// block but requires one on update. Inventing a block causes drift.
		if r.InstanceInfo.Type == "github_actions_organization_permissions" && r.InstanceState.Attributes["enabled_repositories"] == "selected" {
			config := blocks(r.Item["enabled_repositories_config"])
			if len(config) != 1 || config[0]["repository_ids"] == nil {
				return errors.New("github: cannot import selected Actions permissions without enabled repositories")
			}
		}
		// The pinned provider can treat a denied runner group GET like a
		// cache hit. Never publish an incomplete or inherited group.
		if r.InstanceInfo.Type == "github_actions_runner_group" {
			attrs := r.InstanceState.Attributes
			if attrs["name"] == "" || attrs["visibility"] == "" || attrs["default"] == "true" || attrs["inherited"] == "true" {
				return errors.New("github: cannot verify refreshed runner group")
			}
		}
		if !strings.HasSuffix(r.InstanceInfo.Type, "_ruleset") {
			continue
		}
		for _, conditions := range blocks(r.Item["conditions"]) {
			for _, key := range []string{"ref_name", "repository_name"} {
				for _, names := range blocks(conditions[key]) {
					for _, list := range []string{"include", "exclude"} {
						if names[list] == nil {
							names[list] = []any{}
						}
					}
				}
			}
		}
	}
	return nil
}

func blocks(value any) []map[string]any {
	list, _ := value.([]any)
	var result []map[string]any
	for _, elem := range list {
		if block, ok := elem.(map[string]any); ok {
			result = append(result, block)
		}
	}
	return result
}
