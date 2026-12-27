// SPDX-License-Identifier: Apache-2.0

package terraformutils

import (
	"fmt"
	"log"
	"slices"
	"strings"

	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

// SkipResource reports an object that discovery must not import. An ID filter
// that names it is a request for this object, so the import fails instead.
// The reason must contain neither credentials nor text from a response.
func (s *Service) SkipResource(resourceType, id, reason string) error {
	return s.skipResource(resourceType, id, reason, false)
}

// SkipRefreshed reports and drops each refreshed resource of a type that
// unsafe selects. Services call it from PostConvertHook, before they link
// resources, because a provider can read a credential that discovery does not.
func (s *Service) SkipRefreshed(resourceType, reason string, unsafe func(*Resource) bool) error {
	kept := s.Resources[:0]
	for i := range s.Resources {
		r := s.Resources[i]
		if r.InstanceInfo.Type == resourceType && unsafe(&r) {
			// Filters have already run, and the provider can have replaced the
			// ID that they selected.
			if err := s.skipResource(resourceType, r.InstanceState.ID, reason, true); err != nil {
				return err
			}
			continue
		}
		kept = append(kept, r)
	}
	s.Resources = kept
	return nil
}

// HoldsAny selects resources with text at one of the argument paths. Unlike a
// report of generated values, it also counts text that looks like a reference.
func HoldsAny(paths ...string) func(*Resource) bool {
	return func(r *Resource) bool {
		return slices.ContainsFunc(paths, func(path string) bool {
			return slices.ContainsFunc(WalkAndGet(path, r.Item), func(value any) bool { return value != "" })
		})
	}
}

// RequestedByID reports whether an ID filter selected the refreshed resources
// of a type.
func (s *Service) RequestedByID(resourceType string) bool {
	kind := strings.TrimPrefix(resourceType, s.ProviderName+"_")
	return slices.ContainsFunc(s.Filter, func(filter ResourceFilter) bool {
		return filter.FieldPath == "id" && filter.AcceptableValues != nil && filter.IsApplicable(kind)
	})
}

func (s *Service) skipResource(resourceType, id, reason string, selected bool) error {
	kind := strings.TrimPrefix(resourceType, s.ProviderName+"_")
	exact := false
	for _, filter := range s.Filter {
		if filter.FieldPath != "id" || filter.AcceptableValues == nil || !filter.IsApplicable(kind) {
			continue
		}
		if !selected && !slices.Contains(filter.AcceptableValues, id) {
			return nil
		}
		exact = true
	}
	if exact {
		return importreport.Guidance(fmt.Sprintf("cannot import %s %q: %s", resourceType, id, reason))
	}
	log.Printf("Skipping %s %q: %s", resourceType, id, reason)
	return nil
}
