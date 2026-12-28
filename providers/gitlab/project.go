// SPDX-License-Identifier: Apache-2.0

package gitlab

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
)

type ProjectGenerator struct {
	GitLabService
}

// Generate TerraformResources from gitlab API,
func (g *ProjectGenerator) InitResources() error {
	ctx := context.Background()
	client, err := g.createClient()
	if err != nil {
		return err
	}

	group := g.Args["group"].(string)
	resources, err := createProjects(ctx, client, group, g.Args["subgroups"] == subgroupsInclude)
	if err != nil {
		return err
	}
	g.Resources = append(g.Resources, resources...)

	if g.Args["subgroups"] == subgroupsInclude {
		return nil // the list of projects contains those of subgroups
	}
	if g.foundRequested() {
		return nil // the filters exclude the projects of subgroups
	}
	subgroups, err := g.selectSubgroups(ctx, client, group, "gitlab_project")
	if err != nil {
		return err
	}
	for range subgroups {
		g.CountUnread(importreport.ReasonOperatorInput, "gitlab_project")
	}
	return nil
}

// foundRequested reports whether ID filters name only projects of the group.
func (g *ProjectGenerator) foundRequested() bool {
	return g.RequestedByID("gitlab_project") && !slices.ContainsFunc(g.Filter, func(filter terraformutils.ResourceFilter) bool {
		return filter.FieldPath == "id" && filter.IsApplicable("project") && slices.ContainsFunc(filter.AcceptableValues, func(id string) bool {
			return !slices.ContainsFunc(g.Resources, func(r terraformutils.Resource) bool { return r.InstanceState.ID == id })
		})
	})
}

func createProjects(ctx context.Context, client *gitlab.Client, group string, subgroups bool) ([]terraformutils.Resource, error) {
	resources := []terraformutils.Resource{}
	opt := &gitlab.ListGroupProjectsOptions{
		WithShared: new(false),
		ListOptions: gitlab.ListOptions{
			PerPage: 100,
		},
	}
	if subgroups {
		opt.IncludeSubGroups = &subgroups
	}

	for {
		projects, resp, err := client.Groups.ListGroupProjects(group, opt, gitlab.WithContext(ctx))
		if err != nil {
			return nil, fmt.Errorf("list gitlab projects for %s: %w", group, err)
		}

		for _, project := range projects {
			resource := terraformutils.NewSimpleResource(
				fmt.Sprintf("%d", project.ID),
				getProjectResourceName(project),
				"gitlab_project",
				"gitlab",
				[]string{},
			)

			// NOTE: mirror fields from API doesn't match with the ones from terraform provider
			resource.IgnoreKeys = []string{"mirror_trigger_builds", "only_mirror_protected_branches", "mirror", "mirror_overwrites_diverged_branches"}

			resource.SlowQueryRequired = true
			resources = append(resources, resource)
			branchProtectionResources, err := createBranchProtections(ctx, client, project)
			if err != nil {
				return nil, err
			}
			resources = append(resources, branchProtectionResources...)
			tagProtectionResources, err := createTagProtections(ctx, client, project)
			if err != nil {
				return nil, err
			}
			resources = append(resources, tagProtectionResources...)
			membershipResources, err := createProjectMembership(ctx, client, project)
			if err != nil {
				return nil, err
			}
			resources = append(resources, membershipResources...)
		}

		if resp.NextPage == 0 {
			break
		}
		opt.Page = resp.NextPage
	}
	return resources, nil
}

func createBranchProtections(ctx context.Context, client *gitlab.Client, project *gitlab.Project) ([]terraformutils.Resource, error) {
	resources := []terraformutils.Resource{}
	opt := &gitlab.ListProtectedBranchesOptions{ListOptions: gitlab.ListOptions{PerPage: 100}}
	path := fmt.Sprintf("projects/%d/protected_branches", project.ID)

	for {
		// client-go v3.64.0 omits inherited from ProtectedBranch. Group
		// protections returned here are not owned by this project.
		var protectedBranches []struct {
			Name      string `json:"name"`
			Inherited bool   `json:"inherited"`
		}
		req, err := client.NewRequest(http.MethodGet, path, opt, []gitlab.RequestOptionFunc{gitlab.WithContext(ctx)})
		if err != nil {
			return nil, fmt.Errorf("prepare gitlab branch protections for %d: %w", project.ID, err)
		}
		resp, err := client.Do(req, &protectedBranches)
		if err != nil {
			return nil, fmt.Errorf("list gitlab branch protections for %d: %w", project.ID, err)
		}

		for _, protectedBranch := range protectedBranches {
			if protectedBranch.Inherited {
				continue
			}
			resource := terraformutils.NewSimpleResource(
				fmt.Sprintf("%d:%s", project.ID, protectedBranch.Name),
				childResourceName(getProjectResourceName(project), protectedBranch.Name),
				"gitlab_branch_protection",
				"gitlab",
				[]string{},
			)
			resource.SlowQueryRequired = true
			resources = append(resources, resource)
		}

		if resp.NextPage == 0 {
			break
		}
		opt.Page = resp.NextPage
	}
	return resources, nil
}

func createTagProtections(ctx context.Context, client *gitlab.Client, project *gitlab.Project) ([]terraformutils.Resource, error) {
	resources := []terraformutils.Resource{}
	opt := &gitlab.ListProtectedTagsOptions{ListOptions: gitlab.ListOptions{PerPage: 100}}

	for {
		protectedTags, resp, err := client.ProtectedTags.ListProtectedTags(project.ID, opt, gitlab.WithContext(ctx))
		if err != nil {
			return nil, fmt.Errorf("list gitlab tag protections for %d: %w", project.ID, err)
		}

		for _, protectedTag := range protectedTags {
			resource := terraformutils.NewSimpleResource(
				fmt.Sprintf("%d:%s", project.ID, protectedTag.Name),
				childResourceName(getProjectResourceName(project), protectedTag.Name),
				"gitlab_tag_protection",
				"gitlab",
				[]string{},
			)
			resource.SlowQueryRequired = true
			resources = append(resources, resource)
		}

		if resp.NextPage == 0 {
			break
		}
		opt.Page = resp.NextPage
	}
	return resources, nil
}

func createProjectMembership(ctx context.Context, client *gitlab.Client, project *gitlab.Project) ([]terraformutils.Resource, error) {
	resources := []terraformutils.Resource{}
	opt := &gitlab.ListProjectMembersOptions{ListOptions: gitlab.ListOptions{PerPage: 100}}

	for {
		projectMembers, resp, err := client.ProjectMembers.ListProjectMembers(project.ID, opt, gitlab.WithContext(ctx))
		if err != nil {
			return nil, fmt.Errorf("list gitlab project memberships for %d: %w", project.ID, err)
		}

		for _, projectMember := range projectMembers {
			resource := terraformutils.NewSimpleResource(
				fmt.Sprintf("%d:%d", project.ID, projectMember.ID),
				childResourceName(getProjectResourceName(project), projectMember.Username),
				"gitlab_project_membership",
				"gitlab",
				[]string{},
			)
			resource.SlowQueryRequired = true
			resources = append(resources, resource)
		}

		if resp.NextPage == 0 {
			break
		}
		opt.Page = resp.NextPage
	}
	return resources, nil
}

func getProjectResourceName(project *gitlab.Project) string {
	return fmt.Sprintf("%d___%s", project.ID, strings.ReplaceAll(project.PathWithNamespace, "/", "__"))
}
