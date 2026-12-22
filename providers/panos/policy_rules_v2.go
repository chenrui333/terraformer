// SPDX-License-Identifier: Apache-2.0

package panos

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/PaloAltoNetworks/pango"
	"github.com/PaloAltoNetworks/pango/util"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat"
)

// The *PolicyRulesImportState importers are non-exhaustive. The distinct
// security_policy and nat_policy importers take ownership of every rule at the
// location and are never used here.
type ruleFamily struct {
	rulebase      string
	configuration func(*ruleEntry) (map[string]any, error)
}

var ruleFamilies = map[string]*ruleFamily{
	"security_policy_rules": {"security", (*ruleEntry).configuration},
	"nat_policy_rules":      {"nat", (*ruleEntry).natConfiguration},
}

type ruleSelection struct {
	Location map[string]any `json:"location"`
	Names    []string       `json:"names"`
	Position rulePosition   `json:"position"`
}

type rulePosition struct {
	Where    string `json:"where"`
	Pivot    string `json:"pivot"`
	Directly bool   `json:"directly"`
}

type ruleGenerator struct {
	terraformutils.Service
	location   objectLocation
	ruleGroups []string
	selected   ruleSelection
	client     *pango.Client
	guards     [2]string
	expected   []map[string]any
}

func (g *ruleGenerator) ParseFilters(raw []string) error {
	filters, err := terraformutils.ParseFilters(raw)
	if err != nil {
		return err
	}
	var id string
	for _, f := range filters {
		kind := strings.TrimPrefix(f.ServiceName, "panos_")
		if kind != g.Name {
			if _, known := v2Type("panos_" + kind); !known || ruleFamilies[kind] != nil && !slices.Contains(g.ruleGroups, kind) {
				return fmt.Errorf("panos v2: %s require typed filters for selected resource types", g.Name)
			}
			continue
		}
		if id != "" || f.FieldPath != "id" || len(f.AcceptableValues) != 1 {
			return fmt.Errorf("panos v2: specify exactly one %s ID", g.Name)
		}
		id = f.AcceptableValues[0]
	}
	data, err := base64.StdEncoding.Strict().DecodeString(id)
	var selected ruleSelection
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err != nil || decoder.Decode(&selected) != nil || decoder.Decode(new(any)) != io.EOF ||
		g.location.kind != "vsys" || !reflect.DeepEqual(selected.Location, g.location.object()) || len(selected.Names) == 0 {
		return fmt.Errorf("panos v2: expected a %s ID for the selected firewall vsys", g.Name)
	}
	pos := selected.Position
	if !pos.Directly || (pos.Where != "before" && pos.Where != "after") || strings.TrimSpace(pos.Pivot) == "" || pos.Pivot == "*" {
		return errors.New("panos v2: policy rules must be directly before or after an explicit pivot")
	}
	seen := map[string]bool{pos.Pivot: true}
	for _, name := range selected.Names {
		// The discovery client's AsEntryXpath uses single quotes without escaping.
		if seen[name] || strings.TrimSpace(name) == "" || strings.ContainsAny(name, "'*\r\n") ||
			g.Name == "security_policy_rules" && (name == "rule1" || name == "intrazone-default" || name == "interzone-default") {
			return errors.New("panos v2: expected distinct non-default rule names excluding the pivot")
		}
		seen[name] = true
	}
	g.selected = selected
	g.Filter = []terraformutils.ResourceFilter{{ServiceName: g.Name, FieldPath: "id", AcceptableValues: []string{id}}}
	return nil
}

