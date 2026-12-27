// SPDX-License-Identifier: Apache-2.0

package terraformutils

import (
	"slices"
	"strings"
)

// plainHeaders never carry a credential. Many checks send Cache-Control.
var plainHeaders = []string{"accept", "accept-encoding", "accept-language", "cache-control", "content-type", "pragma", "user-agent"}

func plainHeader(name string) bool {
	return slices.Contains(plainHeaders, strings.ToLower(name))
}

// PrivateHeaders returns the values of request headers at the argument paths
// that can carry a credential, which is any header outside a short list. The
// argument is a map of names, a list of maps with a header and a value, or
// text, which is returned as a whole.
func PrivateHeaders(r *Resource, paths ...string) []string {
	var values []string
	add := func(name, value any) {
		header, _ := name.(string)
		text, _ := value.(string)
		if !plainHeader(header) {
			values = append(values, text)
		}
	}
	addAll := func(headers map[string]any) {
		for name, value := range headers {
			add(name, value)
		}
	}
	for _, path := range paths {
		visitAttribute(r.Item, strings.Split(path, "."), func(block map[string]any, name string) {
			switch headers := block[name].(type) {
			case string:
				values = append(values, headers)
			case map[string]any:
				addAll(headers)
			case []any:
				for _, item := range headers {
					fields, _ := item.(map[string]any)
					if name, ok := fields["header"]; ok {
						add(name, fields["value"])
					} else {
						addAll(fields)
					}
				}
			}
		})
	}
	return values
}
