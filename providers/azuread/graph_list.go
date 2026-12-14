// SPDX-License-Identifier: Apache-2.0

package azuread

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/hashicorp/go-azure-sdk/sdk/client"
	"github.com/hashicorp/go-azure-sdk/sdk/client/msgraph"
)

type graphPage[T any] struct {
	Value    []T    `json:"value"`
	NextLink string `json:"@odata.nextLink"`
}

// Use the SDK's Graph transport with just the fields needed to seed refresh.
// ExecutePaged follows arbitrary links and merges each page recursively. Check
// the origin before authorizing every continuation and keep its query opaque.
func listGraph[T any](ctx context.Context, graph *msgraph.Client, path, fields string) ([]T, error) {
	var items []T
	var next string
	seen := make(map[string]bool)
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		page, err := readGraphPage[T](ctx, graph, path, fields, next)
		if err != nil {
			return nil, fmt.Errorf("listing Microsoft Graph %s: %w", path, err)
		}
		if items == nil {
			items = page.Value
		} else {
			items = append(items, page.Value...)
		}
		next = page.NextLink
		if next == "" {
			return items, nil
		}
		if seen[next] {
			return nil, fmt.Errorf("repeated Microsoft Graph continuation for %s", path)
		}
		seen[next] = true
	}
}

func readGraphPage[T any](ctx context.Context, graph *msgraph.Client, path, fields, next string) (graphPage[T], error) {
	var page graphPage[T]
	// The Graph SDK requires a deadline to budget its throttling retries.
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	req, err := graph.NewRequest(ctx, client.RequestOptions{
		HttpMethod:          http.MethodGet,
		Path:                path,
		ContentType:         "application/json",
		ExpectedStatusCodes: []int{http.StatusOK},
	})
	if err != nil {
		return page, err
	}
	if next == "" {
		req.URL.RawQuery = "$select=" + fields
	} else {
		u, err := url.Parse(next)
		if err != nil || u.Scheme != req.URL.Scheme || !strings.EqualFold(u.Host, req.URL.Host) || u.User != nil || u.Fragment != "" {
			return page, fmt.Errorf("invalid Microsoft Graph continuation")
		}
		req.URL = u
	}
	resp, err := req.Execute(ctx)
	if err != nil {
		// SDK errors may include an OAuth response body or a skip token.
		if ctx.Err() != nil {
			return page, ctx.Err()
		}
		if resp != nil && resp.Response != nil {
			return page, fmt.Errorf("HTTP %d %s", resp.StatusCode, http.StatusText(resp.StatusCode))
		}
		return page, fmt.Errorf("authorization or transport failed; check AzureAD credentials and connectivity")
	}
	if err := resp.Unmarshal(&page); err != nil {
		return page, fmt.Errorf("invalid Microsoft Graph response: %w", err)
	}
	if page.Value == nil {
		return page, fmt.Errorf("missing Microsoft Graph collection")
	}
	return page, nil
}
