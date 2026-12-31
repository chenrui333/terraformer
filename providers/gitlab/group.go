// SPDX-License-Identifier: Apache-2.0

package gitlab

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat"
	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
)

type GroupGenerator struct {
	GitLabService
}

// Generate TerraformResources from gitlab API,
func (g *GroupGenerator) InitResources() error {
	ctx := g.context()
	client, err := g.createClient()
	if err != nil {
		return err
	}

	group := g.Args["group"].(string)
	resources, err := createGroups(ctx, client, group)
	if err != nil {
		return err
	}
	g.Resources = append(g.Resources, resources...)

	subgroups, err := g.selectSubgroups(ctx, client, group, "gitlab_group")
	if err != nil {
		return err
	}
	for _, subgroup := range subgroups {
		if g.Args["subgroups"] != subgroupsInclude {
			g.CountSkipped(importreport.ReasonOperatorInput, "gitlab_group", strconv.FormatInt(subgroup.ID, 10))
			continue
		}
		resources, err := groupResources(ctx, client, subgroup)
		if err != nil {
			return err
		}
		g.Resources = append(g.Resources, resources...)
	}

	return nil
}

// The --include-subgroups option. Without a choice, only the named group is
// imported, and the import reports the subgroups that it leaves out.
const (
	subgroupsUnset   = ""
	subgroupsInclude = "true"
	subgroupsExclude = "false"
)

// selectSubgroups lists every group below the named one, to import or to
// report them. Only an import needs the answer.
func (g *GitLabService) selectSubgroups(ctx context.Context, client *gitlab.Client, group, kind string) ([]*gitlab.Group, error) {
	choice := g.Args["subgroups"]
	if choice == subgroupsExclude {
		return nil, nil
	}
	subgroups, err := listSubgroups(ctx, client, group)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err() // It says nothing about the subgroups.
		}
		if choice == subgroupsInclude {
			return nil, err
		}
		log.Printf("gitlab: could not check group %s for subgroups", group)
		reason := importreport.ReasonFor(err, importreport.ReasonIncompleteDiscovery)
		if gitlab.HasStatusCode(err, http.StatusForbidden) {
			reason = importreport.ReasonPermission
		} else if gitlab.HasStatusCode(err, http.StatusTooManyRequests) {
			reason = importreport.ReasonRateLimit
		}
		g.CountUnread(reason, kind)
		return nil, nil
	}
	if choice != subgroupsInclude && len(subgroups) != 0 {
		log.Printf("gitlab: group %s has %d subgroups that are not imported; use --include-subgroups, or --include-subgroups=false to leave them out on purpose", group, len(subgroups))
	}
	return subgroups, nil
}

func listSubgroups(ctx context.Context, client *gitlab.Client, group string) ([]*gitlab.Group, error) {
	var subgroups []*gitlab.Group
	// By default, GitLab leaves out groups that the user can read, but has not joined.
	opt := &gitlab.ListDescendantGroupsOptions{AllAvailable: new(true), ListOptions: gitlab.ListOptions{PerPage: 100}}
	for {
		page, resp, err := client.Groups.ListDescendantGroups(group, opt, gitlab.WithContext(ctx))
		if err != nil {
			return nil, fmt.Errorf("list subgroups of gitlab group %s: %w", group, err)
		}
		subgroups = append(subgroups, page...)
		if resp.NextPage == 0 {
			return subgroups, nil
		}
		opt.Page = resp.NextPage
	}
}

func createGroups(ctx context.Context, client *gitlab.Client, groupID string) ([]terraformutils.Resource, error) {
	//listcheck:allow TotalPages one group; the pages are of its deprecated project list
	group, _, err := client.Groups.GetGroup(groupID, nil, gitlab.WithContext(ctx))
	if err != nil {
		return nil, fmt.Errorf("get gitlab group %s: %w", groupID, err)
	}
	return groupResources(ctx, client, group)
}

func groupResources(ctx context.Context, client *gitlab.Client, group *gitlab.Group) ([]terraformutils.Resource, error) {
	resources := []terraformutils.Resource{}
	resource := terraformutils.NewSimpleResource(
		fmt.Sprintf("%d", group.ID),
		getGroupResourceName(group),
		"gitlab_group",
		"gitlab",
		[]string{},
	)

	// Group reads preserve prior timeouts and deletion defaults. Have the
	// importer initialize them before the verification read.
	resource.InstanceState.Meta = map[string]any{tfcompat.MetaKeyImportBeforeRead: true}

	// NOTE: mirror fields from API doesn't match with the ones from terraform provider
	resource.IgnoreKeys = []string{"mirror_trigger_builds", "only_mirror_protected_branches", "mirror", "mirror_overwrites_diverged_branches"}

	resource.SlowQueryRequired = true
	resources = append(resources, resource)
	membershipResources, err := createGroupMembership(ctx, client, group)
	if err != nil {
		return nil, err
	}
	resources = append(resources, membershipResources...)

	return resources, nil
}

func createGroupMembership(ctx context.Context, client *gitlab.Client, group *gitlab.Group) ([]terraformutils.Resource, error) {
	resources := []terraformutils.Resource{}
	opt := &gitlab.ListGroupMembersOptions{ListOptions: gitlab.ListOptions{PerPage: 100}}

	for {
		groupMembers, resp, err := client.Groups.ListGroupMembers(group.ID, opt, gitlab.WithContext(ctx))
		if err != nil {
			return nil, fmt.Errorf("list gitlab group memberships for %d: %w", group.ID, err)
		}

		for _, groupMember := range groupMembers {
			resource := terraformutils.NewSimpleResource(
				fmt.Sprintf("%d:%d", group.ID, groupMember.ID),
				childResourceName(getGroupResourceName(group), groupMember.Username),
				"gitlab_group_membership",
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

func getGroupResourceName(group *gitlab.Group) string {
	return fmt.Sprintf("%d___%s", group.ID, strings.ReplaceAll(group.FullPath, "/", "__"))
}
