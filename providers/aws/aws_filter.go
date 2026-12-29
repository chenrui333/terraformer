// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"slices"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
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

// A typed filter for one resource of a service narrows discovery to that type.
// Global filters still need the full inventory for post-refresh matching.
func awsWantsTypes(filters []terraformutils.ResourceFilter, prefix string, types ...string) bool {
	typed := false
	for _, f := range filters {
		name := normalizeAWSFilterServiceName(f.ServiceName)
		if name == "" || slices.Contains(types, name) {
			return true
		}
		typed = typed || strings.HasPrefix(name, prefix)
	}
	return !typed
}

// Skip reads below a parent that no selected child can belong to. Children
// are selected by the parent field or by an import ID that starts with it.
func awsParentFilterAllows(filters []terraformutils.ResourceFilter, kind, field, parent string) bool {
	for _, f := range filters {
		if !f.IsApplicable(kind) || f.AcceptableValues == nil {
			continue
		}
		if f.FieldPath != field && (f.FieldPath != "id" || f.ServiceName != kind) {
			continue
		}
		if !slices.ContainsFunc(f.AcceptableValues, func(value string) bool {
			id, _, composite := strings.Cut(value, "/")
			return f.FieldPath == field && value == parent || f.FieldPath == "id" && (!composite || id == parent)
		}) {
			return false
		}
	}
	return true
}

// Unlike the default cleanup this never removes duplicates by provider ID.
// Use it where that ID is only unique below a parent, such as a stage name.
func awsFilterResources(filters []terraformutils.ResourceFilter, resources []terraformutils.Resource, initial bool) []terraformutils.Resource {
	return slices.DeleteFunc(resources, func(r terraformutils.Resource) bool {
		return slices.ContainsFunc(filters, func(f terraformutils.ResourceFilter) bool {
			return (f.FieldPath == "id") == initial && !f.Filter(r)
		})
	})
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

// awsTagFilters lets EC2 select objects by tag.
func awsTagFilters(filters []terraformutils.ResourceFilter, kind string) []ec2types.Filter {
	var tags []ec2types.Filter
	for _, filter := range filters {
		tag, ok := strings.CutPrefix(filter.FieldPath, "tags.")
		switch {
		case !ok || !filter.IsApplicable(kind):
		case filter.AcceptableValues == nil:
			tags = append(tags, ec2types.Filter{Name: aws.String("tag-key"), Values: []string{tag}})
		default:
			tags = append(tags, ec2types.Filter{Name: aws.String("tag:" + tag), Values: filter.AcceptableValues})
		}
	}
	return tags
}

// awsTagsMatch applies the tag filters to an object of a list, as the cleanup
// does after the refresh.
func awsTagsMatch(filters []terraformutils.ResourceFilter, kind string, tags []ec2types.Tag) bool {
	return !slices.ContainsFunc(filters, func(filter terraformutils.ResourceFilter) bool {
		key, ok := strings.CutPrefix(filter.FieldPath, "tags.")
		return ok && filter.IsApplicable(kind) && !slices.ContainsFunc(tags, func(tag ec2types.Tag) bool {
			return aws.ToString(tag.Key) == key && (filter.AcceptableValues == nil || slices.Contains(filter.AcceptableValues, aws.ToString(tag.Value)))
		})
	})
}
