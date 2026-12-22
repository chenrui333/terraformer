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
	"strings"

	"github.com/PaloAltoNetworks/pango"
	"github.com/PaloAltoNetworks/pango/util"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat"
)

const ruleService = "security_policy_rules"

// SecurityPolicyRulesImportState is non-exhaustive. The distinct security_policy
// importer takes ownership of every rule at the location and is never used here.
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

type securityRulesGenerator struct {
	terraformutils.Service
	location objectLocation
	selected ruleSelection
	client   *pango.Client
	guards   [2]string
	expected []map[string]any
}

func (g *securityRulesGenerator) ParseFilters(raw []string) error {
	filters, err := terraformutils.ParseFilters(raw)
	if err != nil {
		return err
	}
	var id string
	for _, f := range filters {
		kind := strings.TrimPrefix(f.ServiceName, "panos_")
		if kind != ruleService {
			if _, known := v2Type("panos_" + kind); !known {
				return errors.New("panos v2: security rules require typed filters")
			}
			continue
		}
		if id != "" || f.FieldPath != "id" || len(f.AcceptableValues) != 1 {
			return errors.New("panos v2: specify exactly one security_policy_rules ID")
		}
		id = f.AcceptableValues[0]
	}
	data, err := base64.StdEncoding.Strict().DecodeString(id)
	var selected ruleSelection
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err != nil || decoder.Decode(&selected) != nil || decoder.Decode(new(any)) != io.EOF ||
		g.location.kind != "vsys" || !reflect.DeepEqual(selected.Location, g.location.object()) || len(selected.Names) == 0 {
		return errors.New("panos v2: expected a security_policy_rules ID for the selected firewall vsys")
	}
	pos := selected.Position
	if !pos.Directly || (pos.Where != "before" && pos.Where != "after") || strings.TrimSpace(pos.Pivot) == "" || pos.Pivot == "*" {
		return errors.New("panos v2: security rules must be directly before or after an explicit pivot")
	}
	seen := map[string]bool{pos.Pivot: true}
	for _, name := range selected.Names {
		// The discovery client's AsEntryXpath uses single quotes without escaping.
		if seen[name] || strings.TrimSpace(name) == "" || strings.ContainsAny(name, "'*\r\n") ||
			name == "rule1" || name == "intrazone-default" || name == "interzone-default" {
			return errors.New("panos v2: expected distinct non-default rule names excluding the pivot")
		}
		seen[name] = true
	}
	g.selected = selected
	g.Filter = []terraformutils.ResourceFilter{{ServiceName: ruleService, FieldPath: "id", AcceptableValues: []string{id}}}
	return nil
}

// Check the complete order by name only. Neither guard is imported. A partial,
// reordered, non-contiguous or unanchored selection must not induce a move.
func (g *securityRulesGenerator) readGuards() ([2]string, error) {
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
	path := append(util.VsysXpathPrefix(g.location.name), "rulebase", "security", "rules", "entry", "@name")
	if _, err := g.client.Get(path, nil, &response); err != nil || response.Status != "success" {
		return guards, guidance("cannot read security rule order")
	}
	if result := response.Result; result.Total != "" && result.Count != "" && result.Total != result.Count {
		return guards, guidance("the device returned an incomplete security rule list")
	}
	names := g.selected.Names
	start := -1
	seen := make(map[string]bool, len(response.Result.Entries))
	for i, entry := range response.Result.Entries {
		if strings.TrimSpace(entry.Name) == "" || seen[entry.Name] {
			return guards, guidance("ambiguous security rule order")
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
			return guards, guidance("security rules must be present, contiguous and in the requested order")
		}
	}
	guards = [2]string{response.Result.Entries[start-1].Name, response.Result.Entries[end].Name}
	pos := g.selected.Position
	if pos.Where == "after" && guards[0] != pos.Pivot || pos.Where == "before" && guards[1] != pos.Pivot {
		return guards, guidance("security rule position would require a move")
	}
	return guards, nil
}

