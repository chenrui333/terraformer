// SPDX-License-Identifier: Apache-2.0

//nolint:gosec // lint triage: legacy provider/API/security baseline is tracked in #175.
package okta

import (
	"regexp"
	"strings"
)

// Making resource's name less ugly
func normalizeResourceName(s string) string {
	specialChars := `<>()*#{}[]|@_ .%'",&`
	for _, c := range specialChars {
		s = strings.ReplaceAll(s, string(c), "-")
	}

	s = regexp.MustCompile(`^[^a-zA-Z_]+`).ReplaceAllLiteralString(s, "")
	s = strings.TrimSuffix(s, "-")

	return strings.ToLower(s)
}

// normalizeResourceNameWithID keeps objects with the same name apart. Okta IDs
// are case-sensitive, so the ID stays as it is.
func normalizeResourceNameWithID(s, id string) string {
	specialChars := `-<>()*#{}[]|@_ .%'",&`
	for _, c := range specialChars {
		s = strings.ReplaceAll(s, string(c), "_")
	}
	s = regexp.MustCompile(`^[^a-zA-Z_]+`).ReplaceAllLiteralString(s, "")
	return strings.ToLower(s) + "_" + id
}

// escapeDollar modifies ${ into $${ recursively
func escapeDollar(item map[string]interface{}) map[string]interface{} {
	for k, f := range item {
		switch v := f.(type) {
		case string:
			item[k] = strings.ReplaceAll(v, "${", "$${")
		case map[string]interface{}:
			item[k] = escapeDollar(v)
		case []interface{}:
			for i, s := range v {
				if str, ok := s.(string); ok {
					v[i] = strings.ReplaceAll(str, "${", "$${")
				}
			}
			item[k] = v
		}
	}
	return item
}
