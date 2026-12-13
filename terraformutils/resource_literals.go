// SPDX-License-Identifier: Apache-2.0

package terraformutils

import "strings"

// EscapeResourceLiterals protects API strings in converted configuration, not
// provider state. Call once, before adding references or authored expressions.
func EscapeResourceLiterals(resources []Resource) {
	for i := range resources {
		escapeConfigLiterals(resources[i].Item)
	}
}

func escapeConfigLiterals(value any) (string, bool) {
	switch v := value.(type) {
	case map[string]any:
		for key, field := range v {
			if escaped, changed := escapeConfigLiterals(field); changed {
				v[key] = escaped
			}
		}
	case []any:
		for i, field := range v {
			if escaped, changed := escapeConfigLiterals(field); changed {
				v[i] = escaped
			}
		}
	case string:
		escaped := escapeTerraformTemplateMarkers(v)
		if strings.HasPrefix(escaped, "<<") {
			// The HCL writer treats a leading << as raw heredoc syntax. A
			// constant template directive preserves both bytes in HCL and JSON.
			return "%{if true}<<%{endif}" + escaped[2:], true
		}
		return escaped, escaped != v
	}
	return "", false
}
