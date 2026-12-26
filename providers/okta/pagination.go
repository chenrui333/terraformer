// SPDX-License-Identifier: Apache-2.0

package okta

import (
	"context"
	"errors"
	"fmt"

	"github.com/okta/okta-sdk-golang/v9/okta"
	"github.com/okta/terraform-provider-okta/sdk"
)

var errRepeatedPage = errors.New("okta: incomplete list: repeated next link")

// collectPages takes the results of a list request and adds the pages that
// follow. The SDK reports success for some failed pages, so check the status.
func collectPages[T any](items []T, resp *okta.APIResponse, err error) ([]T, error) {
	seen := map[string]bool{}
	for err == nil && resp.HasNextPage() {
		link := resp.NextPage()
		if seen[link] {
			return nil, errRepeatedPage
		}
		seen[link] = true
		var page []T
		if resp, err = resp.Next(&page); err == nil && resp.StatusCode >= 300 {
			err = fmt.Errorf("okta: incomplete list: %s", resp.Status)
		}
		items = append(items, page...)
	}
	if err != nil {
		return nil, err
	}
	return items, nil
}

func listPolicyRules(ctx context.Context, client *sdk.APISupplement, policyID string) ([]sdk.SdkPolicyRule, error) {
	rules, resp, err := client.ListPolicyRules(ctx, policyID)
	seen := map[string]bool{}
	for err == nil && resp.HasNextPage() {
		if seen[resp.NextPage] {
			return nil, errRepeatedPage
		}
		seen[resp.NextPage] = true
		var page []sdk.SdkPolicyRule
		resp, err = resp.Next(ctx, &page)
		rules = append(rules, page...)
	}
	if err != nil {
		return nil, err
	}
	return rules, nil
}
