// SPDX-License-Identifier: Apache-2.0

package gcp

import (
	"slices"

	"github.com/chenrui333/terraformer/terraformutils"
)

// scopedName is the full name of an object that is unique only in its zone or
// location. The provider importers accept it too.
func scopedName(project, scope, place, collection, name string) string {
	return "projects/" + project + "/" + scope + "s/" + place + "/" + collection + "/" + name
}

// separateScopes gives objects of one type that share a name their full name
// as ID and add the scope to their address. Names that are unique in this
// import keep both. An ID filter can use the short or the full name of either.
// Call it before the initial cleanup, which merges equal IDs. The result holds
// the shared names.
func (s *GCPService) separateScopes(kind, scope, collection string) map[string]bool {
	fullName := func(r *terraformutils.Resource) string {
		attributes := r.InstanceState.Attributes
		return scopedName(attributes["project"], scope, attributes[scope], collection, attributes["name"])
	}
	owned := func(r *terraformutils.Resource) bool { return r.InstanceInfo.Type == "google_"+kind }
	first, shared := map[string]string{}, map[string]bool{}
	for i := range s.Resources {
		if r := &s.Resources[i]; owned(r) {
			name, place := r.InstanceState.Attributes["name"], r.InstanceState.Attributes[scope]
			if other, ok := first[name]; !ok {
				first[name] = place
			} else if other != place {
				shared[name] = true
			}
		}
	}
	for i := range s.Resources {
		r := &s.Resources[i]
		if attributes := r.InstanceState.Attributes; owned(r) && shared[attributes["name"]] {
			r.InstanceState.ID = fullName(r)
			rename(r, attributes[scope]+"/"+attributes["name"])
		}
	}
	for i := range s.Filter {
		filter := &s.Filter[i]
		if filter.FieldPath != "id" {
			continue
		}
		var ids []string
		for j := range s.Resources {
			r := &s.Resources[j]
			if owned(r) && filter.IsApplicable(r.ServiceName()) &&
				(slices.Contains(filter.AcceptableValues, r.InstanceState.Attributes["name"]) ||
					slices.Contains(filter.AcceptableValues, fullName(r))) {
				ids = append(ids, r.InstanceState.ID)
			}
		}
		filter.AcceptableValues = append(filter.AcceptableValues, ids...)
	}
	return shared
}

func rename(r *terraformutils.Resource, name string) {
	r.ResourceName = terraformutils.TfSanitize(name)
	r.InstanceInfo.Id = r.InstanceInfo.Type + "." + r.ResourceName
}
