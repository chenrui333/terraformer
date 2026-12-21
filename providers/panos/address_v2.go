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
	"os"
	"reflect"
	"slices"
	"strings"

	"github.com/PaloAltoNetworks/pango"
	"github.com/PaloAltoNetworks/pango/util"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/providerwrapper"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat"
)

type addressLocation struct {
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
	p.location = addressLocation{kind: args[0], name: args[1]}
	return nil
}

// DiscoveryArgs binds output ownership to the device as well as the location,
// even when a custom path removes the default v2 subdirectory.
func (p *PanosProvider) DiscoveryArgs() []string {
	if !p.V2 {
		return []string{p.vsys}
	}
	// With no explicit port, HTTP and HTTPS connect to different endpoints.
	protocol := cmp.Or(os.Getenv("PANOS_PROTOCOL"), "https")
	target := strings.Join([]string{protocol, os.Getenv("PANOS_HOSTNAME"), os.Getenv("PANOS_PORT"), os.Getenv("PANOS_TARGET"), p.location.kind, p.location.name}, "\x00")
	return []string{fmt.Sprintf("v2:%x", sha256.Sum256([]byte(target)))}
}

// Fresh imports also pass through ImportFromPlan. Saved selectors are checked
// separately; here bind the inventory to the adapter supplied by the caller.
func (p *PanosProvider) ValidateImportPlan(resources map[string][]terraformutils.Resource) error {
	if p.V2 && p.location.kind == "" {
		return errors.New("panos v2: use a fresh import with an explicit location")
	}
	for service, rows := range resources {
		if (service == "addresses") != p.V2 {
			return errors.New("panos: incompatible service; use a fresh import with the matching adapter")
		}
		for i := range rows {
			if info := rows[i].InstanceInfo; info != nil && (info.Type == "panos_address") != p.V2 {
				return errors.New("panos: incompatible address type; use a fresh import with the matching adapter")
			}
		}
	}
	if !p.V2 {
		return checkProviderVersion()
	}
	return nil
}

// AddressImportState in PaloAltoNetworks/panos 2.0.15 takes standard base64
// JSON. Read consumes the importer's nested location and name, not a flat id.
type addressIdentity struct {
	Location map[string]any `json:"location"`
	Name     string         `json:"name"`
}

func (l addressLocation) object() map[string]any {
	if l.name == "shared" {
		return map[string]any{"shared": map[string]any{}}
	}
	device := "ngfw_device"
	if l.kind == "device_group" {
		device = "panorama_device"
	}
	return map[string]any{l.kind: map[string]any{"name": l.name, device: "localhost.localdomain"}}
}

func (a addressIdentity) importID() (string, error) {
	if a.Name == "" {
		return "", errors.New("panos v2: missing address name")
	}
	data, err := json.Marshal(a)
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(data), nil
}

type addressGenerator struct {
	terraformutils.Service
	location addressLocation
}

func (g *addressGenerator) ParseFilters(raw []string) error {
	if err := g.Service.ParseFilters(raw); err != nil {
		return err
	}
	for i := range g.Filter {
		f := &g.Filter[i]
		f.ServiceName = strings.TrimPrefix(f.ServiceName, "panos_")
		if f.ServiceName != "" && f.ServiceName != "address" {
			return errors.New("panos v2: only address filters are supported")
		}
		if f.FieldPath != "id" {
			continue
		}
		// Normalize equivalent JSON order/whitespace but never treat a v1
		// scope:name or an ID from a different location as an empty result.
		location := g.location.object()
		for j, id := range f.AcceptableValues {
			data, err := base64.StdEncoding.DecodeString(id)
			var identity addressIdentity
			if err != nil || json.Unmarshal(data, &identity) != nil || !reflect.DeepEqual(identity.Location, location) {
				return errors.New("panos v2: expected a base64 address ID for the selected location")
			}
			f.AcceptableValues[j], err = identity.importID()
			if err != nil {
				return err
			}
		}
	}
	return nil
}

func (g *addressGenerator) matchesName(name string) bool {
	for _, f := range g.Filter {
		if f.FieldPath == "name" && f.AcceptableValues != nil && !slices.Contains(f.AcceptableValues, name) {
			return false
		}
	}
	return true
}

func (g *addressGenerator) InitResources() error {
	client := pango.Client{CheckEnvironment: true, VerifyCertificate: true, Logging: pango.LogQuiet}
	if err := client.Initialize(); err != nil {
		return err
	}
	var prefix []string
	model := client.SystemInfo["model"]
	switch {
	case model == "":
		return errors.New("panos v2: missing device model")
	case model == "Panorama" || strings.HasPrefix(model, "M-"):
		if g.location.kind != "device_group" {
			return errors.New("panos v2: Panorama requires --device-group")
		}
		prefix = util.DeviceGroupXpathPrefix(g.location.name)
	default:
		if g.location.kind != "vsys" {
			return errors.New("panos v2: a firewall requires --vsys")
		}
		prefix = util.VsysXpathPrefix(g.location.name)
	}

	// Pango v0.10.2 GetList slices raw XML delimiters even on a non-XML
	// denial. Decode the envelope through Client.Get instead so malformed
	// responses fail discovery and never publish an empty inventory.
	type entry struct {
		Name string `xml:"name,attr"`
	}
	var response struct {
		XMLName xml.Name `xml:"response"`
		Status  string   `xml:"status,attr"`
		Result  *struct {
			Entries []entry `xml:"entry"`
			Wrapped []entry `xml:"address>entry"`
		} `xml:"result"`
	}
	if _, err := client.Get(append(prefix, "address", "entry", "@name"), nil, &response); err != nil {
		return err
	}
	if response.Status != "success" || response.Result == nil {
		return errors.New("panos v2: invalid address list response")
	}
	location := g.location.object()
	for _, item := range append(response.Result.Entries, response.Result.Wrapped...) {
		name := item.Name
		if !g.matchesName(name) {
			continue
		}
		id, err := (addressIdentity{Location: location, Name: name}).importID()
		if err != nil {
			return err
		}
		label := fmt.Sprintf("%s_%x", normalizeResourceName(name), sha256.Sum256([]byte(id)))
		r := terraformutils.NewSimpleResource(id, label, "panos_address", "panos", nil)
		r.InstanceState.Meta = map[string]any{
			tfcompat.MetaKeyImportBeforeRead:       true,
			tfcompat.MetaKeyPreserveIDAfterRefresh: true,
		}
		g.Resources = append(g.Resources, r)
	}
	return nil
}

func (g *addressGenerator) PostConvertHook() error {
	for i := range g.Resources {
		r := &g.Resources[i]
		var state addressIdentity
		if err := json.Unmarshal(r.InstanceState.TypedAttributes, &state); err != nil {
			return fmt.Errorf("panos v2: read address identity: %w", err)
		}
		// Inactive branches are null. The active shared branch is {}, which
		// the flatmap cannot distinguish from an absent object.
		for key, value := range state.Location {
			if value == nil {
				delete(state.Location, key)
			}
		}
		if id, err := state.importID(); err != nil || id != r.InstanceState.ID {
			return errors.New("panos v2: address identity changed during refresh")
		}
		values := 0
		for _, key := range []string{"ip_netmask", "ip_range", "ip_wildcard", "fqdn"} {
			if value, ok := r.Item[key].(string); ok && value != "" {
				values++
			}
		}
		if values != 1 || r.Item["name"] != state.Name {
			return errors.New("panos v2: expected an address name and exactly one address value after refresh")
		}
		r.Item["location"] = state.Location
	}
	return nil
}
