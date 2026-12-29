// SPDX-License-Identifier: Apache-2.0

package terraformutils

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/chenrui333/terraformer/internal/credentials"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

// ApplyCredentialRules leaves out what must not reach configuration, state or
// a saved plan. It runs before PostConvertHook, so hooks cannot link to a
// skipped resource. CheckCredentials repeats the same rules on publication.
func (s *Service) ApplyCredentialRules() error {
	kept := s.Resources[:0]
	for i := range s.Resources {
		r := s.Resources[i]
		rule := credentials.For(r.InstanceInfo.Type)
		if rule.Applies() {
			unsafe, _, err := r.credentialFindings(rule)
			if err != nil {
				return err
			}
			if unsafe && (!rule.OnRequest() || !requestedID(s.Filter, &r)) {
				// Filters have already run, and the provider can have replaced
				// the ID that they selected.
				if err := s.skipResource(importreport.ReasonCredential, r.InstanceInfo.Type, r.publicID(rule), rule.Reason(), true); err != nil {
					return err
				}
				continue
			}
			if err := r.RemoveAttribute(rule.Cleared()...); err != nil {
				return fmt.Errorf("clear %s: %w", r.InstanceInfo.Type, err)
			}
		}
		kept = append(kept, r)
	}
	clear(s.Resources[len(kept):])
	s.Resources = kept
	return nil
}

// CheckCredentials refuses resources that ApplyCredentialRules would skip or
// change. Saved plans can be edited, or come from another build. The filters
// are those of the import. The error never has a value from the resource.
func CheckCredentials(services map[string][]Resource, filters []ResourceFilter) error {
	for _, name := range slices.Sorted(maps.Keys(services)) {
		for i := range services[name] {
			r := &services[name][i]
			if r.InstanceInfo == nil || r.InstanceState == nil {
				continue // The common inventory validator reports these.
			}
			rule := credentials.For(r.InstanceInfo.Type)
			if !rule.Applies() {
				continue
			}
			unsafe, uncleared, err := r.credentialFindings(rule)
			if err != nil {
				return fmt.Errorf("invalid %s in service %q at index %d; regenerate the plan", r.InstanceInfo.Type, name, i)
			}
			reason := ""
			switch {
			case unsafe && (!rule.OnRequest() || !requestedID(filters, r)):
				reason = rule.Reason()
			case uncleared:
				reason = "it holds a credential that an import leaves out"
			default:
				continue
			}
			return importreport.WithReason(importreport.ReasonCredential, importreport.Guidance(fmt.Sprintf(
				"cannot publish %s %q: %s; secure any saved plan, and regenerate it in a new output directory", r.InstanceInfo.Type, r.publicID(rule), reason)))
		}
	}
	return nil
}

// CheckFilters refuses a filter whose value is a credential, because plans
// store the filters of an import. Types that a filter does not name count if
// they were discovered, or if the name of the field is clear. The error never
// has the value.
func CheckFilters(provider string, filters []ResourceFilter, discovered map[string]bool) error {
	refuse := func(text string) error {
		return importreport.WithReason(importreport.ReasonOperatorInput, importreport.Guidance(text))
	}
	prefix := strings.TrimSuffix(provider, "-beta") + "_"
	for _, filter := range filters {
		if slices.ContainsFunc(filter.AcceptableValues, credentials.Known) {
			return refuse("a filter value has a credential, and plans store filters; filter by another field")
		}
		if filter.FieldPath == "id" || len(filter.AcceptableValues) == 0 {
			continue
		}
		kinds := []string{prefix + strings.TrimPrefix(filter.ServiceName, prefix)}
		if filter.ServiceName == "" {
			clearName := credentials.Named(filter.FieldPath)
			kinds = slices.DeleteFunc(credentials.Kinds(), func(kind string) bool {
				return !strings.HasPrefix(kind, prefix) || !clearName && !discovered[kind]
			})
		}
		for _, kind := range kinds {
			rule := credentials.For(kind)
			if rule != nil && slices.ContainsFunc(filter.AcceptableValues, func(value string) bool { return rule.Credential(filter.FieldPath, value) }) {
				return refuse(fmt.Sprintf(
					"cannot filter %s by %s: it is a credential, and plans store filters; filter by another field", kind, filter.FieldPath))
			}
		}
	}
	return nil
}

// ResourceTypes collects the types of resources for CheckFilters.
func ResourceTypes(services ...[]Resource) map[string]bool {
	types := make(map[string]bool)
	for _, resources := range services {
		for i := range resources {
			if info := resources[i].InstanceInfo; info != nil {
				types[info.Type] = true
			}
		}
	}
	return types
}

func (r *Resource) credentialFindings(rule *credentials.Rule) (unsafe, uncleared bool, err error) {
	views, err := credentials.Views(r.InstanceState.Attributes, r.InstanceState.TypedAttributes, r.Item, r.AdditionalFields)
	if err != nil {
		return false, false, fmt.Errorf("decode %s", r.InstanceInfo.Type)
	}
	if rule.SecretID() {
		views = append(views, map[string]any{"id": r.InstanceState.ID})
	}
	return slices.ContainsFunc(views, rule.Unsafe), slices.ContainsFunc(views, rule.Uncleared), nil
}

// publicID identifies a resource in messages. Some IDs are credentials.
func (r *Resource) publicID(rule *credentials.Rule) string {
	if rule.SecretID() {
		return "(hidden)"
	}
	return r.InstanceState.ID
}

func requestedID(filters []ResourceFilter, r *Resource) bool {
	return slices.ContainsFunc(filters, func(filter ResourceFilter) bool {
		_, short, _ := strings.Cut(r.InstanceInfo.Type, "_")
		return filter.FieldPath == "id" && (filter.IsApplicable(short) || filter.IsApplicable(r.InstanceInfo.Type)) && slices.Contains(filter.AcceptableValues, r.InstanceState.ID)
	})
}
