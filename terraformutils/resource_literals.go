// SPDX-License-Identifier: Apache-2.0

package terraformutils

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/chenrui333/terraformer/internal/lazyregexp"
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

var resourceReference = lazyregexp.New(`^\{([a-z][a-z0-9_]*)\.([0-9A-Za-z_-]+)[.\[][^{}]*\}`)

// A referenceCheck knows the addresses in one folder of the output.
type referenceCheck struct {
	isType    func(string) bool
	addresses map[string]bool
}

func newReferenceCheck(resources []Resource, isType func(string) bool) *referenceCheck {
	check := &referenceCheck{isType: isType, addresses: make(map[string]bool, len(resources))}
	for i := range resources {
		check.addresses[resources[i].InstanceInfo.Type+"."+resources[i].ResourceName] = true
	}
	return check
}

// resolve makes every expression in a resource valid. Until services are
// connected, an expression can only be a reference to a resource in the same
// folder. One to any other resource becomes the value that the state holds:
// escaped, it would be a wrong value that Terraform accepts. Other markers are
// API text that a service has not escaped.
func (c *referenceCheck) resolve(r *Resource) error {
	if dependencies, ok := r.Item["depends_on"].([]string); ok {
		r.Item["depends_on"] = slices.DeleteFunc(slices.Clone(dependencies), func(address string) bool {
			typ, _, _ := strings.Cut(address, ".")
			return c.isType(typ) && !c.addresses[address]
		})
	}
	_, _, err := c.visit(r, "", r.Item, true)
	return err
}

// visit returns new text for a string. The path finds its value in the state,
// if the configuration has the same items as the state.
func (c *referenceCheck) visit(r *Resource, path string, value any, exact bool) (string, bool, error) {
	switch value := value.(type) {
	case map[string]any:
		for key, field := range value {
			text, changed, err := c.visit(r, joinPath(path, key), field, exact)
			if err != nil {
				return "", false, err
			}
			if changed {
				value[key] = text
			}
		}
	case []any:
		exact = exact && r.InstanceState.Attributes[path+".#"] == strconv.Itoa(len(value))
		for i, field := range value {
			text, changed, err := c.visit(r, joinPath(path, strconv.Itoa(i)), field, exact)
			if err != nil {
				return "", false, err
			}
			if changed {
				value[i] = text
			}
		}
	case []map[string]any:
		exact = exact && r.InstanceState.Attributes[path+".#"] == strconv.Itoa(len(value))
		for i, item := range value {
			if _, _, err := c.visit(r, joinPath(path, strconv.Itoa(i)), item, exact); err != nil {
				return "", false, err
			}
		}
	case []string:
		exact = exact && r.InstanceState.Attributes[path+".#"] == strconv.Itoa(len(value))
		for i, item := range value {
			text, _, err := c.visit(r, joinPath(path, strconv.Itoa(i)), item, exact && path != "depends_on")
			if err != nil {
				return "", false, err
			}
			value[i] = text
		}
	case string:
		text, dangling := c.escape(value, r.InstanceState.Attributes)
		if dangling == "" {
			return text, text != value, nil
		}
		literal, ok := r.InstanceState.Attributes[path]
		if !ok || !exact {
			return "", false, fmt.Errorf("argument %s of %s.%s refers to %s, which is not in the output", path, r.InstanceInfo.Type, r.ResourceName, dangling)
		}
		text, _ = escapeConfigLiterals(literal)
		return text, true, nil
	}
	return "", false, nil
}

func joinPath(path, name string) string {
	if path == "" {
		return name
	}
	return path + "." + name
}

// escape protects API text. It also returns the first reference to a resource
// that is not in the output, unless the API returned that text itself.
func (c *referenceCheck) escape(text string, state map[string]string) (escaped, dangling string) {
	if !strings.Contains(text, "${") && !strings.Contains(text, "%{") {
		return text, ""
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
			known := marker == '$' && match != nil && c.isType(match[1])
			if known && c.addresses[match[1]+"."+match[2]] {
				continue
			}
			if known && !holdsText(state, "$"+match[0]) {
				return "", match[1] + "." + match[2]
			}
			out.WriteByte(marker)
		}
	}
	return out.String(), ""
}

func holdsText(state map[string]string, text string) bool {
	for _, value := range state {
		if strings.Contains(value, text) {
			return true
		}
	}
	return false
}
