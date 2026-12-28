// SPDX-License-Identifier: Apache-2.0

package terraformutils

import (
	"fmt"
	"log"
	"slices"
	"strings"

	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

// CollectSkips selects where the service reports what it leaves out.
func (s *Service) CollectSkips(skips *importreport.Skips) { s.skips = skips }

// CountSkipped reports an object that discovery saw and left out, without a log
// message. An ID filter that does not name the object excludes it already, so
// it is not counted. One that names it makes the import incomplete, whatever
// the reason is. Use the full Terraform type.
func (s *Service) CountSkipped(reason importreport.Reason, resourceType, id string) {
	excluded, exact := s.matchesID(resourceType, id)
	switch {
	case excluded:
	case exact:
		s.CountNamed(reason, resourceType, id)
	default:
		s.CountObjects(reason, resourceType, 1)
	}
}

// CountNamed is CountSkipped for services with their own form of ID, which know
// that an ID filter names the object. The ID is the value of the filter.
func (s *Service) CountNamed(reason importreport.Reason, resourceType, id string) {
	s.skips.Name(id) // skipped, not missing
	s.skips.Add(importreport.Skip{Reason: reason, Type: resourceType, Objects: 1, Requested: true})
}

// FoundID says that an object answers to this value of an ID filter, which is
// not the ID that the object has here.
func (s *Service) FoundID(id string) { s.skips.Name(id) }

// CountObjects is CountSkipped for objects that match the filters or have no
// known ID.
func (s *Service) CountObjects(reason importreport.Reason, resourceType string, n int) {
	s.skips.Add(importreport.Skip{Reason: reason, Type: resourceType, Objects: n})
}

// CountUnread reports a list that discovery could not read, for example
// because access was denied. Do not call it for a list that was read and is
// empty, or if filters exclude the type.
func (s *Service) CountUnread(reason importreport.Reason, resourceType string) {
	s.skips.Add(importreport.Skip{Reason: reason, Type: resourceType, Lists: 1})
}

// CountUnselected reports a list that discovery did not ask for, because it
// needs a filter or an option from the user. Use CountUnread for a list that
// failed: a user can accept this one with --strict-accept.
func (s *Service) CountUnselected(resourceType string) {
	s.skips.Add(importreport.Skip{Reason: importreport.ReasonOperatorInput, Type: resourceType, Unselected: 1})
}

// CountFiltered explains a drop that LossCheck cannot, because a filter on one
// type also excludes another one.
func (s *Service) CountFiltered(resourceType string, n int) { s.skips.Filtered(resourceType, n) }

// SkipResource reports an object that discovery must not import. An ID filter
// that names it is a request for this object, so the import fails instead.
// The detail must contain neither credentials nor text from a response.
func (s *Service) SkipResource(reason importreport.Reason, resourceType, id, detail string) error {
	return s.skipResource(reason, resourceType, id, detail, false)
}

// SkipRefreshed reports and drops each refreshed resource of a type that
// unsafe selects. Services call it from PostConvertHook, before they link
// resources. ApplyCredentialRules has already dropped those with a credential.
func (s *Service) SkipRefreshed(reason importreport.Reason, resourceType, detail string, unsafe func(*Resource) bool) error {
	kept := s.Resources[:0]
	for i := range s.Resources {
		r := s.Resources[i]
		if r.InstanceInfo.Type == resourceType && unsafe(&r) {
			// Filters have already run, and the provider can have replaced the
			// ID that they selected.
			if err := s.skipResource(reason, resourceType, r.InstanceState.ID, detail, true); err != nil {
				return err
			}
			continue
		}
		kept = append(kept, r)
	}
	s.Resources = kept
	return nil
}

// RequestedByID reports whether an ID filter selected the refreshed resources
// of a type.
func (s *Service) RequestedByID(resourceType string) bool {
	kind := strings.TrimPrefix(resourceType, s.ProviderName+"_")
	return slices.ContainsFunc(s.Filter, func(filter ResourceFilter) bool {
		return filter.FieldPath == "id" && filter.AcceptableValues != nil && filter.IsApplicable(kind)
	})
}

func (s *Service) skipResource(reason importreport.Reason, resourceType, id, detail string, selected bool) error {
	excluded, exact := s.matchesID(resourceType, id)
	if excluded && !selected {
		return nil
	}
	if exact {
		return importreport.WithReason(reason, importreport.Guidance(fmt.Sprintf("cannot import %s %q: %s", resourceType, id, detail)))
	}
	log.Printf("Skipping %s %q: %s", resourceType, id, detail)
	s.CountObjects(reason, resourceType, 1)
	return nil
}

// matchesID compares an object with the ID filters for its type. Both results
// are false if there are none.
func (s *Service) matchesID(resourceType, id string) (excluded, exact bool) {
	kind := strings.TrimPrefix(resourceType, s.ProviderName+"_")
	for _, filter := range s.Filter {
		if filter.FieldPath != "id" || filter.AcceptableValues == nil || !filter.IsApplicable(kind) {
			continue
		}
		exact = true
		if !slices.Contains(filter.AcceptableValues, id) {
			excluded = true
		}
	}
	return excluded, exact
}
