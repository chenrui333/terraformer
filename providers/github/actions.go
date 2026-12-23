// SPDX-License-Identifier: Apache-2.0

package github

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	githubAPI "github.com/google/go-github/v93/github"
)

const (
	actionsPermissions  = "actions_organization_permissions"
	workflowPermissions = "actions_organization_workflow_permissions"
	runnerGroup         = "actions_runner_group"
	environmentVariable = "actions_environment_variable"
)

// These endpoints return effective values even when the organization has
// never configured a policy. Require an explicit ownership decision by ID.
func (g *RepositorySettingsGenerator) loadActionsPermissions(ctx context.Context, client *githubAPI.Client) error {
	owner := g.Args["owner"].(string)
	policy, _, err := client.Actions.GetActionsPermissions(ctx, owner)
	if err != nil {
		return fmt.Errorf("read github actions permissions: %w", err)
	}
	if policy == nil || policy.EnabledRepositories == "" {
		return errors.New("github: missing actions repository policy")
	}
	g.add(owner, owner, actionsPermissions, owner)
	return nil
}

func (g *RepositorySettingsGenerator) loadWorkflowPermissions(ctx context.Context, client *githubAPI.Client) error {
	owner := g.Args["owner"].(string)
	policy, _, err := client.Actions.GetDefaultWorkflowPermissionsInOrganization(ctx, owner)
	if err != nil {
		return fmt.Errorf("read github workflow permissions: %w", err)
	}
	if policy == nil || policy.DefaultWorkflowPermissions == nil || policy.CanApprovePullRequestReviews == nil {
		return errors.New("github: incomplete workflow permissions")
	}
	g.add(owner, owner, workflowPermissions, owner)
	return nil
}

func (g *RepositorySettingsGenerator) loadRunnerGroups(ctx context.Context, client *githubAPI.Client) error {
	owner := g.Args["owner"].(string)
	add := func(group *githubAPI.RunnerGroup) error {
		if group == nil || group.GetID() <= 0 || group.Default == nil || group.Inherited == nil {
			return errors.New("github: cannot establish runner group ownership")
		}
		if !group.GetDefault() && !group.GetInherited() {
			id := strconv.FormatInt(group.GetID(), 10)
			g.add(id, id, runnerGroup, id)
		}
		return nil
	}
	if ids := g.selectInventory(runnerGroup)[runnerGroup]; ids != nil {
		for _, id := range ids {
			number, err := strconv.ParseInt(id, 10, 64)
			if err != nil || number <= 0 || strconv.FormatInt(number, 10) != id {
				return errors.New("github: expected a numeric runner group ID")
			}
			group, _, err := client.Actions.GetOrganizationRunnerGroup(ctx, owner, number)
			if err != nil {
				return fmt.Errorf("read github runner group: %w", err)
			}
			if group.GetID() != number {
				return errors.New("github: runner group ID mismatch")
			}
			if err := add(group); err != nil {
				return err
			}
		}
		return nil
	}
	return eachPage("runner groups for "+owner, func(page githubAPI.ListOptions) (*githubAPI.Response, error) {
		groups, resp, err := client.Actions.ListOrganizationRunnerGroups(ctx, owner, &githubAPI.ListOrgRunnerGroupOptions{ListOptions: page})
		if err != nil {
			return resp, err
		}
		for _, group := range groups.RunnerGroups {
			if err := add(group); err != nil {
				return resp, err
			}
		}
		return resp, nil
	})
}

func (g *RepositorySettingsGenerator) loadEnvironmentVariables(ctx context.Context, client *githubAPI.Client, repo *githubAPI.Repository, selected inventorySelection) error {
	owner, name := g.Args["owner"].(string), repo.GetName()
	return eachPage("environments for "+name, func(page githubAPI.ListOptions) (*githubAPI.Response, error) {
		list, resp, err := client.Repositories.ListEnvironments(ctx, owner, name, &githubAPI.EnvironmentListOptions{ListOptions: page})
		if err != nil {
			return resp, err
		}
		for _, env := range list.Environments {
			environment := env.GetName()
			escaped := strings.ReplaceAll(environment, ":", "??")
			prefix := name + ":" + escaped + ":"
			if ids := selected[environmentVariable]; ids != nil && !slices.ContainsFunc(ids, func(id string) bool { return strings.HasPrefix(id, prefix) }) {
				continue
			}
			if strings.ReplaceAll(escaped, "??", ":") != environment || environment == "." || environment == ".." || environment == "" {
				return resp, errors.New("github: environment name cannot round-trip through the variable importer")
			}
			err := eachPage("environment variables for "+name, func(page githubAPI.ListOptions) (*githubAPI.Response, error) {
				variables, resp, err := client.Actions.ListEnvVariables(ctx, owner, name, environment, &page)
				if err != nil {
					return resp, err
				}
				for _, variable := range variables.Variables {
					if id := prefix + variable.Name; selected.includes(environmentVariable, id) {
						g.add(id, id, environmentVariable, id)
					}
				}
				return resp, nil
			})
			if err != nil {
				return resp, err
			}
		}
		return resp, nil
	})
}
