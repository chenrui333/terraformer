// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"net/url"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/chenrui333/terraformer/internal/lazyregexp"
	"github.com/chenrui333/terraformer/terraformutils"
)

var (
	uuidPattern                = lazyregexp.New(`(?i)[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)
	credentialParameterPattern = lazyregexp.New(`(?i)auth|token|secret|passw|signature|credential|cookie|session|(api|access|routing|integration|subscription|function)[-_.]?key|^(key|code|sig)$`)
)

// endpointMayContainSecret recognizes the places webhook endpoints carry
// credentials: userinfo, the query, and opaque path segments such as
// integration keys. Callers must not log the endpoint.
func endpointMayContainSecret(endpoint string) bool {
	u, err := url.Parse(endpoint)
	if err != nil || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || uuidPattern.MatchString(u.Path) {
		return true
	}
	return slices.ContainsFunc(strings.Split(u.Path, "/"), opaquePathSegment)
}

func opaquePathSegment(segment string) bool {
	words := strings.FieldsFunc(segment, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	for _, word := range words {
		if len(word) >= 16 && strings.ContainsFunc(word, unicode.IsDigit) {
			return true
		}
	}
	return len(segment) >= 20 && strings.ContainsFunc(segment, unicode.IsDigit) &&
		strings.ContainsFunc(segment, unicode.IsUpper) && strings.ContainsFunc(segment, unicode.IsLower)
}

func httpParameterMayBeSecret(name string) bool {
	return credentialParameterPattern.MatchString(name)
}

// deleteZeroArguments removes unset integers that the provider reads as zero
// but rejects in configuration. State keeps them.
func deleteZeroArguments(item map[string]interface{}, names ...string) {
	for _, name := range names {
		if item[name] == "0" {
			delete(item, name)
		}
	}
}

func nestedBlocks(item map[string]interface{}, name string) []map[string]interface{} {
	values, _ := item[name].([]interface{})
	var blocks []map[string]interface{}
	for _, value := range values {
		if block, ok := value.(map[string]interface{}); ok {
			blocks = append(blocks, block)
		}
	}
	return blocks
}

// selectAWSParent applies ID filters before reading a parent's children. Load
// is false when no filter can match the parent or a child. Self is false when
// only a typed child filter reaches the parent: its other children are not
// selected. Child IDs equal the parent's or extend it with a separator.
func selectAWSParent(filters []terraformutils.ResourceFilter, kind, childPrefix, id string, separators ...string) (load, self bool) {
	names := func(value string) bool {
		return value == id || slices.ContainsFunc(separators, func(separator string) bool {
			return strings.HasPrefix(value, id+separator)
		})
	}
	self = true
	for _, filter := range filters {
		if filter.FieldPath != "id" || filter.AcceptableValues == nil {
			continue
		}
		switch filter.ServiceName {
		case "": // Applies to every resource, including children.
			if !slices.ContainsFunc(filter.AcceptableValues, names) {
				return false, false
			}
		case kind:
			self = self && slices.Contains(filter.AcceptableValues, id)
		}
	}
	return self || slices.ContainsFunc(filters, func(filter terraformutils.ResourceFilter) bool {
		// Only the child can answer a filter on another field.
		return strings.HasPrefix(filter.ServiceName, childPrefix) &&
			(filter.FieldPath != "id" || slices.ContainsFunc(filter.AcceptableValues, names))
	}), self
}

// keepAWSFilteredTypes drops children that no typed filter selects from a
// parent that was read only for another child.
func keepAWSFilteredTypes(filters []terraformutils.ResourceFilter, resources []terraformutils.Resource) []terraformutils.Resource {
	return slices.DeleteFunc(resources, func(r terraformutils.Resource) bool {
		return !awsHasTypedFilter(filters, r.InstanceInfo.Type)
	})
}

func resourceNameWithLengthPrefixes(parts ...string) string {
	var name strings.Builder
	for _, part := range parts {
		if part == "" {
			continue
		}
		if name.Len() > 0 {
			name.WriteString("_")
		}
		name.WriteString(strconv.Itoa(len(part)))
		name.WriteString("_")
		name.WriteString(part)
	}
	return name.String()
}

func stringSliceToInterfaceSlice(values []string) []interface{} {
	result := make([]interface{}, 0, len(values))
	for _, value := range values {
		if value != "" {
			result = append(result, value)
		}
	}
	return result
}