// Check the complete order by name only. Neither guard is imported. A partial,
// reordered, non-contiguous or unanchored selection must not induce a move.
func (g *ruleGenerator) readGuards() ([2]string, error) {
	var response struct {
		XMLName xml.Name `xml:"response"`
		Status  string   `xml:"status,attr"`
		Result  struct {
			Total   string `xml:"total-count,attr"`
			Count   string `xml:"count,attr"`
			Entries []struct {
				Name string `xml:"name,attr"`
			} `xml:"entry"`
		} `xml:"result"`
	}
	var guards [2]string
	path := append(util.VsysXpathPrefix(g.location.name), "rulebase", ruleFamilies[g.Name].rulebase, "rules", "entry", "@name")
	if _, err := g.client.Get(path, nil, &response); err != nil || response.Status != "success" {
		return guards, guidance("cannot read policy rule order")
	}
	if result := response.Result; result.Total != "" && result.Count != "" && result.Total != result.Count {
		return guards, guidance("the device returned an incomplete policy rule list")
	}
	names := g.selected.Names
	start := -1
	seen := make(map[string]bool, len(response.Result.Entries))
	for i, entry := range response.Result.Entries {
		if strings.TrimSpace(entry.Name) == "" || seen[entry.Name] {
			return guards, guidance("ambiguous policy rule order")
		}
		seen[entry.Name] = true
		if entry.Name == names[0] {
			start = i
		}
	}
	end := start + len(names)
	if start < 1 || end >= len(response.Result.Entries) {
		return guards, guidance("selected rules need an unselected rule on each side")
	}
	for i, name := range names {
		if response.Result.Entries[start+i].Name != name {
			return guards, guidance("policy rules must be present, contiguous and in the requested order")
		}
	}
	guards = [2]string{response.Result.Entries[start-1].Name, response.Result.Entries[end].Name}
	pos := g.selected.Position
	if pos.Where == "after" && guards[0] != pos.Pivot || pos.Where == "before" && guards[1] != pos.Pivot {
		return guards, guidance("policy rule position would require a move")
	}
	return guards, nil
}

func (g *ruleGenerator) InitResources() error {
	if len(g.selected.Names) == 0 {
		return guidance("explicit policy rule selection required")
	}
	g.client = &pango.Client{CheckEnvironment: true, VerifyCertificate: true, Logging: pango.LogQuiet}
	if err := g.client.Initialize(); err != nil {
		return err
	}
	model := g.client.SystemInfo["model"]
	if model == "" || model == "Panorama" || strings.HasPrefix(model, "M-") {
		return guidance("policy rules require a firewall")
	}
	guards, err := g.readGuards()
	if err != nil {
		return err
	}
	g.guards = guards
	g.expected = make([]map[string]any, len(g.selected.Names))
	for i, name := range g.selected.Names {
		path := append(util.VsysXpathPrefix(g.location.name), "rulebase", ruleFamilies[g.Name].rulebase, "rules", util.AsEntryXpath([]string{name}))
		var response struct {
			XMLName xml.Name    `xml:"response"`
			Status  string      `xml:"status,attr"`
			Entries []ruleEntry `xml:"result>entry"`
		}
		if _, err := g.client.Get(path, nil, &response); err != nil || response.Status != "success" || len(response.Entries) != 1 || response.Entries[0].Name != name {
			return guidance("cannot read selected policy rule")
		}
		g.expected[i], err = ruleFamilies[g.Name].configuration(&response.Entries[0])
		if err != nil {
			return guidance("rule %d: %s", i+1, err)
		}
	}
	id := g.Filter[0].AcceptableValues[0]
	canonical, err := json.Marshal(g.selected)
	if err != nil {
		return err
	}
	r := terraformutils.NewSimpleResource(id, fmt.Sprintf("rules_%x", sha256.Sum256(canonical)), "panos_"+g.Name, "panos", nil)
	r.InstanceState.Meta = map[string]any{
		tfcompat.MetaKeyImportBeforeRead:       true,
		tfcompat.MetaKeyPreserveIDAfterRefresh: true,
	}
	g.Resources = []terraformutils.Resource{r}
	return nil
}

func (g *ruleGenerator) PostConvertHook() error {
	if len(g.Resources) != 1 || g.Resources[0].InstanceState.ID != g.Filter[0].AcceptableValues[0] {
		return errors.New("panos v2: policy rule group lost during refresh")
	}
	r := &g.Resources[0]
	var state struct {
		Location map[string]any   `json:"location"`
		Position rulePosition     `json:"position"`
		Rules    []map[string]any `json:"rules"`
	}
	if err := json.Unmarshal(r.InstanceState.TypedAttributes, &state); err != nil {
		return errors.New("panos v2: invalid policy rule state")
	}
	pruneNull(state.Location)
	// ReadMany can return just the surviving rules. Read also clears position
	// when movement is required. Never repair either case from discovery.
	if !reflect.DeepEqual(state.Location, g.selected.Location) || state.Position != g.selected.Position || len(state.Rules) != len(g.expected) {
		return errors.New("panos v2: policy rule location, membership or position changed during refresh")
	}
	rules := make([]any, len(state.Rules))
	for i, rule := range state.Rules {
		pruneNull(rule)
		if !reflect.DeepEqual(rule, g.expected[i]) {
			return fmt.Errorf("panos v2: rule %d changed order or configuration during refresh", i+1)
		}
		rules[i] = rule
	}
	guards, err := g.readGuards()
	if err != nil || guards != g.guards {
		return errors.New("panos v2: policy rule boundaries changed during refresh")
	}
	r.Item = map[string]any{
		"location": state.Location,
		"position": map[string]any{"where": state.Position.Where, "pivot": state.Position.Pivot, "directly": state.Position.Directly},
		"rules":    rules,
	}
	terraformutils.EscapeResourceLiterals(g.Resources)
	return nil
}

