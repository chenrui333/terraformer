// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"slices"
	"strconv"
	"strings"

	"github.com/chenrui333/terraformer/terraformutils"
)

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
