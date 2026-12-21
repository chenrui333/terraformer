// SPDX-License-Identifier: Apache-2.0

package yandex

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestListPages(t *testing.T) {
	denied := errors.New("permission denied")
	for _, tc := range []struct {
		name string
		last string
		err  error
	}{
		{name: "complete"},
		{name: "repeated token", last: "private-b"},
		{name: "cursor cycle", last: "private-a"},
		{name: "failed continuation", err: denied},
	} {
		t.Run(tc.name, func(t *testing.T) {
			requests := []string{"", "private-a", "private-b"}
			items, err := listPages(func(token string) ([]string, string, error) {
				if len(requests) == 0 || requests[0] != token {
					t.Fatal("unexpected or repeated page request")
				}
				requests = requests[1:]
				switch token {
				case "":
					return []string{"first"}, "private-a", nil
				case "private-a":
					return nil, "private-b", nil // empty page is not the end
				default:
					return []string{"last"}, tc.last, tc.err
				}
			})
			if len(requests) != 0 {
				t.Fatal("stopped before the final page")
			}
			switch {
			case tc.err != nil:
				if !errors.Is(err, tc.err) || items != nil {
					t.Fatalf("expected failure without partial inventory, got %v, %v", items, err)
				}
			case tc.last != "":
				if err == nil || strings.Contains(err.Error(), "private-") || items != nil {
					t.Fatal("expected a cursor error without token disclosure or partial inventory")
				}
			default:
				if err != nil || !slices.Equal(items, []string{"first", "last"}) {
					t.Fatalf("expected complete inventory, got %v, %v", items, err)
				}
			}
		})
	}
}
