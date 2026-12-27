// SPDX-License-Identifier: Apache-2.0

package panos

import (
	"encoding/xml"
	"errors"
	"fmt"
	"log"
	"maps"
	"net/url"
	"slices"
	"strings"

	"github.com/PaloAltoNetworks/pango"
	"github.com/PaloAltoNetworks/pango/util"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
	"github.com/chenrui333/terraformer/terraformutils/typedjson"
)

// configNode keeps the elements that the provider discards, so discovery can
// tell credentials and values from other owners apart from local settings.
type configNode struct {
	XMLName    xml.Name
	Attributes []xml.Attr   `xml:",any,attr"`
	Value      string       `xml:",chardata"`
	Children   []configNode `xml:",any"`
}

func (n *configNode) attribute(name string) string {
	for _, attr := range n.Attributes {
		if attr.Name.Local == name {
			return attr.Value
		}
	}
	return ""
}

// entries returns the named entries at a path below the node. An entry has the
// Panorama template of the nearest element that a template provides.
func (n *configNode) entries(path string) []configNode {
	name, rest, _ := strings.Cut(path, "/")
	if path == "" {
		name = "entry"
	}
	var found []configNode
	for _, child := range n.Children {
		if child.XMLName.Local != name {
			continue
		}
		if n.isInherited() && !child.isInherited() {
			child.Attributes = append(slices.Clone(child.Attributes), xml.Attr{Name: xml.Name{Local: "src"}, Value: "tpl"})
		}
		if path == "" {
			found = append(found, child)
		} else {
			found = append(found, child.entries(rest)...)
		}
	}
	return found
}

func (n *configNode) find(match func(*configNode) bool) bool {
	if match(n) {
		return true
	}
	for i := range n.Children {
		if n.Children[i].find(match) {
			return true
		}
	}
	return false
}

// A device never returns these values in clear text, or the provider does not
// mark them as sensitive although they authenticate to a third party.
var credentialFields = []string{"password", "secret", "key", "auth", "ddns_vendor_config", "http_header_insertion"}

func (n *configNode) isCredential() bool {
	return slices.Contains(credentialFields, strings.ReplaceAll(n.XMLName.Local, "-", "_")) &&
		(len(n.Children) != 0 || strings.TrimSpace(n.Value) != "")
}

func (n *configNode) isInherited() bool {
	return n.attribute("ptpl") != "" || n.attribute("src") == "tpl"
}

func urlHasCredential(value string) bool {
	u, err := url.Parse(strings.TrimSpace(value))
	return err != nil || u.User != nil || u.RawQuery != "" || u.Fragment != ""
}

// skipReason returns why an entry is not safe to import, or an empty string.
func (g *objectGenerator) skipReason(node *configNode) string {
	switch loc := node.attribute("loc"); {
	case loc != "" && loc != g.location.name:
		return "inherited from another location"
	case node.find((*configNode).isInherited):
		return "values from a Panorama template"
	case node.find((*configNode).isCredential):
		return "credentials that cannot be exported"
	}
	switch g.Name {
	case "external_dynamic_lists":
		if node.find(func(n *configNode) bool {
			return n.XMLName.Local == "url" && len(n.Children) == 0 && urlHasCredential(n.Value)
		}) {
			return "a source URL that can contain credentials"
		}
	case "custom_url_categories":
		// Unlike other objects, the pinned schema accepts only "no".
		if node.find(func(n *configNode) bool { return n.XMLName.Local == "disable-override" && n.Value != "no" }) {
			return "an unsupported configuration"
		}
	case "ethernet_interfaces", "aggregate_interfaces":
		// A device accepts an interface without a mode. The provider does not.
		modes := 0
		for i := range node.Children {
			if slices.Contains(interfaceModes, node.Children[i].XMLName.Local) {
				modes++
			}
		}
		if modes != 1 {
			return "an interface without exactly one mode"
		}
	}
	return ""
}

var interfaceModes = []string{"aggregate-group", "decrypt-mirror", "ha", "layer2", "layer3", "log-card", "tap", "virtual-wire"}

