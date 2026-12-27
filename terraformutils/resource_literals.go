// SPDX-License-Identifier: Apache-2.0

package terraformutils

import (
	"regexp"
	"strings"
)

// EscapeResourceLiterals protects API strings in converted configuration, not
// provider state. Call once, before adding references or authored expressions.
func EscapeResourceLiterals(resources []Resource) {
	for i := range resources {
		escapeConfigLiterals(resources[i].Item)
	}
}

func escapeConfigLiterals(value any) (string, bool) {
	return rewriteStrings(value, func(v string) (string, bool) {
		escaped := escapeTerraformTemplateMarkers(v)
		if strings.HasPrefix(escaped, "<<") {
			// The HCL writer treats a leading << as raw heredoc syntax. A
			// constant template directive preserves both bytes in HCL and JSON.
			return leadingHeredoc + escaped[2:], true
		}
		return escaped, escaped != v
	})
}

const leadingHeredoc = "%{if true}<<%{endif}"

func rewriteStrings(value any, rewrite func(string) (string, bool)) (string, bool) {
	switch v := value.(type) {
	case map[string]any:
		for key, field := range v {
			if text, changed := rewriteStrings(field, rewrite); changed {
				v[key] = text
			}
		}
	case []any:
		for i, field := range v {
			if text, changed := rewriteStrings(field, rewrite); changed {
				v[i] = text
			}
		}
	case string:
		return rewrite(v)
	}
	return "", false
}

var resourceReference = regexp.MustCompile(`^\{([a-z][a-z0-9_]*)\.tfer--[0-9A-Za-z_-]+[.\[]`)

// escapeLeftLiterals protects the API strings that a service has not escaped.
// Until services are connected, an expression can only be a reference to a
// generated resource. Terraform would evaluate anything else, or reject it.
func escapeLeftLiterals(r *Resource, isType func(string) bool) {
	rewriteStrings(r.Item, func(text string) (string, bool) {
		if !strings.Contains(text, "${") && !strings.Contains(text, "%{") {
			return "", false
		}
		var out strings.Builder
		start := 0
		if strings.HasPrefix(text, leadingHeredoc) {
			start = len(leadingHeredoc)
			out.WriteString(leadingHeredoc)
		}
		for i := start; i < len(text); i++ {
			marker, rest := text[i], text[i+1:]
			out.WriteByte(marker)
			switch {
			case marker != '$' && marker != '%':
			case len(rest) > 1 && rest[0] == marker && rest[1] == '{': // Escaped already.
				i++
				out.WriteByte(marker)
			case strings.HasPrefix(rest, "{"):
				match := resourceReference.FindStringSubmatch(rest)
				if marker == '%' || match == nil || !isType(match[1]) {
					out.WriteByte(marker)
				}
			}
		}
		return out.String(), out.Len() != len(text)
	})
}
