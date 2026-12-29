// SPDX-License-Identifier: Apache-2.0

package datadog

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat"
)

// Each family uses one API inventory. Order determines the wildcard default.
// The two downtime APIs number the same downtimes differently, so those
// services never coexist.
var definitionFamilies = [][]string{
	{"dashboard", "dashboard_v2", "dashboard_json"},
	{"monitor", "monitor_json"},
	{"downtime_schedule", "downtime"},
	{"powerpack", "powerpack_v2"},
}

// These services list the same API, but never the same object. Each one belongs
// into a wildcard import.
var sharedInventories = [][]string{
	{"user", "service_account"},
}

// ownerFamily lists the services whose IDs must not overlap.
func ownerFamily(name string) []string {
	for _, family := range sharedInventories {
		if slices.Contains(family, name) {
			return family
		}
	}
	return definitionFamily(name)
}

func definitionFamily(name string) []string {
	for _, family := range definitionFamilies {
		if slices.Contains(family, name) {
			return family
		}
	}
	return nil
}

// WildcardServices narrows only wildcard discovery, not the list command or
// the provider catalog. A typed selection must never expand to an unfiltered
// copy of the same inventory under an alternative representation.
func WildcardServices(catalog, requested, excludes []string, filters []terraformutils.ResourceFilter) []string {
	for _, family := range definitionFamilies {
		var selected []string
		for _, f := range filters {
			name := strings.TrimPrefix(f.ServiceName, "datadog_")
			if slices.Contains(family, name) {
				selected = append(selected, name)
			}
		}
		if len(selected) == 0 {
			for _, name := range family {
				if slices.Contains(requested, name) && !slices.Contains(excludes, name) {
					selected = append(selected, name)
				}
			}
		}
		if len(selected) == 0 {
			for _, name := range family {
				if !slices.Contains(excludes, name) {
					selected = append(selected, name)
					break
				}
			}
		}
		catalog = slices.DeleteFunc(catalog, func(name string) bool {
			return slices.Contains(family, name) && !slices.Contains(selected, name)
		})
	}
	return catalog
}

// nil means list; a non-nil empty intersection must make no requests.
func definitionIDs(filters []terraformutils.ResourceFilter, name string) []string {
	family := definitionFamily(name)
	var ids []string
	var typed, selected bool
	for i := range filters {
		f := &filters[i]
		service := strings.TrimPrefix(f.ServiceName, "datadog_")
		if slices.Contains(family, service) {
			f.ServiceName = service // use the same selector in both cleanup passes
			typed = true
			selected = selected || service == name
		}
		if !f.IsApplicable(name) || f.FieldPath != "id" {
			continue
		}
		if ids == nil {
			ids = make([]string, 0, len(f.AcceptableValues))
			seen := make(map[string]bool, len(f.AcceptableValues))
			for _, id := range f.AcceptableValues {
				if !seen[id] {
					ids = append(ids, id)
					seen[id] = true
				}
			}
		} else {
			ids = slices.DeleteFunc(ids, func(id string) bool { return !slices.Contains(f.AcceptableValues, id) })
		}
	}
	if typed && !selected {
		return []string{}
	}
	return ids
}

var errDowntimeOwners = errors.New("datadog: downtime and downtime_schedule import the same downtimes; select one of them")

// ValidateImport rejects both downtime services. Their IDs differ for the same
// downtime, so a duplicate cannot be recognized after discovery.
func (*DatadogProvider) ValidateImport(resources []string) error {
	if slices.Contains(resources, "downtime") && slices.Contains(resources, "downtime_schedule") {
		return errDowntimeOwners
	}
	return nil
}

// publishesOwnID compares the ID with the state. Terraform publishes the typed
// state as it is. Older plans have only the flat one, which gets the ID if it has
// none.
func publishesOwnID(state *tfcompat.InstanceState) bool {
	if id, ok := state.Attributes["id"]; ok && id != state.ID {
		return false
	}
	if len(state.TypedAttributes) == 0 {
		return true
	}
	var typed struct {
		ID string `json:"id"`
	}
	return json.Unmarshal(state.TypedAttributes, &typed) == nil && typed.ID == state.ID
}

// ValidateImportPlan checks the refreshed identities, including edited plans.
// Different representations may coexist only for disjoint sets of IDs.
func (*DatadogProvider) ValidateImportPlan(services map[string][]terraformutils.Resource) error {
	type identity struct{ family, id string }
	owners := make(map[identity]string)
	downtimes := ""
	for service, rows := range services {
		for i := range rows {
			r := &rows[i]
			if r.InstanceInfo == nil || r.InstanceState == nil {
				continue // common plan validation reports incomplete rows
			}
			name := strings.TrimPrefix(r.InstanceInfo.Type, "datadog_")
			family := ownerFamily(name)
			if family == nil {
				continue
			}
			if name != service {
				return fmt.Errorf("datadog: %s must be imported under its own service", name)
			}
			if family[0] == "downtime_schedule" {
				if downtimes != "" && downtimes != name {
					return errDowntimeOwners
				}
				downtimes = name
			}
			if !publishesOwnID(r.InstanceState) {
				return fmt.Errorf("datadog: the state of a %s has another ID than the plan", name)
			}
			key := identity{family[0], r.InstanceState.ID}
			if old, exists := owners[key]; exists && old != name {
				return fmt.Errorf("datadog: %s and %s own the same %s; select one representation or filter by disjoint IDs", old, name, key.family)
			}
			owners[key] = name
		}
	}
	return nil
}
