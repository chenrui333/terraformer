// SPDX-License-Identifier: Apache-2.0

package panos

import (
	"errors"
	"fmt"
	"strings"

	"github.com/PaloAltoNetworks/pango"
	"github.com/PaloAltoNetworks/pango/util"
)

const localDevice = "localhost.localdomain"

// Every import selects one location. The provider keeps policy objects in a
// vsys or device group, and network configuration in a device or a template.
type objectLocation struct {
	kind string
	name string
}

type locationScope uint8

const (
	vsysScope locationScope = 1 << iota
	groupScope
	networkScope
)

func (l objectLocation) scope() locationScope {
	switch l.kind {
	case "vsys":
		return vsysScope
	case "device_group":
		return groupScope
	case "ngfw", "template", "template_stack":
		return networkScope
	}
	return 0
}

func (s locationScope) flags() string {
	var flags []string
	if s&vsysScope != 0 {
		flags = append(flags, "a firewall --vsys")
	}
	if s&groupScope != 0 {
		flags = append(flags, "a Panorama --device-group")
	}
	if s&networkScope != 0 {
		flags = append(flags, "--ngfw, --template or --template-stack")
	}
	return strings.Join(flags, " or ")
}

func (l objectLocation) object() map[string]any {
	switch {
	case l.kind == "ngfw":
		return map[string]any{"ngfw": map[string]any{"ngfw_device": localDevice}}
	case l.scope() == networkScope:
		return map[string]any{l.kind: map[string]any{"name": l.name, "panorama_device": localDevice, "ngfw_device": localDevice}}
	case l.name == "shared":
		return map[string]any{"shared": map[string]any{}}
	case l.kind == "device_group":
		return map[string]any{l.kind: map[string]any{"name": l.name, "panorama_device": localDevice}}
	}
	return map[string]any{l.kind: map[string]any{"name": l.name, "ngfw_device": localDevice}}
}

func (l objectLocation) path() []string {
	device := []string{"config", "devices", util.AsEntryXpath([]string{localDevice})}
	switch l.kind {
	case "ngfw":
		return device
	case "template", "template_stack":
		return append(append(device, strings.ReplaceAll(l.kind, "_", "-"), util.AsEntryXpath([]string{l.name})), device...)
	case "device_group":
		return util.DeviceGroupXpathPrefix(l.name)
	}
	return util.VsysXpathPrefix(l.name)
}

func (l objectLocation) checkModel(model string) error {
	panorama := model == "Panorama" || strings.HasPrefix(model, "M-")
	switch {
	case model == "":
		return guidance("missing device model")
	case panorama && (l.kind == "vsys" || l.kind == "ngfw"):
		return guidance("Panorama requires --device-group, --template or --template-stack")
	case !panorama && l.kind != "vsys" && l.kind != "ngfw":
		return guidance("a firewall requires --vsys or --ngfw")
	}
	return nil
}

// A device returns code 7 both for a category without objects and for a scope
// that does not exist. Only the former is an empty inventory.
func (l objectLocation) verify(client *pango.Client) error {
	if l.kind == "ngfw" || l.kind == "device_group" && l.name == "shared" {
		return nil
	}
	container := strings.ReplaceAll(l.kind, "_", "-")
	path := []string{"config", "devices", util.AsEntryXpath([]string{localDevice}), container, "entry", "@name"}
	entries, err := listEntries[objectEntry](client, path, container)
	if err != nil && !notFound(err) {
		return err
	}
	for i := range entries {
		if entries[i].Name == l.name {
			return nil
		}
	}
	return guidance("the selected %s %q does not exist", strings.ReplaceAll(l.kind, "_", " "), l.name)
}

type v2Object struct {
	kind, xpath string
	scope       locationScope
	// Shared type names also exist in the v1 inventory, with scope:name IDs.
	shared bool
	config *configFamily
}

// configFamily describes an object converted from the complete typed state.
type configFamily struct {
	// Entries of the resource below each parent entry.
	child string
	// The vsys import list for the interface or router. The provider stores
	// the membership in a template location and replaces the object if it differs.
	imports string
	// Paths, matched from the end, for which provider 2.0.15 has a default. If
	// the device does not set one, the provider plans to add it.
	defaults []string
}

const (
	policyScope = vsysScope | groupScope

	interfaceDefaults = `dad_attempts ddns_update_interval default_route_metric duid_type group_id hop_limit hostname
		interface_id ipv4_mss_adjustment ipv6_mss_adjustment lifetime link_duplex link_mtu link_speed link_state
		max_interval max_ports min_interval mode ns_interval poe_reserved_power port_priority preference
		preferred_lifetime prefix_len reachable_time retransmission_timer router_preference system_priority
		transmission_rate valid_lifetime`

	routeDefaults = "count failure_condition hold_time interval metric profile"

	routerDefaults = `address_family_identifier administrative_distances.ebgp administrative_distances.ibgp
		administrative_distances.rip advertise.metric advertise.type advertisement_interval as_format assert_interval
		candidate_rp.priority dead_counts decay_half_life_reachable decay_half_life_unreachable
		default_local_preference delete_intervals dr_priority expire_intervals export_nexthop gr_delay grace_period
		hash_seed hello_interval hold_time idle_hold_time import_nexthop instance_id interface.metric
		interface.priority interface.weight interval_seconds join_prune_interval keep_alive_interval local_port
		local_restart_time max_groups max_hold_time max_neighbor_restart_time max_paths max_peer_restart_time
		max_prefixes max_sources min_route_adv_interval mode multihop new_path_type open_delay_time ospf_ext ospf_int
		ospfv3_ext ospfv3_int peering_type profile query_interval reflector_client remote_port retransmit_interval
		robustness route_ageout_time route_table set_origin stale_route_time static static_ipv6 threshold
		transit_delay update_intervals version`
)

