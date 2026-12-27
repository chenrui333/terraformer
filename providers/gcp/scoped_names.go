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
// as ID. Names that are unique in this inventory keep the short ID. An ID
// filter can use the short or the full name of either. Call it before the
// initial cleanup, which merges equal IDs.
func (s *GCPService) separateScopes(kind, scope, collection string) {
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
		if owned(r) && shared[r.InstanceState.Attributes["name"]] {
			r.InstanceState.ID = fullName(r)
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
			if !owned(r) || !filter.IsApplicable(r.ServiceName()) {
				continue
			}
			for _, id := range []string{r.InstanceState.Attributes["name"], fullName(r)} {
				if slices.Contains(filter.AcceptableValues, id) {
					s.FoundID(id)
					ids = append(ids, r.InstanceState.ID)
				}
			}
		}
		filter.AcceptableValues = append(filter.AcceptableValues, ids...)
	}
}

// separateAddresses relabels every object that shares its address with another.
// Call it after filtering: an address that is unique in the output must stay
// as it is, or Terraform plans to replace the object in an existing state.
func (s *GCPService) separateAddresses(label func(attributes map[string]string) string) {
	owners, shared := map[string]string{}, map[string]bool{}
	for _, r := range s.Resources {
		address := r.InstanceInfo.Id
		if id, ok := owners[address]; !ok {
			owners[address] = r.InstanceState.ID
		} else if id != r.InstanceState.ID {
			shared[address] = true
		}
	}
	for i := range s.Resources {
		if r := &s.Resources[i]; shared[r.InstanceInfo.Id] {
			r.ResourceName = terraformutils.TfSanitize(label(r.InstanceState.Attributes))
			r.InstanceInfo.Id = r.InstanceInfo.Type + "." + r.ResourceName
		}
	}
}

func zonalLabel(attributes map[string]string) string {
	return attributes["zone"] + "/" + attributes["name"]
}
