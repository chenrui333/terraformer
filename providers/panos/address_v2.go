// SPDX-License-Identifier: Apache-2.0

package panos

import (
	"cmp"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"log"
	"maps"
	"os"
	"reflect"
	"slices"
	"strings"

	"github.com/PaloAltoNetworks/pango"
	panoserrors "github.com/PaloAltoNetworks/pango/errors"
	"github.com/PaloAltoNetworks/pango/util"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
	"github.com/chenrui333/terraformer/terraformutils/providerwrapper"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat"
)

type objectLocation struct {
	kind string
	name string
}

func (p *PanosProvider) initV2(args []string) error {
	if len(args) != 2 || (args[0] != "vsys" && args[0] != "device_group") ||
		strings.TrimSpace(args[1]) == "" || strings.ContainsAny(args[1], "'\r\n") ||
		(args[0] == "vsys" && args[1] == "shared") {
		// Pango v0.10.2 interpolates the scope in a single-quoted XPath
		// and treats both empty names and 'shared' as special locations.
		return errors.New("panos v2: specify one valid vsys or Panorama device group; use --device-group=shared for shared objects")
	}
	if providerwrapper.GetProviderVersion("panos") != "~> 2.0.15" {
		return errors.New("panos v2: set PaloAltoNetworks/panos to 2.0.15 and run terraform init in a clean directory before a fresh import")
	}
	p.location = objectLocation{kind: args[0], name: args[1]}
	return nil
}

// DiscoveryArgs binds output ownership to the device as well as the location,
// even when a custom path removes the default v2 subdirectory.
func (p *PanosProvider) DiscoveryArgs() []string {
	// With no explicit port, HTTP and HTTPS connect to different endpoints.
	target := []string{cmp.Or(os.Getenv("PANOS_PROTOCOL"), "https"), os.Getenv("PANOS_HOSTNAME"), os.Getenv("PANOS_PORT"), os.Getenv("PANOS_TARGET")}
	if !p.V2 {
		// Replay has no device settings. Retain the endpoint saved in the plan.
		return []string{p.vsys, cmp.Or(p.endpoint, hashTarget(target))}
	}
	return []string{"v2:" + hashTarget(append(target, p.location.kind, p.location.name))}
}

func hashTarget(fields []string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Join(fields, "\x00"))))
}

// Shared type names also exist in the v1 firewall inventory, with vsys:name IDs.
var v2Objects = map[string]struct {
	kind, xpath string
	shared      bool
}{
	"addresses":          {"panos_address", "address", false},
	"address_groups":     {"panos_address_group", "address-group", true},
	"application_groups": {"panos_application_group", "application-group", true},
	"services":           {"panos_service", "service", false},
	"service_groups":     {"panos_service_group", "service-group", true},
	"tags":               {"panos_administrative_tag", "tag", true},
	"zones":              {"panos_zone", "zone", true},
}

func v2Type(kind string) (shared, known bool) {
	if kind == "panos_security_policy_rules" {
		return false, true
	}
	for _, object := range v2Objects {
		if object.kind == kind {
			return object.shared, true
		}
	}
	return false, false
}

// Fresh imports also pass through ImportFromPlan. Saved selectors are checked
// separately; here bind the inventory to the adapter supplied by the caller.
func (p *PanosProvider) ValidateImportPlan(resources map[string][]terraformutils.Resource) error {
	if p.V2 && p.location.kind == "" {
		return errors.New("panos v2: use a fresh import with an explicit location")
	}
	for service, rows := range resources {
		object, v2Service := v2Objects[service]
		if service == ruleService {
			if !p.V2 || !p.ExplicitRuleGroup || p.location.kind != "vsys" || len(rows) != 1 {
				return errors.New("panos v2: expected one explicitly selected firewall security rule group")
			}
			object.kind, v2Service = "panos_security_policy_rules", true
		}
		if v2Service != p.V2 || (service == "zones" && p.location.kind != "vsys") {
			return errors.New("panos: incompatible service; use a fresh import with the matching adapter")
		}
		for i := range rows {
			info := rows[i].InstanceInfo
			if info == nil {
				continue
			}
			shared, known := v2Type(info.Type)
			state := rows[i].InstanceState
			legacyID := state != nil && strings.Contains(state.ID, ":")
			if (p.V2 && (info.Type != object.kind || state == nil || legacyID)) ||
				(!p.V2 && known && (!shared || !legacyID)) {
				return errors.New("panos: incompatible object type; use a fresh import with the matching adapter")
			}
		}
	}
	if !p.V2 {
		return checkProviderVersion()
	}
	return nil
}