// Keep the discovery contract deliberately narrow: flat, universal rules only.
// Reject unknown XML instead of trusting a provider read that discards fields.
type ruleEntry struct {
	Name       string       `xml:"name,attr"`
	UUID       string       `xml:"uuid,attr"`
	Attributes []xml.Attr   `xml:",any,attr"`
	Fields     []configNode `xml:",any"`
}

// Candidate configuration records who last edited an entry and when. Any other
// attribute can change the meaning of a rule.
func plainAttributes(attributes []xml.Attr) bool {
	return !slices.ContainsFunc(attributes, func(attr xml.Attr) bool {
		return !slices.Contains([]string{"admin", "dirtyId", "time"}, attr.Name.Local)
	})
}

func (entry *ruleEntry) configuration() (map[string]any, error) {
	invalid := errors.New("unsupported or incomplete security rule configuration")
	if entry.UUID == "" || !plainAttributes(entry.Attributes) {
		return nil, invalid
	}
	config := map[string]any{"name": entry.Name}
	for _, field := range entry.Fields {
		if !plainAttributes(field.Attributes) || field.XMLName.Space != "" {
			return nil, invalid
		}
		key := strings.ReplaceAll(field.XMLName.Local, "-", "_")
		var value any
		switch field.XMLName.Local {
		case "action":
			if !slices.Contains([]string{"allow", "deny", "drop", "reset-client", "reset-server", "reset-both"}, field.Value) {
				return nil, invalid
			}
			value = field.Value
		case "rule-type":
			if field.Value != "universal" {
				return nil, invalid
			}
			value = field.Value
		case "disabled", "log-start", "log-end", "negate-source", "negate-destination", "icmp-unreachable", "disable-inspect":
			if field.Value != "yes" && field.Value != "no" {
				return nil, invalid
			}
			value = field.Value == "yes"
		case "group-tag", "log-setting", "schedule":
			if strings.TrimSpace(field.Value) == "" {
				return nil, invalid
			}
			value = field.Value
		case "from", "to", "source", "destination", "source-user", "application", "service", "category", "tag":
			members, ok := field.members()
			if !ok {
				return nil, invalid
			}
			if key != "category" && key != "tag" {
				key = ruleSets[key]
				// cty serializes string sets in lexical order. Preserve lists as-is.
				slices.SortFunc(members, func(a, b any) int { return strings.Compare(a.(string), b.(string)) })
			}
			value = members
		default:
			return nil, invalid
		}
		if config[key] != nil || (len(field.Children) != 0 && strings.TrimSpace(field.Value) != "") {
			return nil, invalid
		}
		config[key] = value
	}
	for _, key := range []string{"rule_type", "action", "source_zones", "destination_zones", "source_addresses", "destination_addresses", "applications", "services"} {
		if config[key] == nil {
			return nil, invalid
		}
	}
	return config, nil
}

var ruleSets = map[string]string{
	"from": "source_zones", "to": "destination_zones", "source": "source_addresses", "destination": "destination_addresses",
	"source_user": "source_users", "application": "applications", "service": "services",
}

func (n *configNode) members() ([]any, bool) {
	if strings.TrimSpace(n.Value) != "" || len(n.Children) == 0 {
		return nil, false
	}
	members := make([]any, len(n.Children))
	for i, child := range n.Children {
		if child.XMLName != (xml.Name{Local: "member"}) || !plainAttributes(child.Attributes) || len(child.Children) != 0 || strings.TrimSpace(child.Value) == "" {
			return nil, false
		}
		members[i] = child.Value
	}
	return members, true
}

type natField struct {
	name string
	kind string // text, flag, port, members or object
	// The provider replaces a missing value with its own default.
	required bool
	fields   map[string]natField
}