func subinterfaces(node *configNode) int {
	count := 0
	for _, mode := range []string{"layer2", "layer3", "virtual-wire"} {
		count += len(node.entries(mode + "/units"))
	}
	return count
}

// Every device has an unused router with this name. It becomes user-owned
// configuration once it has an interface or a route.
func factoryRouter(node *configNode) bool {
	return node.attribute("name") == "default" && !node.find(func(n *configNode) bool {
		return (n.XMLName.Local == "interface" || n.XMLName.Local == "static-route") && len(n.Children) != 0
	})
}

func (g *objectGenerator) initConfig(client *pango.Client) error {
	object := v2Objects[g.Name]
	segments := strings.Split(object.xpath, "/")
	nodes, err := listEntries[configNode](client, append(append(g.location.path(), segments...), "entry"), segments[len(segments)-1])
	if notFound(err) {
		return g.location.verify(client)
	}
	if err != nil {
		return err
	}
	if object.config == nil || object.config.child == "" {
		return g.addNodes(client, nodes, "")
	}
	for i := range nodes {
		parent := nodes[i].attribute("name")
		if strings.TrimSpace(parent) == "" {
			return guidance("missing virtual router name")
		}
		if err := g.addNodes(client, nodes[i].entries(object.config.child), parent); err != nil {
			return err
		}
	}
	return nil
}

func (g *objectGenerator) addNodes(client *pango.Client, nodes []configNode, parent string) error {
	object := v2Objects[g.Name]
	var members map[string]string
	for i := range nodes {
		node := &nodes[i]
		name := node.attribute("name")
		if !g.matchesName(name) {
			continue
		}
		identity := objectIdentity{Location: g.location.object(), Name: name, VirtualRouter: parent}
		if g.location.kind == "template" && object.config != nil && object.config.imports != "" {
			if members == nil {
				var err error
				if members, err = g.location.vsysMembers(client, object.config.imports); err != nil {
					return err
				}
			}
			identity.Location["template"].(map[string]any)["vsys"] = members[name]
		}
		id, err := identity.importID()
		if err != nil {
			return err
		}
		g.found[name], g.found[id] = true, true
		reason := g.skipReason(node)
		if reason != "" {
			g.skipObject(name, id, reason)
			continue
		}
		if g.Name == "zones" && !includeZone(name, g.Filter) || g.Name == "virtual_routers" && factoryRouter(node) && !g.names(name, id) {
			g.skipped["a factory default"]++
			continue
		}
		if count := subinterfaces(node); count != 0 {
			log.Printf("panos v2: %s %q has subinterfaces that are not imported: %d", object.kind, name, count)
			g.CountObjects(importreport.ReasonUnsupported, "", count)
		}
		g.add(name, id)
	}
	return nil
}

// vsysMembers maps each imported interface or router in a template to its vsys.
func (l objectLocation) vsysMembers(client *pango.Client, list string) (map[string]string, error) {
	members := map[string]string{}
	base := append(l.path(), "vsys")
	systems, err := listEntries[objectEntry](client, append(slices.Clone(base), "entry", "@name"), "vsys")
	if notFound(err) {
		return members, nil
	}
	if err != nil {
		return nil, err
	}
	for _, system := range systems {
		if system.Name == "" || strings.Contains(system.Name, "'") {
			return nil, guidance("invalid template vsys name")
		}
		var response struct {
			XMLName xml.Name `xml:"response"`
			Status  string   `xml:"status,attr"`
			Result  *struct {
				Lists []configNode `xml:",any"`
			} `xml:"result"`
		}
		path := append(slices.Clone(base), util.AsEntryXpath([]string{system.Name}), "import", "network", list)
		if _, err := client.Get(path, nil, &response); notFound(err) {
			continue
		} else if err != nil {
			return nil, err
		}
		if response.Status != "success" || response.Result == nil {
			return nil, guidance("invalid vsys import list")
		}
		for i := range response.Result.Lists {
			if response.Result.Lists[i].XMLName.Local != list {
				return nil, guidance("unexpected vsys import list")
			}
			for _, member := range response.Result.Lists[i].Children {
				name := strings.TrimSpace(member.Value)
				if other, ok := members[name]; ok && other != system.Name {
					return nil, guidance("%q is imported by more than one vsys", name)
				}
				members[name] = system.Name
			}
		}
	}
	return members, nil
}

