// SPDX-License-Identifier: Apache-2.0

package helpers

import (
	"errors"
	"log"
	"net/url"
	"reflect"
	"strconv"
)

// Every IONOS API accepts this page size.
const pageSize = 100

type listRequest[R, P, A any] interface {
	Limit(limit int32) R
	Offset(offset int32) R
	Execute() (P, A, error)
}

type nextLink interface{ GetNext() *string }

// AllItems sends a list request of any IONOS SDK until it has every page.
func AllItems[R listRequest[R, P, A], P, A, T any, L nextLink](unread func(), request R, items func(*P) *[]T, links func(*P) L) ([]T, error) {
	var all, previous []T
	request = request.Limit(pageSize)
	for offset := int32(0); ; {
		page, _, err := request.Offset(offset).Execute()
		if err != nil {
			return nil, err
		}
		var found []T
		if list := items(&page); list != nil {
			found = *list
		} else {
			log.Printf("[WARNING] ionoscloud: received %T without items", page)
			unread()
		}
		if len(found) != 0 && reflect.DeepEqual(found, previous) {
			return nil, errors.New("ionoscloud: pagination repeats a page")
		}
		all, previous = append(all, found...), found
		// One SDK reads the link under another name than its siblings, so a
		// full page without a link does not prove that the list has ended. A
		// longer one does: the API ignored the limit and sent everything.
		if next := links(&page).GetNext(); next != nil && *next != "" {
			if len(found) == 0 {
				return nil, errors.New("ionoscloud: pagination continues after an empty page")
			}
			offset, err = NextOffset(*next, offset)
			if err != nil {
				return nil, err
			}
		} else if len(found) == pageSize {
			offset += pageSize
		} else {
			return all, nil
		}
	}
}

// NextOffset reads only the offset of a next link, so that requests stay on
// the configured API origin.
func NextOffset(link string, offset int32) (int32, error) {
	next, err := url.Parse(link)
	if err != nil {
		return 0, errors.New("ionoscloud: invalid pagination link")
	}
	n, err := strconv.ParseInt(next.Query().Get("offset"), 10, 32)
	if err != nil || n <= int64(offset) {
		return 0, errors.New("ionoscloud: invalid pagination offset")
	}
	return int32(n), nil
}
