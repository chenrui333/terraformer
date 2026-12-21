// SPDX-License-Identifier: Apache-2.0

package yandex

import "errors"

const defaultPageSize = 1000

// listPages returns only complete inventories. Page tokens are opaque and can
// contain sensitive data, so never include a repeated token in diagnostics.
func listPages[T any](list func(string) ([]T, string, error)) ([]T, error) {
	var items []T
	seen := make(map[string]struct{})
	for token := ""; ; {
		page, next, err := list(token)
		if err != nil {
			return nil, err
		}
		if next == "" {
			return append(items, page...), nil
		}
		if _, repeated := seen[next]; repeated {
			return nil, errors.New("Yandex Cloud returned a repeated page token")
		}
		seen[next] = struct{}{}
		items = append(items, page...)
		token = next
	}
}