// restoreConfig rebuilds the configuration from the typed state. The flatmap
// drops empty objects and lists that select a mode. It returns the path of a
// setting that prevents an unchanged plan, if any.
func (g *objectGenerator) restoreConfig(r *terraformutils.Resource) (string, error) {
	attributes, err := typedjson.UnmarshalObject(r.InstanceState.TypedAttributes)
	if err != nil {
		return "", errors.New("panos v2: invalid object state")
	}
	location, _ := attributes["location"].(map[string]any)
	name, _ := attributes["name"].(string)
	parent, _ := attributes["virtual_router"].(string)
	maps.DeleteFunc(location, func(_ string, v any) bool { return v == nil })
	id, err := (objectIdentity{Location: location, Name: name, VirtualRouter: parent}).importID()
	if err != nil || id != r.InstanceState.ID {
		return "", errors.New("panos v2: object identity changed during refresh")
	}
	delete(attributes, "location")
	if hasCredential(attributes) {
		return "", fmt.Errorf("panos v2: %s %q acquired a credential during refresh", r.InstanceInfo.Type, name)
	}
	if path := missingDefault(attributes, "", v2Objects[g.Name].config.defaults); path != "" {
		return path, nil
	}
	pruneNull(attributes)
	attributes["location"] = location
	r.Item = attributes
	return "", nil
}

func (g *objectGenerator) convertConfig() error {
	rows := g.Resources[:0]
	for i := range g.Resources {
		r := &g.Resources[i]
		missing, err := g.restoreConfig(r)
		if err != nil {
			return err
		}
		if missing != "" {
			// An explicit null cannot suppress a schema default. Setting the
			// value on the device gives an unchanged plan.
			name, reason := r.InstanceState.Attributes["name"], fmt.Sprintf("the device has no value for %s, and provider 2.0.15 would add its default", missing)
			if g.names(name, r.InstanceState.ID) {
				return fmt.Errorf("panos v2: cannot import %s %q: %s", r.InstanceInfo.Type, name, reason)
			}
			log.Printf("panos v2: skipped %s %q: %s", r.InstanceInfo.Type, name, reason)
			g.CountObjects(importreport.ReasonUnsupported, r.InstanceInfo.Type, 1)
			continue
		}
		rows = append(rows, *r)
	}
	clear(g.Resources[len(rows):])
	g.Resources = rows
	terraformutils.EscapeResourceLiterals(g.Resources)
	return nil
}

func hasCredential(value any) bool {
	switch v := value.(type) {
	case map[string]any:
		for key, field := range v {
			if list, ok := field.([]any); field != nil && (!ok || len(list) != 0) && slices.Contains(credentialFields, key) || hasCredential(field) {
				return true
			}
		}
	case []any:
		return slices.ContainsFunc(v, hasCredential)
	}
	return false
}

func missingDefault(value any, path string, defaults []string) string {
	switch v := value.(type) {
	case map[string]any:
		for _, key := range slices.Sorted(maps.Keys(v)) {
			field := path + "." + key
			if v[key] == nil {
				if slices.ContainsFunc(defaults, func(name string) bool { return strings.HasSuffix(field, "."+name) }) {
					return field[1:]
				}
			} else if missing := missingDefault(v[key], field, defaults); missing != "" {
				return missing
			}
		}
	case []any:
		for _, item := range v {
			if missing := missingDefault(item, path, defaults); missing != "" {
				return missing
			}
		}
	}
	return ""
}

func pruneNull(value any) {
	switch v := value.(type) {
	case map[string]any:
		for key, field := range v {
			if field == nil {
				delete(v, key)
			} else {
				pruneNull(field)
			}
		}
	case []any:
		for _, item := range v {
			pruneNull(item)
		}
	}
}