func (g *securityRulesGenerator) InitResources() error {
	if len(g.selected.Names) == 0 {
		return guidance("explicit security rule selection required")
	}
	g.client = &pango.Client{CheckEnvironment: true, VerifyCertificate: true, Logging: pango.LogQuiet}
	if err := g.client.Initialize(); err != nil {
		return err
	}
	model := g.client.SystemInfo["model"]
	if model == "" || model == "Panorama" || strings.HasPrefix(model, "M-") {
		return guidance("security rules require a firewall")
	}
	guards, err := g.readGuards()
	if err != nil {
		return err
	}
	g.guards = guards
	g.expected = make([]map[string]any, len(g.selected.Names))
	for i, name := range g.selected.Names {
		path := append(util.VsysXpathPrefix(g.location.name), "rulebase", "security", "rules", util.AsEntryXpath([]string{name}))
		var response struct {
			XMLName xml.Name        `xml:"response"`
			Status  string          `xml:"status,attr"`
			Entries []securityEntry `xml:"result>entry"`
		}
		if _, err := g.client.Get(path, nil, &response); err != nil || response.Status != "success" || len(response.Entries) != 1 || response.Entries[0].Name != name {
			return guidance("cannot read selected security rule")
		}
		g.expected[i], err = response.Entries[0].configuration()
		if err != nil {
			return guidance("rule %d: %s", i+1, err)
		}
	}
	id := g.Filter[0].AcceptableValues[0]
	canonical, err := json.Marshal(g.selected)
	if err != nil {
		return err
	}
	r := terraformutils.NewSimpleResource(id, fmt.Sprintf("rules_%x", sha256.Sum256(canonical)), "panos_security_policy_rules", "panos", nil)
	r.InstanceState.Meta = map[string]any{
		tfcompat.MetaKeyImportBeforeRead:       true,
		tfcompat.MetaKeyPreserveIDAfterRefresh: true,
	}
	g.Resources = []terraformutils.Resource{r}
	return nil
}

func (g *securityRulesGenerator) PostConvertHook() error {
	if len(g.Resources) != 1 || g.Resources[0].InstanceState.ID != g.Filter[0].AcceptableValues[0] {
		return errors.New("panos v2: security rule group lost during refresh")
	}
	r := &g.Resources[0]
	var state struct {
		Location map[string]any   `json:"location"`
		Position rulePosition     `json:"position"`
		Rules    []map[string]any `json:"rules"`
	}
	if err := json.Unmarshal(r.InstanceState.TypedAttributes, &state); err != nil {
		return errors.New("panos v2: invalid security rule state")
	}
	removeNull := func(_ string, value any) bool { return value == nil }
	maps.DeleteFunc(state.Location, removeNull)
	// ReadMany can return just the surviving rules. Read also clears position
	// when movement is required. Never repair either case from discovery.
	if !reflect.DeepEqual(state.Location, g.selected.Location) || state.Position != g.selected.Position || len(state.Rules) != len(g.expected) {
		return errors.New("panos v2: security rule location, membership or position changed during refresh")
	}
	rules := make([]any, len(state.Rules))
	for i, rule := range state.Rules {
		maps.DeleteFunc(rule, removeNull)
		if !reflect.DeepEqual(rule, g.expected[i]) {
			return fmt.Errorf("panos v2: rule %d changed order or configuration during refresh", i+1)
		}
		rules[i] = rule
	}
	guards, err := g.readGuards()
	if err != nil || guards != g.guards {
		return errors.New("panos v2: security rule boundaries changed during refresh")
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
type securityEntry struct {
	Name       string      `xml:"name,attr"`
	UUID       string      `xml:"uuid,attr"`
	Attributes []xml.Attr  `xml:",any,attr"`
	Fields     []ruleField `xml:",any"`
}

type ruleField struct {
	XMLName    xml.Name
	Attributes []xml.Attr  `xml:",any,attr"`
	Value      string      `xml:",chardata"`
	Children   []ruleField `xml:",any"`
}

func (entry *securityEntry) configuration() (map[string]any, error) {
	invalid := errors.New("unsupported or incomplete security rule configuration")
	if entry.UUID == "" || len(entry.Attributes) != 0 {
		return nil, invalid
	}
	config := map[string]any{"name": entry.Name}
	for _, field := range entry.Fields {
		if len(field.Attributes) != 0 || field.XMLName.Space != "" {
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
			if strings.TrimSpace(field.Value) != "" || len(field.Children) == 0 {
				return nil, invalid
			}
			members := make([]any, len(field.Children))
			for i, child := range field.Children {
				if child.XMLName != (xml.Name{Local: "member"}) || len(child.Attributes) != 0 || len(child.Children) != 0 || strings.TrimSpace(child.Value) == "" {
					return nil, invalid
				}
				members[i] = child.Value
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
