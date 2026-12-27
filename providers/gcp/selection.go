// SPDX-License-Identifier: Apache-2.0

package gcp

import (
	"errors"
	"fmt"
	"log"
	"net/http"
	"slices"
	"strings"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
	"google.golang.org/api/googleapi"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// A typed filter selects only its own siblings within this service. Filters
// for another service can be present in the same import command.
func (s *GCPService) selects(kind string, siblings ...string) bool {
	selected := true
	for _, filter := range s.Filter {
		t := strings.TrimPrefix(filter.ServiceName, "google_")
		if t == kind {
			return true
		}
		if slices.Contains(siblings, t) {
			selected = false
		}
	}
	return selected
}

// Match FilterCleanup's AND across filters and OR within one value list.
// nil means unbounded; an empty intersection must not become a list call.
func (s *GCPService) values(kind, field string) []string {
	var values []string
	for _, filter := range s.Filter {
		if filter.FieldPath != field || filter.AcceptableValues == nil ||
			(filter.ServiceName != "" && strings.TrimPrefix(filter.ServiceName, "google_") != kind) {
			continue
		}
		if values == nil {
			values = make([]string, 0, len(filter.AcceptableValues))
			for _, value := range filter.AcceptableValues {
				if !slices.Contains(values, value) {
					values = append(values, value)
				}
			}
		} else {
			values = slices.DeleteFunc(values, func(v string) bool { return !slices.Contains(filter.AcceptableValues, v) })
		}
	}
	return values
}

func matchesValue(values []string, value string) bool {
	return values == nil || slices.Contains(values, value)
}

func resourceSegment(value string) bool {
	return value != "" && value != "." && value != ".." && !strings.ContainsAny(value, `/\`)
}

// typed reports whether a filter for this exact kind restricts any field.
// An untyped value can belong to a sibling, so it never identifies an object.
func (s *GCPService) typed(kind string, fields ...string) bool {
	return slices.ContainsFunc(s.Filter, func(f terraformutils.ResourceFilter) bool {
		return strings.TrimPrefix(f.ServiceName, "google_") == kind && f.AcceptableValues != nil && slices.Contains(fields, f.FieldPath)
	})
}

// selected applies the filters known before refresh, typed or not, so that
// an object which would be dropped later cannot fail the import first.
func (s *GCPService) selected(kind, id, field, value string) bool {
	return matchesValue(s.values(kind, "id"), id) && matchesValue(s.values(kind, field), value)
}

// absent reports whether a failed GET means that the selected name is not in
// this scope. An ID containing the scope (prefix) must exist there.
func (s *GCPService) absent(kind, prefix, name string, err error) bool {
	if prefix != "" && s.values(kind, "id") != nil {
		return false
	}
	apiErr, ok := errors.AsType[*googleapi.Error](err)
	if status.Code(err) != codes.NotFound && (!ok || apiErr.Code != http.StatusNotFound) {
		return false
	}
	log.Printf("No google_%s %q in this project or region", kind, name)
	return true
}

// ineligible logs and counts an object that Terraform cannot own, and fails if
// a typed filter asked for it. The detail must not contain text from an API
// response.
func (s *GCPService) ineligible(reason importreport.Reason, kind, name, detail string, explicit bool) error {
	err := refuse(reason, kind, name, detail, explicit)
	if err == nil {
		// IDs can be longer than the names that errors show.
		ids := s.values(kind, "id")
		if i := slices.IndexFunc(ids, func(id string) bool { return id == name || strings.HasSuffix(id, "/"+name) }); i >= 0 {
			s.CountNamed(reason, "google_"+kind, ids[i])
		} else {
			s.CountObjects(reason, "google_"+kind, 1)
		}
	}
	return err
}

// ineligibleList is ineligible for all objects of a parent, which are unread.
func (s *GCPService) ineligibleList(reason importreport.Reason, kind, parent, detail string, explicit bool) error {
	err := refuse(reason, kind, parent+":*", detail, explicit)
	if err == nil {
		s.CountUnread(reason, "google_"+kind)
	}
	return err
}

func refuse(reason importreport.Reason, kind, name, detail string, explicit bool) error {
	if explicit {
		return importreport.WithReason(reason, importreport.Guidance(fmt.Sprintf("selected google_%s %q cannot be imported: %s", kind, name, detail)))
	}
	log.Printf("Skipping google_%s %q: %s", kind, name, detail)
	return nil
}

// unsettled fails the import. Omitting an object that is only changing state
// would make Terraform plan to destroy it.
func unsettled(kind, name string) error {
	return importreport.WithReason(importreport.ReasonNotReady, importreport.Guidance(fmt.Sprintf("google_%s %q is still changing state; retry the import later", kind, name)))
}

// Strip only the current scope. A foreign ID must never trigger a GET in
// either project, or a fallback to scanning the whole collection. nil means
// that no typed filter names the objects, so the collection must be listed.
func (s *GCPService) exactNames(kind, prefix, field string) []string {
	if !s.typed(kind, "id", field) {
		return nil
	}
	ids, names := s.values(kind, "id"), s.values(kind, field)
	if ids == nil {
		return slices.DeleteFunc(names, func(name string) bool { return !resourceSegment(name) })
	}
	out := ids[:0]
	for _, id := range ids {
		if name, ok := strings.CutPrefix(id, prefix); ok && resourceSegment(name) && matchesValue(names, name) {
			out = append(out, name)
		}
	}
	return out
}
