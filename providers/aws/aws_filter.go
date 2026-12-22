// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"slices"
	"strings"

	"github.com/chenrui333/terraformer/terraformutils"
)

// Direct reads must satisfy every applicable filter, not just one of them.
// A global filter can narrow a typed lookup, but must not initiate requests
// for arbitrary IDs across unrelated services. Nil means use list discovery;
// a non-nil empty set means no request can match.
func awsLookupValues(filters []terraformutils.ResourceFilter, kind string, fields ...string) map[string]bool {
	var values map[string]bool
	typed := false
	for _, f := range filters {
		if !f.IsApplicable(kind) || !slices.Contains(fields, f.FieldPath) || f.AcceptableValues == nil {
			continue
		}
		typed = typed || f.ServiceName == kind
		if values == nil {
			values = make(map[string]bool, len(f.AcceptableValues))
			for _, value := range f.AcceptableValues {
				if value != "" {
					values[value] = true
				}
			}
			continue
		}
		for value := range values {
			if !slices.Contains(f.AcceptableValues, value) {
				delete(values, value)
			}
		}
	}
	if !typed && slices.Contains(fields, "id") {
		return nil
	}
	return values
}

func awsTypedIDFilterValues(filters []terraformutils.ResourceFilter, serviceName string) map[string]bool {
	return awsTypedFilterValues(filters, serviceName, "id")
}

func awsTypedFilterValues(filters []terraformutils.ResourceFilter, serviceName, fieldPath string) map[string]bool {
	serviceName = strings.TrimPrefix(serviceName, "aws_")
	values := map[string]bool{}
	for _, filter := range filters {
		if filter.FieldPath != fieldPath || filter.ServiceName != serviceName || len(filter.AcceptableValues) == 0 {
			continue
		}
		for _, value := range filter.AcceptableValues {
			if value != "" {
				values[value] = true
			}
		}
	}
	if len(values) == 0 {
		return nil
	}
	return values
}

func awsHasTypedFilter(filters []terraformutils.ResourceFilter, serviceName string) bool {
	serviceName = strings.TrimPrefix(serviceName, "aws_")
	for _, filter := range filters {
		if filter.ServiceName == serviceName {
			return true
		}
	}
	return false
}

func awsHasTypedNonIDFilter(filters []terraformutils.ResourceFilter, serviceName string) bool {
	serviceName = strings.TrimPrefix(serviceName, "aws_")
	for _, filter := range filters {
		if filter.ServiceName == serviceName && filter.FieldPath != "id" {
			return true
		}
	}
	return false
}

func awsHasApplicableNonIDFilter(filters []terraformutils.ResourceFilter, serviceName string) bool {
	serviceName = strings.TrimPrefix(serviceName, "aws_")
	for _, filter := range filters {
		if filter.FieldPath != "id" && filter.IsApplicable(serviceName) {
			return true
		}
	}
	return false
}

func awsHasApplicableFilter(filters []terraformutils.ResourceFilter, serviceName string) bool {
	serviceName = strings.TrimPrefix(serviceName, "aws_")
	for _, filter := range filters {
		if filter.IsApplicable(serviceName) {
			return true
		}
	}
	return false
}

// awsIDFiltersMatch reports whether every ID filter applicable to kind accepts
// an ID for which match is true. Child reads use it when a parent already
// determines the only IDs its children can have.
func awsIDFiltersMatch(filters []terraformutils.ResourceFilter, kind string, match func(string) bool) bool {
	for _, f := range filters {
		if f.FieldPath == "id" && f.IsApplicable(kind) && !slices.ContainsFunc(f.AcceptableValues, match) {
			return false
		}
	}
	return true
}

func awsIDFilterAllows(values map[string]bool, value string) bool {
	return len(values) == 0 || values[value]
}

func awsMergeIDFilterValues(filters ...map[string]bool) map[string]bool {
	values := map[string]bool{}
	for _, filter := range filters {
		for value := range filter {
			values[value] = true
		}
	}
	if len(values) == 0 {
		return nil
	}
	return values
}