var (
	natInterface = map[string]natField{
		"interface":   {name: "interface", kind: "text"},
		"ip":          {name: "ip", kind: "text"},
		"floating-ip": {name: "floating_ip", kind: "text"},
	}
	natPool = map[string]natField{
		"interface-address":  {name: "interface_address", kind: "object", fields: natInterface},
		"translated-address": {name: "translated_address", kind: "members"},
	}
	// Descriptions, audit comments and Panorama targets are not accepted.
	natFields = map[string]natField{
		"nat-type":                     {name: "nat_type", kind: "text", required: true},
		"service":                      {name: "service", kind: "text", required: true},
		"to-interface":                 {name: "to_interface", kind: "text", required: true},
		"from":                         {name: "source_zones", kind: "members", required: true},
		"to":                           {name: "destination_zone", kind: "members", required: true},
		"source":                       {name: "source_addresses", kind: "members", required: true},
		"destination":                  {name: "destination_addresses", kind: "members", required: true},
		"tag":                          {name: "tag", kind: "members"},
		"group-tag":                    {name: "group_tag", kind: "text"},
		"disabled":                     {name: "disabled", kind: "flag"},
		"active-active-device-binding": {name: "active_active_device_binding", kind: "text"},
		"source-translation": {name: "source_translation", kind: "object", fields: map[string]natField{
			"dynamic-ip-and-port": {name: "dynamic_ip_and_port", kind: "object", fields: natPool},
			"dynamic-ip": {name: "dynamic_ip", kind: "object", fields: map[string]natField{
				"translated-address": {name: "translated_address", kind: "members"},
				"fallback":           {name: "fallback", kind: "object", fields: natPool},
			}},
			"static-ip": {name: "static_ip", kind: "object", fields: map[string]natField{
				"translated-address": {name: "translated_address", kind: "text"},
				"bi-directional":     {name: "bi_directional", kind: "text", required: true},
			}},
		}},
		"destination-translation": {name: "destination_translation", kind: "object", fields: map[string]natField{
			"translated-address": {name: "translated_address", kind: "text"},
			"translated-port":    {name: "translated_port", kind: "port"},
			"dns-rewrite": {name: "dns_rewrite", kind: "object", fields: map[string]natField{
				"direction": {name: "direction", kind: "text", required: true},
			}},
		}},
		"dynamic-destination-translation": {name: "dynamic_destination_translation", kind: "object", fields: map[string]natField{
			"translated-address": {name: "translated_address", kind: "text"},
			"translated-port":    {name: "translated_port", kind: "port"},
			"distribution":       {name: "distribution", kind: "text", required: true},
		}},
	}
)

func (entry *ruleEntry) natConfiguration() (map[string]any, error) {
	if entry.UUID == "" || !plainAttributes(entry.Attributes) {
		return nil, errors.New("unsupported or incomplete NAT rule configuration")
	}
	config, err := natObject(entry.Fields, natFields)
	if err != nil {
		return nil, err
	}
	config["name"] = entry.Name
	return config, nil
}

func natObject(nodes []configNode, fields map[string]natField) (map[string]any, error) {
	config := make(map[string]any, len(nodes))
	for i := range nodes {
		node := &nodes[i]
		field, ok := fields[node.XMLName.Local]
		if !ok || node.XMLName.Space != "" || !plainAttributes(node.Attributes) || config[field.name] != nil {
			return nil, errors.New("unsupported NAT rule field")
		}
		invalid := fmt.Errorf("unsupported NAT rule value for %s", field.name)
		text := strings.TrimSpace(node.Value)
		if nested := field.kind == "members" || field.kind == "object"; nested && text != "" || !nested && (text == "" || len(node.Children) != 0) {
			return nil, invalid
		}
		switch field.kind {
		case "text":
			config[field.name] = node.Value
		case "flag":
			if text != "yes" && text != "no" {
				return nil, invalid
			}
			config[field.name] = text == "yes"
		case "port":
			port, err := strconv.ParseUint(text, 10, 16)
			if err != nil {
				return nil, invalid
			}
			config[field.name] = float64(port) // as decoded from the provider state
		case "members":
			members, ok := node.members()
			if !ok {
				return nil, invalid
			}
			config[field.name] = members
		case "object":
			object, err := natObject(node.Children, field.fields)
			if err != nil {
				return nil, err
			}
			config[field.name] = object
		}
	}
	for _, name := range slices.Sorted(maps.Keys(fields)) {
		if field := fields[name]; field.required && config[field.name] == nil {
			return nil, fmt.Errorf("the rule has no %s; set it on the device, because provider 2.0.15 would add its default", field.name)
		}
	}
	return config, nil
}
