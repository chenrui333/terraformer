// SPDX-License-Identifier: Apache-2.0

package panos

import (
	"errors"
	"maps"

	"github.com/chenrui333/terraformer/terraformutils"
)

// The factory virtual wire owns trust and untrust. Require an explicit zone
// selector for these names, since a list of names cannot distinguish replacements.
func includeZone(name string, filters []terraformutils.ResourceFilter) bool {
	if name != "trust" && name != "untrust" {
		return true
	}
	for _, f := range filters {
		if f.ServiceName == "zone" && (f.FieldPath == "name" || f.FieldPath == "id") && len(f.AcceptableValues) != 0 {
			return true
		}
	}
	return false
}

type zoneFields struct {
	Network   map[string]any `json:"network"`
	DeviceACL map[string]any `json:"device_acl"`
	UserACL   map[string]any `json:"user_acl"`
}

func (zone zoneFields) restoreZone(item map[string]any) error {
	// ZoneResourceNetworkSchema requires exactly one mode. The flatmap loses
	// both an unassigned mode (layer3 = []) and the tunnel marker (tunnel = {}).
	modes := 0
	for _, key := range []string{"external", "layer2", "layer3", "tap", "tunnel", "virtual_wire"} {
		if zone.Network[key] != nil {
			modes++
		}
	}
	if modes != 1 {
		return errors.New("panos v2: expected exactly one zone network mode after refresh")
	}
	// Keep present-but-empty ACLs and member lists, not inactive null fields.
	restore := func(key string, value map[string]any) {
		if value != nil {
			maps.DeleteFunc(value, func(_ string, v any) bool { return v == nil })
			item[key] = value
		}
	}
	restore("network", zone.Network)
	restore("device_acl", zone.DeviceACL)
	restore("user_acl", zone.UserACL)
	return nil
}
