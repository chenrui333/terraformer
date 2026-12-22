// SPDX-License-Identifier: Apache-2.0

package github

import (
	"context"
	"net/http"
	"strings"

	githubAPI "github.com/google/go-github/v93/github"
)

// Callers must reject a non-empty Errors: GraphQL returns HTTP 200 for them.
func queryGraphQL(ctx context.Context, client *githubAPI.Client, query string, variables map[string]any, page any) error {
	// Use the normalized REST origin and deployment prefix for both GitHub
	// App and token auth. GHES /api/v3/ maps to /api/graphql.
	endpoint := strings.TrimSuffix(client.BaseURL(), "v3/") + "graphql"
	req, err := client.NewRequest(ctx, http.MethodPost, endpoint, map[string]any{"query": query, "variables": variables})
	if err != nil {
		return err
	}
	_, err = client.Do(req, page)
	return err
}
