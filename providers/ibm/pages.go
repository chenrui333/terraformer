// SPDX-License-Identifier: Apache-2.0

package ibm

import (
	"fmt"
	"reflect"
	"slices"
	"strconv"

	"github.com/IBM/go-sdk-core/v5/core"
	dns "github.com/IBM/networking-go-sdk/dnssvcsv1"
	"github.com/IBM/vpc-go-sdk/vpcv1"
	"github.com/chenrui333/terraformer/terraformutils"
)

// cursorPages reads linked pages until one has no next cursor. The first page
// has a nil cursor. SDK pagers never end if a service repeats a cursor.
func cursorPages[T any](list func(cursor *string) (items []T, next string, err error)) ([]T, error) {
	var all []T
	var cursor *string
	seen := make(map[string]bool)
	for {
		items, next, err := list(cursor)
		if err != nil {
			return nil, err
		}
		all = append(all, items...)
		if next == "" {
			return all, nil
		}
		if seen[next] {
			return nil, fmt.Errorf("repeated page cursor after %d items", len(all))
		}
		seen[next] = true
		cursor = &next
	}
}

func nextStart(next *vpcv1.PageLink) (string, error) {
	if next == nil {
		return "", nil
	}
	start, err := core.GetQueryParam(next.Href, "start")
	return core.StringNilMapper(start), err
}

// dnsPages adapts the offsets of Private DNS lists to cursorPages.
func dnsPages[T any](list func(offset *int64) (items []T, next *dns.PaginationRef, err error)) ([]T, error) {
	return cursorPages(func(cursor *string) ([]T, string, error) {
		var offset *int64
		if cursor != nil {
			value, err := strconv.ParseInt(*cursor, 10, 64)
			if err != nil {
				return nil, "", fmt.Errorf("invalid page offset: %w", err)
			}
			offset = &value
		}
		items, next, err := list(offset)
		if err != nil || next == nil {
			return items, "", err
		}
		value, err := core.GetQueryParam(next.Href, "offset")
		return items, core.StringNilMapper(value), err
	})
}

// cisPages reads numbered pages of a CIS list response until it has exactly the
// reported number of distinct items.
func cisPages[T any](list func(page int64) (response any, err error)) ([]T, error) {
	var all []T
	var total int64
	seen := make(map[string]bool)
	for page := int64(1); ; page++ {
		response, err := list(page)
		if err != nil {
			return nil, err
		}
		items, count, err := cisPage[T](response)
		if err != nil {
			return nil, fmt.Errorf("read page %d of %T: %w", page, response, err)
		}
		if page == 1 {
			total = count
		}
		if count != total {
			return nil, fmt.Errorf("read page %d of %T: total changed from %d to %d", page, response, total, count)
		}
		for i := range items {
			id, _ := reflect.ValueOf(items[i]).FieldByName("ID").Interface().(*string)
			if id == nil || *id == "" {
				return nil, fmt.Errorf("read page %d of %T: item without an ID", page, response)
			}
			if seen[*id] {
				return nil, fmt.Errorf("read page %d of %T: repeated item %s", page, response, *id)
			}
			seen[*id] = true
		}
		all = append(all, items...)
		read := int64(len(all))
		if read == total {
			return all, nil
		}
		if len(items) == 0 || read > total {
			return nil, fmt.Errorf("read page %d of %T: got %d items, want %d", page, response, read, total)
		}
	}
}

// cisPage reads the fields that every CIS list response shares. The SDK accepts
// responses without them.
func cisPage[T any](response any) (items []T, total int64, err error) {
	list := reflect.ValueOf(response)
	if list.IsNil() {
		return nil, 0, fmt.Errorf("empty response")
	}
	info := list.Elem().FieldByName("ResultInfo")
	if info.IsNil() {
		return nil, 0, fmt.Errorf("missing page information")
	}
	count := info.Elem().FieldByName("TotalCount").Interface().(*int64)
	if count == nil {
		return nil, 0, fmt.Errorf("missing total count")
	}
	return list.Elem().FieldByName("Result").Interface().([]T), *count, nil
}

// distinctNames appends the ID to every name that would share a Terraform
// address with another. The result does not depend on order, and names that are
// already distinct keep their addresses.
func distinctNames(names, ids []string) []string {
	address := func(name string) string {
		return terraformutils.TfSanitize(normalizeResourceName(name, false))
	}
	count := make(map[string]int, len(names))
	for _, name := range names {
		count[address(name)]++
	}
	distinct := slices.Clone(names)
	for i, name := range names {
		if count[address(name)] == 1 {
			continue
		}
		for count[address(distinct[i])] != 0 {
			distinct[i] += "_" + ids[i]
		}
	}
	return distinct
}