// The object importers in panos 2.0.15 take standard base64
// JSON. Read consumes the importer's nested location and name, not a flat id.
type objectIdentity struct {
	Location map[string]any `json:"location"`
	Name     string         `json:"name"`
}

func (l objectLocation) object() map[string]any {
	if l.name == "shared" {
		return map[string]any{"shared": map[string]any{}}
	}
	device := "ngfw_device"
	if l.kind == "device_group" {
		device = "panorama_device"
	}
	return map[string]any{l.kind: map[string]any{"name": l.name, device: "localhost.localdomain"}}
}

func (a objectIdentity) importID() (string, error) {
	if strings.TrimSpace(a.Name) == "" {
		return "", errors.New("panos v2: missing object name")
	}
	data, err := json.Marshal(a)
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(data), nil
}

type objectGenerator struct {
	terraformutils.Service
	location        objectLocation
	skip            bool
	allowRuleFilter bool
}

func (g *objectGenerator) ParseFilters(raw []string) error {
	if err := g.Service.ParseFilters(raw); err != nil {
		return err
	}
	kind := strings.TrimPrefix(v2Objects[g.Name].kind, "panos_")
	var typed, selected bool
	for i := range g.Filter {
		f := &g.Filter[i]
		f.ServiceName = strings.TrimPrefix(f.ServiceName, "panos_")
		if f.ServiceName != "" {
			if f.ServiceName == ruleService {
				if !g.allowRuleFilter {
					return errors.New("panos v2: explicitly select security_policy_rules before filtering rules")
				}
				typed = true
				continue
			}
			if f.ServiceName == "zone" && g.location.kind != "vsys" {
				return errors.New("panos v2: zone filters require a firewall --vsys")
			}
			if _, known := v2Type("panos_" + f.ServiceName); !known {
				return errors.New("panos v2: unsupported object filter; use a v2 Terraform resource type")
			}
			typed = true
			selected = selected || f.ServiceName == kind
		}
		if f.FieldPath != "id" {
			continue
		}
		// Normalize equivalent JSON order/whitespace but never treat a v1
		// scope:name or an ID from a different location as an empty result.
		location := g.location.object()
		for j, id := range f.AcceptableValues {
			data, err := base64.StdEncoding.DecodeString(id)
			var identity objectIdentity
			if err != nil || json.Unmarshal(data, &identity) != nil || !reflect.DeepEqual(identity.Location, location) {
				return errors.New("panos v2: expected a base64 object ID for the selected location")
			}
			f.AcceptableValues[j], err = identity.importID()
			if err != nil {
				return err
			}
		}
	}
	g.skip = typed && !selected
	return nil
}

// Selecting an object by name or ID is explicit: do not report success
// without it. Fields such as a tag only narrow the inventory.
func (g *objectGenerator) names(name, id string) bool {
	kind := strings.TrimPrefix(v2Objects[g.Name].kind, "panos_")
	for _, f := range g.Filter {
		if f.IsApplicable(kind) && (f.FieldPath == "name" && slices.Contains(f.AcceptableValues, name) || f.FieldPath == "id" && slices.Contains(f.AcceptableValues, id)) {
			return true
		}
	}
	return false
}

// A typed name or ID selects one object of this kind. If the device does not
// have it, the selection is wrong. An untyped name can belong to any kind.
func (g *objectGenerator) checkFound(found map[string]bool) error {
	object := v2Objects[g.Name]
	for _, f := range g.Filter {
		if f.ServiceName != strings.TrimPrefix(object.kind, "panos_") || f.FieldPath != "name" && f.FieldPath != "id" {
			continue
		}
		for _, value := range f.AcceptableValues {
			if found[value] {
				continue
			}
			if f.FieldPath == "id" {
				var identity objectIdentity
				if data, err := base64.StdEncoding.DecodeString(value); err == nil && json.Unmarshal(data, &identity) == nil {
					value = identity.Name
				}
			}
			return guidance("%s %q does not exist in the selected location", object.kind, value)
		}
	}
	return nil
}

