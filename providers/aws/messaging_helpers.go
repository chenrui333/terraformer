// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/chenrui333/terraformer/terraformutils"
)

var (
	uuidPattern                = regexp.MustCompile(`(?i)[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)
	credentialParameterPattern = regexp.MustCompile(`(?i)auth|token|secret|passw|signature|credential|cookie|session|(api|access|routing|integration|subscription|function)[-_.]?key|^(key|code|sig)$`)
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

// awsParentIDAllowed applies ID filters before reading a parent's children.
// An untyped filter may instead name a child, whose ID extends the parent's.
func awsParentIDAllowed(filters []terraformutils.ResourceFilter, kind, id string, separators ...string) bool {
	for _, filter := range filters {
		if filter.FieldPath != "id" || filter.AcceptableValues == nil || !filter.IsApplicable(kind) {
			continue
		}
		if !slices.ContainsFunc(filter.AcceptableValues, func(value string) bool {
			return value == id || filter.ServiceName == "" && slices.ContainsFunc(separators, func(separator string) bool {
				return strings.HasPrefix(value, id+separator)
			})
		}) {
			return false
		}
	}
	return true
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
