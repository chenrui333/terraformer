// SPDX-License-Identifier: Apache-2.0

package ibm

import (
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"github.com/IBM/go-sdk-core/v5/core"
	dns "github.com/IBM/networking-go-sdk/dnssvcsv1"
	"github.com/IBM/vpc-go-sdk/vpcv1"
)

type page[T any] struct {
	items []T
	next  string
	total *int64
}

// Validate raw pages before filtering resources. The total may only be present
// on the first page. An empty page with a continuation is not the end.
func cursorPages[T any](list func(*string) (page[T], error), id func(*T) *string) ([]T, error) {
	var all []T
	var cursor *string
	var total *int64
	cursors := make(map[string]bool)
	seen := make(map[string]bool)
	for n := 1; ; n++ {
		p, err := list(cursor)
		if err != nil {
			return nil, fmt.Errorf("read page %d of %T: %w", n, all, err)
		}
		if p.next != "" {
			if cursors[p.next] {
				return nil, fmt.Errorf("repeated page cursor for %T after %d items", all, len(all))
			}
			cursors[p.next] = true
		}
		if p.total != nil {
			if total != nil && *p.total != *total {
				return nil, fmt.Errorf("page %d of %T: total changed from %d to %d", n, all, *total, *p.total)
			}
			total = p.total
		}
		// Catalog wrappers can recur with different children. Its caller
		// validates service IDs after walking the tree instead.
		if id != nil {
			for i := range p.items {
				key := id(&p.items[i])
				if key == nil || strings.TrimSpace(*key) == "" {
					return nil, fmt.Errorf("page %d of %T: item without an ID", n, all)
				}
				if seen[*key] {
					return nil, fmt.Errorf("page %d of %T: repeated item %s", n, all, *key)
				}
				seen[*key] = true
			}
		}
		if all == nil {
			all = p.items
		} else {
			all = append(all, p.items...)
		}
		if total != nil && (int64(len(all)) > *total || p.next == "" && int64(len(all)) != *total) {
			return nil, fmt.Errorf("page %d of %T: got %d items, want %d", n, all, len(all), *total)
		}
		if p.next == "" {
			if id != nil {
				sort.Slice(all, func(i, j int) bool { return *id(&all[i]) < *id(&all[j]) })
			}
			return all, nil
		}
		cursor = &p.next
	}
}

// A present link must identify exactly one nonempty continuation. URL.Query
// discards malformed parameters, so parse the query explicitly. Do not include
// opaque cursors or server-provided URLs in error messages.
func linkToken(href *string, key string) (string, error) {
	if href == nil {
		return "", fmt.Errorf("missing next page href")
	}
	u, err := url.Parse(*href)
	if err != nil || strings.ContainsAny(*href, " \t\r\n") || u.Opaque != "" || u.Fragment != "" ||
		u.User != nil || u.IsAbs() && (u.Host == "" || u.Scheme != "https" && u.Scheme != "http") {
		return "", fmt.Errorf("invalid next page href")
	}
	query, err := url.ParseQuery(u.RawQuery)
	if err != nil || len(query[key]) != 1 || strings.TrimSpace(query.Get(key)) == "" {
		return "", fmt.Errorf("invalid or missing next page %s", key)
	}
	return query.Get(key), nil
}

func startToken(start, href *string) (string, error) {
	if href != nil {
		token, err := linkToken(href, "start")
		if err != nil {
			return "", err
		}
		if start != nil && *start != token {
			return "", fmt.Errorf("conflicting next page tokens")
		}
		return token, nil
	}
	if start == nil || strings.TrimSpace(*start) == "" {
		return "", fmt.Errorf("missing next page start")
	}
	return *start, nil
}

func vpcPage[T any](items []T, next *vpcv1.PageLink, total *int64) (page[T], error) {
	p := page[T]{items: items, total: total}
	var err error
	if next != nil {
		p.next, err = linkToken(next.Href, "start")
	}
	return p, err
}

func pageError(err error) error {
	if err != nil {
		return err
	}
	return fmt.Errorf("empty list response")
}

func offsetToken(href *string, current int64) (string, error) {
	token, err := linkToken(href, "offset")
	if err != nil {
		return "", err
	}
	value, err := strconv.ParseInt(token, 10, 64)
	if err != nil || value < 0 {
		return "", fmt.Errorf("invalid page offset")
	}
	if value <= current {
		return "", fmt.Errorf("repeated page cursor or decreasing offset")
	}
	return strconv.FormatInt(value, 10), nil
}

func dnsPages[T any](list func(*int64) (page[T], error), id func(*T) *string) ([]T, error) {
	return cursorPages(func(token *string) (page[T], error) {
		if token == nil {
			return list(nil)
		}
		offset, err := strconv.ParseInt(*token, 10, 64)
		if err != nil {
			return page[T]{}, err
		}
		return list(&offset)
	}, id)
}

func dnsPage[T any](items []T, next *dns.PaginationRef, requested, offset, count, total *int64) (page[T], error) {
	p := page[T]{items: items, total: total}
	var current int64
	if requested != nil {
		current = *requested
	}
	if offset != nil && *offset != current || count != nil && *count != int64(len(items)) {
		return p, fmt.Errorf("unexpected DNS page offset or count")
	}
	var err error
	if next != nil {
		p.next, err = offsetToken(next.Href, current)
	}
	return p, err
}

// CIS lists use numbered pages and report collection totals, not cursors.
// Range applications expose a page number but no result_info in the SDK;
// request the next page until an empty result, checking IDs on every page.
func cisPages[T any](list func(int64) (page[T], error), id func(*T) *string) ([]T, error) {
	var number, read int64
	return cursorPages(func(_ *string) (page[T], error) {
		number++
		p, err := list(number)
		read += int64(len(p.items))
		if len(p.items) > 0 && (p.total == nil || read < *p.total) {
			p.next = strconv.FormatInt(number+1, 10)
		}
		return p, err
	}, id)
}

func cisPage[T any](items []T, requested int64, number, count, total *int64) (page[T], error) {
	p := page[T]{items: items, total: total}
	if total == nil {
		return p, fmt.Errorf("missing total count")
	}
	if number != nil && *number != requested || count != nil && *count != int64(len(items)) {
		return p, fmt.Errorf("unexpected CIS page number or count")
	}
	return p, nil
}

// The SDK accepts partial responses even on CIS endpoints without a page
// option. Refuse these rather than treating the first page as the whole list.
func checkCISCount(size int, count, total *int64) error {
	if count != nil && *count != int64(size) || total != nil && *total != int64(size) {
		return fmt.Errorf("incomplete CIS response: received %d items", size)
	}
	return nil
}

func resourceGroupID(apiKey, name, region string) (*string, error) {
	if name == "" {
		return nil, nil
	}
	id, err := GetResourceGroupID(apiKey, name, region)
	if err != nil {
		return nil, fmt.Errorf("fetching resource group ID: %w", err)
	}
	return core.StringPtr(id), nil
}