func (g *objectGenerator) matchesName(name string) bool {
	kind := strings.TrimPrefix(v2Objects[g.Name].kind, "panos_")
	for _, f := range g.Filter {
		if f.IsApplicable(kind) && f.FieldPath == "name" && f.AcceptableValues != nil && !slices.Contains(f.AcceptableValues, name) {
			return false
		}
	}
	return true
}

// guidance is shown to the user, unlike a device error. Pass only text written
// here and names that the user selected or that identify a configured object.
func guidance(format string, args ...any) error {
	return importreport.Guidance("panos v2: " + fmt.Sprintf(format, args...))
}

type objectEntry struct {
	Name string  `xml:"name,attr"`
	Loc  *string `xml:"loc,attr"`
	objectFields
}

// Pango v0.10.2 GetList slices raw XML delimiters even on a non-XML
// denial. Decode the envelope through Client.Get instead so malformed
// responses fail discovery and never publish an empty inventory.
func listEntries(client *pango.Client, path []string, container string) ([]objectEntry, error) {
	var response struct {
		XMLName xml.Name `xml:"response"`
		Status  string   `xml:"status,attr"`
		Result  *struct {
			Total   string        `xml:"total-count,attr"`
			Count   string        `xml:"count,attr"`
			Entries []objectEntry `xml:"entry"`
			Wrapped []struct {
				XMLName xml.Name
				Entries []objectEntry `xml:"entry"`
			} `xml:",any"`
		} `xml:"result"`
	}
	// Config GET returns the entire XPath result without pagination.
	if _, err := client.Get(path, nil, &response); err != nil {
		return nil, err
	}
	if response.Status != "success" || response.Result == nil {
		return nil, guidance("invalid object list response")
	}
	if response.Result.Total != "" && response.Result.Count != "" && response.Result.Total != response.Result.Count {
		return nil, guidance("the device returned an incomplete object list")
	}
	entries := response.Result.Entries
	for _, wrapper := range response.Result.Wrapped {
		if wrapper.XMLName.Local != container {
			return nil, guidance("unexpected object list container")
		}
		entries = append(entries, wrapper.Entries...)
	}
	return entries, nil
}

func notFound(err error) bool {
	e, ok := errors.AsType[panoserrors.Panos](err)
	return ok && e.ObjectNotFound()
}

