// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/chenrui333/terraformer/terraformutils"
)

// checkCredentials applies the rules of an import, because a saved plan can be
// edited or come from another build of the same version.
func (plan *ImportPlan) checkCredentials() error {
	var filters []terraformutils.ResourceFilter
	for _, raw := range plan.Options.Filter {
		// Discovery and checkSelectors report invalid filters. Without them,
		// the check accepts less.
		if parsed, err := terraformutils.ParseFilter(raw); err == nil {
			filters = append(filters, parsed...)
		}
	}
	types := map[string]bool(nil)
	if len(filters) != 0 {
		types = terraformutils.ResourceTypes(slices.Collect(maps.Values(plan.ImportedResource))...)
	}
	if err := terraformutils.CheckFilters(plan.Provider, filters, types); err != nil {
		return err
	}
	return terraformutils.CheckCredentials(plan.ImportedResource, filters)
}

func checkSavedRow(r *terraformutils.Resource) error {
	kind := r.InstanceInfo.Type
	if strings.HasPrefix(kind, "panos_") {
		// V1 has no location. Its IDs are names, not an encoded JSON object.
		var identity map[string]any
		if r.InstanceState != nil {
			if data, err := base64.StdEncoding.DecodeString(r.InstanceState.ID); err == nil {
				_ = json.Unmarshal(data, &identity)
			}
		}
		if identity != nil || hasSavedValue(r, "location") {
			return fmt.Errorf("%s: v2 objects require a fresh import with --panos-v2; saved plans require v1", kind)
		}
	}
	switch kind {
	case "azurerm_storage_container":
		if r.InstanceState != nil && strings.HasPrefix(strings.ToLower(r.InstanceState.ID), "https://") {
			return fmt.Errorf("%s now uses an ARM resource ID; regenerate the plan instead of renaming state", kind)
		}
	case "vault_ad_secret_backend", "vault_rabbitmq_secret_backend", "vault_pki_secret_backend", "vault_ad_secret_backend_role":
		return fmt.Errorf("%s changed ownership; regenerate the plan for the mount or AD role and reconcile old state", kind)
	}
	return nil
}

func hasSavedValue(r *terraformutils.Resource, field string) bool {
	for _, values := range []map[string]any{r.Item, r.AdditionalFields} {
		if v := values[field]; v != nil && v != "" {
			return true
		}
	}
	s := r.InstanceState
	if s == nil {
		return false
	}
	if s.Attributes[field] != "" {
		return true
	}
	if len(s.TypedAttributes) == 0 {
		return false
	}
	var attrs map[string]json.RawMessage
	if json.Unmarshal(s.TypedAttributes, &attrs) != nil {
		return true
	}
	switch string(attrs[field]) {
	case "", "null", `""`:
		return false
	}
	return true
}