func config(defaults string) *configFamily {
	return &configFamily{defaults: strings.Fields(defaults)}
}

func imported(list, defaults string) *configFamily {
	return &configFamily{imports: list, defaults: strings.Fields(defaults)}
}

// The provider cannot address vulnerability, URL filtering, WildFire and log
// forwarding profiles or profile groups in a vsys, only on Panorama.
var v2Objects = map[string]v2Object{
	"addresses":          {"panos_address", "address", policyScope, false, nil},
	"address_groups":     {"panos_address_group", "address-group", policyScope, true, nil},
	"application_groups": {"panos_application_group", "application-group", policyScope, true, nil},
	"services":           {"panos_service", "service", policyScope, false, nil},
	"service_groups":     {"panos_service_group", "service-group", policyScope, true, nil},
	"tags":               {"panos_administrative_tag", "tag", policyScope, true, nil},
	"zones":              {"panos_zone", "zone", vsysScope, true, nil},

	"applications":            {"panos_application", "application", policyScope, false, config("scope")},
	"custom_url_categories":   {"panos_custom_url_category", "profiles/custom-url-category", policyScope, true, config("type")},
	"dynamic_user_groups":     {"panos_dynamic_user_group", "dynamic-user-group", policyScope, true, config("")},
	"schedules":               {"panos_schedule", "schedule", policyScope, false, config("")},
	"external_dynamic_lists":  {"panos_external_dynamic_list", "external-list", policyScope, false, config("at certificate_profile domain.url imei.url imsi.url ip.url url.url")},
	"antivirus_profiles":      {"panos_antivirus_security_profile", "profiles/virus", policyScope, true, config("application_exceptions.action decoders.action ml_action wildfire_action")},
	"anti_spyware_profiles":   {"panos_anti_spyware_security_profile", "profiles/spyware", policyScope, true, config("any category dns_security_categories.action https inline_policy_action ipv4_address ipv6_address log_level packet_capture svcb threat_name")},
	"file_blocking_profiles":  {"panos_file_blocking_security_profile", "profiles/file-blocking", policyScope, true, config("action")},
	"vulnerability_profiles":  {"panos_vulnerability_security_profile", "profiles/vulnerability", groupScope, true, config("category host inline_policy_action packet_capture threat_name")},
	"url_filtering_profiles":  {"panos_url_filtering_security_profile", "profiles/url-filtering", groupScope, true, config("log_severity")},
	"wildfire_profiles":       {"panos_wildfire_analysis_security_profile", "profiles/wildfire-analysis", groupScope, true, config("analysis")},
	"security_profile_groups": {"panos_security_profile_group", "profile-group", groupScope, true, config("")},
	"log_forwarding_profiles": {"panos_log_forwarding_profile", "log-settings/profiles", groupScope, true, config("action log_type target timeout")},

	"ethernet_interfaces":  {"panos_ethernet_interface", "network/interface/ethernet", networkScope, true, imported("interface", interfaceDefaults)},
	"aggregate_interfaces": {"panos_aggregate_interface", "network/interface/aggregate-ethernet", networkScope, true, imported("interface", interfaceDefaults)},
	"loopback_interfaces":  {"panos_loopback_interface", "network/interface/loopback/units", networkScope, true, imported("interface", interfaceDefaults)},
	"tunnel_interfaces":    {"panos_tunnel_interface", "network/interface/tunnel/units", networkScope, true, imported("interface", interfaceDefaults)},
	"vlan_interfaces":      {"panos_vlan_interface", "network/interface/vlan/units", networkScope, true, config(interfaceDefaults)},
	"vlans":                {"panos_vlan", "network/vlan", networkScope, true, config("")},
	"virtual_routers":      {"panos_virtual_router", "network/virtual-router", networkScope, true, imported("virtual-router", routerDefaults)},
	"static_routes_ipv4": {"panos_virtual_router_static_route_ipv4", "network/virtual-router", networkScope, false,
		&configFamily{child: "routing-table/ip/static-route", defaults: strings.Fields(routeDefaults)}},
	"static_routes_ipv6": {"panos_virtual_router_static_route_ipv6", "network/virtual-router", networkScope, false,
		&configFamily{child: "routing-table/ipv6/static-route", defaults: strings.Fields(routeDefaults)}},
}

func v2Type(kind string) (object v2Object, known bool) {
	if ruleFamilies[strings.TrimPrefix(kind, "panos_")] != nil {
		return v2Object{kind: kind, scope: vsysScope}, true
	}
	for _, object := range v2Objects {
		if object.kind == kind {
			return object, true
		}
	}
	return v2Object{}, false
}

// CheckLocation reports a service that does not exist at the location kind
// before the CLI connects to a device.
func CheckLocation(service, kind string) error {
	object, ok := v2Objects[service]
	if ruleFamilies[service] != nil {
		object, ok = v2Object{scope: vsysScope}, true
	}
	if !ok {
		return errors.New("panos v2: unsupported service; use panos list --panos-v2")
	}
	if object.scope&(objectLocation{kind: kind}).scope() == 0 {
		return fmt.Errorf("panos v2: %s require %s", service, object.scope.flags())
	}
	return nil
}