// A device returns code 7 both for a category without objects and for a scope
// that does not exist. Only the former is an empty inventory.
func (l objectLocation) verify(client *pango.Client) error {
	if l.kind == "device_group" && l.name == "shared" {
		return nil
	}
	path, container := util.VsysXpathPrefix(l.name), "vsys"
	if l.kind == "device_group" {
		path, container = util.DeviceGroupXpathPrefix(l.name), "device-group"
	}
	entries, err := listEntries(client, append(path[:len(path)-1:len(path)-1], "entry", "@name"), container)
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

func (g *objectGenerator) InitResources() error {
	if g.skip {
		log.Printf("panos v2: skipping %s: the typed filters select other resource types", g.Name)
		return nil
	}
	client := pango.Client{CheckEnvironment: true, VerifyCertificate: true, Logging: pango.LogQuiet}
	if err := client.Initialize(); err != nil {
		return err
	}
	var path []string
	model := client.SystemInfo["model"]
	switch {
	case model == "":
		return guidance("missing device model")
	case model == "Panorama" || strings.HasPrefix(model, "M-"):
		if g.location.kind != "device_group" {
			return guidance("Panorama requires --device-group")
		}
		path = util.DeviceGroupXpathPrefix(g.location.name)
	default:
		if g.location.kind != "vsys" {
			return guidance("a firewall requires --vsys")
		}
		path = util.VsysXpathPrefix(g.location.name)
	}

	// Addresses and zones can be selected by name alone.
	object := v2Objects[g.Name]
	path = append(path, object.xpath, "entry")
	if g.Name == "addresses" || g.Name == "zones" {
		path = append(path, "@name")
	}
	entries, err := listEntries(&client, path, object.xpath)
	if notFound(err) {
		if err := g.location.verify(&client); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	found := make(map[string]bool, 2*len(entries))
	location := g.location.object()
	var inherited, unsupported, factory int
	imported, refused := map[string]bool{}, map[string]string{}
	for i := range entries {
		item := &entries[i]
		name := item.Name
		id, err := (objectIdentity{Location: location, Name: name}).importID()
		if err != nil {
			return err
		}
		found[name], found[id] = true, true
		if !g.matchesName(name) {
			continue
		}
		// A device-group response can include inherited objects. Match the
		// provider's location filter before scheduling a read.
		skipped := &inherited
		switch {
		case item.Loc != nil && *item.Loc != g.location.name:
		case !item.importable(g.Name, name):
			skipped = &unsupported
		case g.Name == "zones" && !includeZone(name, g.Filter):
			factory++
			continue
		default:
			skipped = nil
		}
		if skipped != nil {
			if g.names(name, id) {
				refused[id] = name
			}
			*skipped++
			continue
		}
		label := fmt.Sprintf("%s_%x", normalizeResourceName(name), sha256.Sum256([]byte(id)))
		r := terraformutils.NewSimpleResource(id, label, object.kind, "panos", nil)
		r.InstanceState.Meta = map[string]any{
			tfcompat.MetaKeyImportBeforeRead:       true,
			tfcompat.MetaKeyPreserveIDAfterRefresh: true,
		}
		g.Resources = append(g.Resources, r)
		imported[id] = true
	}
	// A list can contain a local object and an inherited one of the same name.
	for _, id := range slices.Sorted(maps.Keys(refused)) {
		if !imported[id] {
			return guidance("%s %q is inherited or has a configuration that cannot be imported", object.kind, refused[id])
		}
	}
	if err := g.checkFound(found); err != nil {
		return err
	}
	if inherited+unsupported+factory != 0 {
		log.Printf("panos v2: skipped %s: %d inherited from another location, %d with an unsupported configuration, %d factory defaults", g.Name, inherited, unsupported, factory)
	}
	return nil
}

func (g *objectGenerator) PostConvertHook() error {
	for i := range g.Resources {
		r := &g.Resources[i]
		var state struct {
			objectIdentity
			objectFields
			zoneFields
		}
		if err := json.Unmarshal(r.InstanceState.TypedAttributes, &state); err != nil {
			return fmt.Errorf("panos v2: read object state: %w", err)
		}
		// Inactive branches are null. The active shared branch is {}, which
		// the flatmap cannot distinguish from an absent object.
		for key, value := range state.Location {
			if value == nil {
				delete(state.Location, key)
			}
		}
		if id, err := state.importID(); err != nil || id != r.InstanceState.ID || r.Item["name"] != state.Name {
			return errors.New("panos v2: object identity changed during refresh")
		}
		r.Item["location"] = state.Location
		if !state.importable(g.Name, state.Name) {
			return fmt.Errorf("panos v2: unsupported %s configuration after refresh: %q", v2Objects[g.Name].kind, state.Name)
		}
		// Lists are ordered names, not sets or references to v1 resources.
		switch g.Name {
		case "addresses":
			values := 0
			for _, key := range []string{"ip_netmask", "ip_range", "ip_wildcard", "fqdn"} {
				if value, ok := r.Item[key].(string); ok && value != "" {
					values++
				}
			}
			if values != 1 {
				return errors.New("panos v2: expected exactly one address value after refresh")
			}
		case "address_groups":
			r.Item["static"] = anyList(state.Static)
		case "application_groups":
			// Keep built-in applications and nested groups as literal member names.
			r.Item["members"] = anyList(state.Members)
			if state.DisableOverride != nil {
				r.Item["disable_override"] = *state.DisableOverride
			}
		case "service_groups":
			r.Item["members"] = anyList(state.Members)
		case "services":
			r.Item["protocol"] = state.Protocol
		case "zones":
			if err := state.restoreZone(r.Item); err != nil {
				return err
			}
		}
		if state.Tags != nil {
			r.Item["tags"] = anyList(state.Tags)
		}
	}
	// Names, members and descriptions are data for every kind, not templates.
	terraformutils.EscapeResourceLiterals(g.Resources)
	return nil
}

func anyList(values []string) []any {
	list := make([]any, len(values))
	for i, value := range values {
		list[i] = value
	}
	return list
}
