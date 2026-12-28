// SPDX-License-Identifier: Apache-2.0

package launchdarkly

import (
	"context"
	"fmt"
	"net/http"
	"slices"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
	ldapi "github.com/launchdarkly/api-client-go/v27"
)

type AccessTokenGenerator struct {
	LaunchDarklyService
}

// Only an Admin token can list the personal tokens of every member. Any other
// token sees its own member's tokens, which is enough when all of the IDs
// selected are among them.
func getAccessTokens(ctx context.Context, client *ldapi.APIClient, selected []string) ([]ldapi.Token, error) {
	//listcheck:allow error a refusal comes back as forbidden and is handled below
	tokens, forbidden, err := listAccessTokens(ctx, client, true)
	if !forbidden {
		return tokens, err
	}
	if len(selected) > 0 {
		own, _, err := listAccessTokens(ctx, client, false)
		if err != nil {
			return nil, err
		}
		if !slices.ContainsFunc(selected, func(id string) bool {
			return !slices.ContainsFunc(own, func(token ldapi.Token) bool { return token.GetId() == id })
		}) {
			return own, nil
		}
	}
	return nil, fmt.Errorf("%w: %w", importreport.Guidance(
		"listing every access token requires a LaunchDarkly Admin token; use one, select your own tokens by ID, or exclude accessToken"), err)
}

func listAccessTokens(ctx context.Context, client *ldapi.APIClient, showAll bool) (tokens []ldapi.Token, forbidden bool, err error) {
	for offset := int64(0); ; offset += pageSize {
		request := client.AccessTokensApi.GetTokens(ctx).
			Limit(pageSize).
			Offset(offset)
		if showAll {
			request = request.ShowAll(true)
		}
		page, resp, err := request.Execute()
		closeResponseBody(resp)
		if err != nil {
			return nil, showAll && offset == 0 && resp != nil && resp.StatusCode == http.StatusForbidden, err
		}
		if page == nil {
			break
		}
		items := page.GetItems()
		tokens = append(tokens, items...)
		if len(items) < pageSize {
			break
		}
	}
	return tokens, false, nil
}

func accessTokenResourceName(name, id string) string {
	return resourceNameWithID(name, id)
}

func (g *AccessTokenGenerator) loadAccessTokens(ctx context.Context, client *ldapi.APIClient) error {
	var selected []string
	for _, filter := range g.Filter {
		if filter.FieldPath == "id" && filter.IsApplicable("access_token") {
			selected = append(selected, filter.AcceptableValues...)
		}
	}
	tokens, err := getAccessTokens(ctx, client, selected)
	if err != nil {
		return err
	}
	for _, token := range tokens {
		tokenID := token.GetId()
		resource := terraformutils.NewResource(
			tokenID,
			accessTokenResourceName(token.GetName(), tokenID),
			"launchdarkly_access_token",
			"launchdarkly",
			map[string]string{},
			[]string{},
			map[string]interface{}{})
		g.Resources = append(g.Resources, resource)
	}
	return nil
}

func (g *AccessTokenGenerator) InitResources() error {
	return g.loadAccessTokens(g.GetArgs()["ctx"].(context.Context), g.GetArgs()["client"].(*ldapi.APIClient))
}
