// SPDX-License-Identifier: Apache-2.0

package github

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/chenrui333/terraformer/terraformutils"
	githubAPI "github.com/google/go-github/v93/github"
)

// REST protected branches can be covered by a ruleset or share a wildcard
// rule. Only GraphQL exposes the actual github_branch_protection inventory.
const protectionQuery = `query TerraformerRules($owner:String!, $name:String!, $cursor:String) {
  repository(owner:$owner, name:$name) {
    id nameWithOwner
    branchProtectionRules(first:100, after:$cursor) {
      nodes { id pattern }
      pageInfo { hasNextPage endCursor }
    }
  }
}`

type protectionPage struct {
	Errors []struct{}
	Data   struct {
		Repository struct {
			ID, NameWithOwner     string
			BranchProtectionRules struct {
				Nodes    []struct{ ID, Pattern string }
				PageInfo struct {
					HasNextPage *bool
					EndCursor   string
				}
			}
		}
	}
}

func (g *RepositoriesGenerator) createRepositoryBranchProtectionResources(ctx context.Context, client *githubAPI.Client, repo *githubAPI.Repository) ([]terraformutils.Resource, error) {
	// Use the normalized REST origin and deployment prefix for both GitHub
	// App and token auth. GHES /api/v3/ maps to /api/graphql.
	endpoint := strings.TrimSuffix(client.BaseURL(), "v3/") + "graphql"
	variables := map[string]any{"owner": g.Args["owner"], "name": repo.GetName(), "cursor": nil}
	seen := make(map[string]bool)
	var resources []terraformutils.Resource
	for {
		req, err := client.NewRequest(ctx, http.MethodPost, endpoint, map[string]any{"query": protectionQuery, "variables": variables})
		if err != nil {
			return nil, err
		}
		var page protectionPage
		if _, err := client.Do(req, &page); err != nil {
			return nil, fmt.Errorf("list github branch protections for %s: %w", repo.GetName(), err)
		}
		got := page.Data.Repository
		rules := got.BranchProtectionRules
		if len(page.Errors) != 0 || got.ID == "" || got.ID != repo.GetNodeID() || !strings.EqualFold(got.NameWithOwner, repo.GetFullName()) || rules.Nodes == nil || rules.PageInfo.HasNextPage == nil {
			return nil, errors.New("github: incomplete or mismatched branch protection inventory")
		}
		for _, rule := range rules.Nodes {
			if rule.ID == "" || rule.Pattern == "" {
				return nil, errors.New("github: branch protection rule lacks ID or pattern")
			}
			// The provider importer accepts repository:pattern, but Read takes
			// the rule node ID and does not repopulate repository_id.
			alias := repo.GetName() + ":" + rule.Pattern
			for _, filter := range g.Filter {
				if filter.FieldPath == "id" && filter.IsApplicable("branch_protection") {
					for i, v := range filter.AcceptableValues {
						if v == alias {
							filter.AcceptableValues[i] = rule.ID
						}
					}
				}
			}
			resources = append(resources, terraformutils.NewResource(rule.ID, repo.GetName()+"_"+rule.Pattern,
				"github_branch_protection", "github", map[string]string{"repository_id": got.ID, "pattern": rule.Pattern}, nil, nil))
		}
		if !*rules.PageInfo.HasNextPage {
			return resources, nil
		}
		cursor := rules.PageInfo.EndCursor
		if cursor == "" || seen[cursor] {
			return nil, errors.New("github: missing or repeated branch protection cursor")
		}
		seen[cursor] = true
		variables["cursor"] = cursor
	}
}
