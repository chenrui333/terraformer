// SPDX-License-Identifier: Apache-2.0

package terraformutils

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"regexp"
	"sort"
	"strings"

	"github.com/chenrui333/terraformer/terraformutils/typedjson"
	"github.com/hashicorp/hcl/v2/hclwrite"
)

var (
	unsafeChars       = regexp.MustCompile(`[^0-9A-Za-z_\-]`)
	hclObjectKeyChars = regexp.MustCompile(`^[A-Za-z_][0-9A-Za-z_-]*$`)
	hclReservedKeys   = map[string]struct{}{
		"false": {},
		"for":   {},
		"if":    {},
		"in":    {},
		"null":  {},
		"true":  {},
	}
)

func Print(data interface{}, mapsObjects map[string]struct{}, format string, sort bool) ([]byte, error) {
	switch format {
	case "hcl":
		return hclPrint(data, mapsObjects, nil, sort)
	case "json":
		return jsonPrint(data)
	}
	return []byte{}, errors.New("error: unknown output format")
}

type resourceArguments map[string]map[string]struct{}

func hclPrint(data interface{}, mapsObjects map[string]struct{}, arguments resourceArguments, sort bool) ([]byte, error) {
	if root, ok := data.(map[string]any); ok && len(root) == 1 {
		if flat, ok, err := scalarHCL(root, sort); ok {
			return flat, err
		}
	}
	dataBytesJSON, err := json.Marshal(data)
	if err != nil {
		return nil, fmt.Errorf("error marshalling terraform data to json: %w", err)
	}
	root, err := typedjson.UnmarshalObject(dataBytesJSON)
	if err != nil {
		return nil, fmt.Errorf("error parsing terraform json: %w", err)
	}

	var b strings.Builder
	if err := hclWriteRoot(&b, root, mapsObjects, arguments, sort); err != nil {
		return nil, fmt.Errorf("error writing HCL: %w", err)
	}
	return hclwrite.Format([]byte(b.String())), nil
}

// Scalar blocks need only ASCII attribute alignment. Avoid a JSON round trip
// and a second full tokenization for these inventories. Complex expressions,
// heredocs and typed containers use the general writer and HCL formatter.
// Publication still parses the resulting files and checks state identities.
func scalarHCL(root map[string]any, sorted bool) ([]byte, bool, error) {
	var b strings.Builder
	block := func(header, label string, body map[string]any) (bool, error) {
		if body == nil {
			return false, nil
		}
		width := 0
		for key, v := range body {
			if !isSafeHCLObjectKey(key) {
				return false, nil
			}
			switch value := v.(type) {
			case string:
				if strings.HasPrefix(value, "<<") || strings.Contains(value, "%{") {
					return false, nil
				}
				if strings.Contains(value, "${") && !simpleTraversal.MatchString(value) {
					return false, nil
				}
			case nil, bool, json.Number, int, int64, float64:
			default:
				return false, nil
			}
			width = max(width, len(key))
		}
		b.WriteString(header)
		b.WriteString(quoteHCLLabel(label))
		b.WriteString(" {\n")
		for _, k := range orderedHCLKeys(body, sorted) {
			b.WriteString("  ")
			b.WriteString(k)
			b.WriteString(strings.Repeat(" ", width-len(k)))
			b.WriteString(" = ")
			if err := hclWriteTerraformValue(&b, body[k], 2, sorted); err != nil {
				return true, err
			}
			b.WriteByte('\n')
		}
		b.WriteString("}\n")
		return true, nil
	}
	outputs, isOutput := root["output"]
	if !isOutput {
		outputs = root["resource"]
	}
	write := func(name string, entry map[string]any) (bool, error) {
		if isOutput {
			return block("output ", name, entry)
		}
		header := "resource " + quoteHCLLabel(name) + " "
		for _, label := range orderedHCLKeys(entry, sorted) {
			if b.Len() != 0 {
				b.WriteByte('\n')
			}
			body, _ := entry[label].(map[string]any)
			if ok, err := block(header, label, body); !ok || err != nil {
				return ok, err
			}
		}
		return true, nil
	}
	var ok bool
	var err error
	switch section := outputs.(type) {
	case map[string]map[string]any:
		ok, err = scalarEntries(section, sorted, write)
	case map[string]any:
		ok, err = scalarEntries(section, sorted, write)
	}
	if !ok || err != nil {
		return nil, ok, err
	}
	return []byte(b.String()), true, nil
}

func scalarEntries[T any](section map[string]T, sorted bool, write func(string, map[string]any) (bool, error)) (bool, error) {
	if section == nil {
		return false, nil
	}
	for _, name := range orderedHCLKeys(section, sorted) {
		entry, _ := any(section[name]).(map[string]any)
		if entry == nil {
			return false, nil
		}
		if ok, err := write(name, entry); !ok || err != nil {
			return ok, err
		}
	}
	return true, nil
}

var simpleTraversal = regexp.MustCompile(`^\$\{[A-Za-z_][A-Za-z0-9_-]*(\.[A-Za-z_][A-Za-z0-9_-]*)+\}$`)

func hclWriteRoot(b *strings.Builder, root map[string]interface{}, mapsObjects map[string]struct{}, arguments resourceArguments, sortOutput bool) error {
	for _, key := range orderedHCLKeys(root, sortOutput) {
		switch key {
		case "provider", "output":
			if err := hclWriteLabeledBlocks(b, key, root[key], "", 0, mapsObjects, sortOutput); err != nil {
				return err
			}
		case "resource", "data":
			types, ok := root[key].(map[string]interface{})
			if !ok {
				return fmt.Errorf("%s section is %T", key, root[key])
			}
			for _, typ := range orderedHCLKeys(types, sortOutput) {
				paths := mapsObjects
				if arguments != nil {
					paths = arguments[typ]
				}
				if err := hclWriteLabeledBlocks(b, key, types[typ], typ, 0, paths, sortOutput); err != nil {
					return err
				}
			}
		case "terraform":
			body, ok := root[key].(map[string]interface{})
			if !ok {
				return fmt.Errorf("terraform section is %T", root[key])
			}
			b.WriteString("terraform {\n")
			for _, name := range orderedHCLKeys(body, sortOutput) {
				var err error
				switch name {
				case "backend":
					err = hclWriteLabeledBlocks(b, name, body[name], "", 2, mapsObjects, sortOutput)
				case "required_providers":
					err = hclWriteRequiredProviders(b, body[name], 2, sortOutput)
				default:
					err = hclWriteConfigEntry(b, name, body[name], name, 2, mapsObjects, sortOutput)
				}
				if err != nil {
					return err
				}
			}
			b.WriteString("}\n")
		default:
			if err := hclWriteConfigEntry(b, key, root[key], key, 0, mapsObjects, sortOutput); err != nil {
				return err
			}
		}
	}
	return nil
}

func hclWriteLabeledBlocks(b *strings.Builder, kind string, value interface{}, typ string, indent int, mapsObjects map[string]struct{}, sortOutput bool) error {
	blocks, ok := value.(map[string]interface{})
	if !ok {
		return fmt.Errorf("%s section is %T", kind, value)
	}
	padding := strings.Repeat(" ", indent)
	header := padding + kind
	if typ != "" {
		header += " " + quoteHCLLabel(typ)
	}
	for _, label := range orderedHCLKeys(blocks, sortOutput) {
		body, ok := blocks[label].(map[string]interface{})
		if !ok {
			return fmt.Errorf("%s %s body is %T", kind, label, blocks[label])
		}
		// Add spacing between top-level declarations without rewriting heredoc content.
		if indent == 0 && typ != "" && b.Len() > 0 {
			b.WriteByte('\n')
		}
		fmt.Fprintf(b, "%s %s {\n", header, quoteHCLLabel(label))
		if err := hclWriteBlockBody(b, body, "", indent+2, mapsObjects, sortOutput); err != nil {
			return err
		}
		b.WriteString(padding + "}\n")
	}
	return nil
}

func hclWriteBlockBody(b *strings.Builder, body map[string]interface{}, parentPath string, indent int, mapsObjects map[string]struct{}, sortOutput bool) error {
	for _, key := range orderedHCLKeys(body, sortOutput) {
		path := key
		if parentPath != "" {
			path = parentPath + "." + key
		}
		if err := hclWriteConfigEntry(b, key, body[key], path, indent, mapsObjects, sortOutput); err != nil {
			return err
		}
	}
	return nil
}

func hclWriteRequiredProviders(b *strings.Builder, value interface{}, indent int, sortOutput bool) error {
	indentText := strings.Repeat(" ", indent)
	b.WriteString(indentText + "required_providers {\n")
	providers := map[string]interface{}{}
	switch value := value.(type) {
	case []interface{}:
		for _, item := range value {
			itemMap, ok := item.(map[string]interface{})
			if !ok {
				return fmt.Errorf("required_providers entry is %T", item)
			}
			for provider, config := range itemMap {
				providers[provider] = config
			}
		}
	case map[string]interface{}:
		providers = value
	default:
		return fmt.Errorf("required_providers is %T", value)
	}
	for _, provider := range orderedHCLKeys(providers, sortOutput) {
		b.WriteString(strings.Repeat(" ", indent+2) + formatMapKey(provider) + " = ")
		if err := hclWriteTerraformValue(b, providers[provider], indent+2, sortOutput); err != nil {
			return err
		}
		b.WriteString("\n")
	}
	b.WriteString(indentText + "}\n")
	return nil
}

func hclWriteConfigEntry(b *strings.Builder, key string, value interface{}, path string, indent int, mapsObjects map[string]struct{}, sortOutput bool) error {
	indentText := strings.Repeat(" ", indent)
	if valueMap, ok := value.(map[string]interface{}); ok {
		if _, isMapObject := mapsObjects[path]; !isMapObject {
			b.WriteString(indentText + formatMapKey(key) + " {\n")
			if err := hclWriteBlockBody(b, valueMap, path, indent+2, mapsObjects, sortOutput); err != nil {
				return err
			}
			b.WriteString(indentText + "}\n")
			return nil
		}
	}
	if valueList, ok := value.([]interface{}); ok && hclListShouldRenderAsBlocks(valueList, path, mapsObjects) {
		for _, item := range valueList {
			itemMap := item.(map[string]interface{})
			b.WriteString(indentText + formatMapKey(key) + " {\n")
			if err := hclWriteBlockBody(b, itemMap, path, indent+2, mapsObjects, sortOutput); err != nil {
				return err
			}
			b.WriteString(indentText + "}\n")
		}
		return nil
	}
	b.WriteString(indentText + formatMapKey(key) + " = ")
	if err := hclWriteTerraformValue(b, value, indent, sortOutput); err != nil {
		return err
	}
	b.WriteString("\n")
	return nil
}

func hclListShouldRenderAsBlocks(value []interface{}, path string, mapsObjects map[string]struct{}) bool {
	if len(value) == 0 {
		return false
	}
	if _, isMapObject := mapsObjects[path]; isMapObject {
		return false
	}
	for _, item := range value {
		if _, ok := item.(map[string]interface{}); !ok {
			return false
		}
	}
	return true
}

func hclWriteTerraformValue(b *strings.Builder, value interface{}, indent int, sortOutput bool) error {
	switch value := value.(type) {
	case map[string]interface{}:
		return hclWriteTerraformMap(b, value, indent, sortOutput)
	case []interface{}:
		return hclWriteTerraformList(b, value, indent, sortOutput)
	case string:
		if strings.HasPrefix(value, "<<") {
			b.WriteString(formatHeredoc(value))
			return nil
		}
		b.WriteString(quoteRawHCLString(value))
		return nil
	default:
		raw, err := json.Marshal(value)
		if err != nil {
			return err
		}
		b.Write(raw)
		return nil
	}
}

func hclWriteTerraformMap(b *strings.Builder, value map[string]interface{}, indent int, sortOutput bool) error {
	if len(value) == 0 {
		b.WriteString("{}")
		return nil
	}
	b.WriteString("{\n")
	childIndent := strings.Repeat(" ", indent+2)
	for _, key := range orderedHCLKeys(value, sortOutput) {
		b.WriteString(childIndent + formatMapKey(key) + " = ")
		if err := hclWriteTerraformValue(b, value[key], indent+2, sortOutput); err != nil {
			return err
		}
		b.WriteString("\n")
	}
	b.WriteString(strings.Repeat(" ", indent) + "}")
	return nil
}

func hclWriteTerraformList(b *strings.Builder, value []interface{}, indent int, sortOutput bool) error {
	if len(value) == 0 {
		b.WriteString("[]")
		return nil
	}
	b.WriteString("[\n")
	childIndent := strings.Repeat(" ", indent+2)
	for _, item := range value {
		b.WriteString(childIndent)
		if err := hclWriteTerraformValue(b, item, indent+2, sortOutput); err != nil {
			return err
		}
		b.WriteString(",\n")
	}
	b.WriteString(strings.Repeat(" ", indent) + "]")
	return nil
}

func quoteRawHCLString(value string) string {
	raw, _ := json.Marshal(value)
	if !strings.ContainsAny(value, "\b\f") {
		return string(raw)
	}
	// HCL does not accept JSON's short backspace/form-feed escapes.
	// Advance over escape pairs so literal backslashes are never rewritten.
	var b strings.Builder
	for i := 0; i < len(raw); i++ {
		if raw[i] == '\\' {
			i++
			switch raw[i] {
			case 'b':
				b.WriteString(`\u0008`)
				continue
			case 'f':
				b.WriteString(`\u000c`)
				continue
			}
			b.WriteByte('\\')
		}
		b.WriteByte(raw[i])
	}
	return b.String()
}

func formatHeredoc(value string) string {
	lines := strings.Split(value, "\n")
	if len(lines) < 3 {
		return value
	}
	jsonTest := strings.Join(lines[1:len(lines)-1], "\n")
	var formatted bytes.Buffer
	if err := json.Indent(&formatted, []byte(jsonTest), "", "  "); err != nil {
		return value
	}
	return lines[0] + "\n" + formatted.String() + "\n" + lines[len(lines)-1]
}

func orderedHCLKeys[T any](value map[string]T, sortOutput bool) []string {
	keys := make([]string, 0, len(value))
	for key := range value {
		keys = append(keys, key)
	}
	if sortOutput {
		sort.Strings(keys)
	}
	return keys
}

func formatMapKey(key string) string {
	if isSafeHCLObjectKey(key) {
		return key
	}
	return quoteHCLString(key)
}

func isSafeHCLObjectKey(key string) bool {
	if !hclObjectKeyChars.MatchString(key) {
		return false
	}
	_, reserved := hclReservedKeys[key]
	return !reserved
}

func quoteHCLLabel(key string) string {
	return quoteRawHCLString(key)
}

func quoteHCLString(value string) string {
	return quoteRawHCLString(escapeTerraformTemplateMarkers(value))
}

func escapeTerraformTemplateMarkers(value string) string {
	value = strings.ReplaceAll(value, "${", "$${")
	value = strings.ReplaceAll(value, "%{", "%%{")
	return value
}

func hclPrintManifestResources(resources []Resource, sortOutput bool) ([]byte, error) {
	if len(resources) == 0 {
		return []byte{}, nil
	}

	resources = append([]Resource{}, resources...)
	if sortOutput {
		sort.Slice(resources, func(i, j int) bool {
			return resources[i].ResourceName < resources[j].ResourceName
		})
	}

	var b strings.Builder
	for i, res := range resources {
		if i > 0 {
			b.WriteString("\n\n")
		}
		fmt.Fprintf(&b, "resource %s %s {\n", quoteHCLLabel(res.InstanceInfo.Type), quoteHCLLabel(res.ResourceName))
		item := manifestConfigAttributes(res.Item)
		for _, key := range sortedHCLKeys(item) {
			b.WriteString("  " + formatMapKey(key) + " = ")
			if err := hclWriteValue(&b, item[key], 2, sortOutput); err != nil {
				return nil, err
			}
			b.WriteString("\n")
		}
		b.WriteString("}")
	}
	b.WriteString("\n")
	return []byte(b.String()), nil
}

func manifestConfigAttributes(item map[string]interface{}) map[string]interface{} {
	attributes := make(map[string]interface{}, len(item))
	for key, value := range item {
		if key == "object" || value == nil {
			continue
		}
		attributes[key] = value
	}
	return attributes
}

func hclWriteValue(b *strings.Builder, value interface{}, indent int, sortOutput bool) error {
	switch value := value.(type) {
	case map[string]interface{}:
		return hclWriteMap(b, value, indent, sortOutput)
	case []interface{}:
		return hclWriteList(b, value, indent, sortOutput)
	case string:
		b.WriteString(quoteHCLString(value))
		return nil
	default:
		raw, err := json.Marshal(value)
		if err != nil {
			return err
		}
		b.Write(raw)
		return nil
	}
}

func hclWriteMap(b *strings.Builder, value map[string]interface{}, indent int, sortOutput bool) error {
	if len(value) == 0 {
		b.WriteString("{}")
		return nil
	}

	b.WriteString("{\n")
	childIndent := strings.Repeat(" ", indent+2)
	for _, key := range sortedHCLKeys(value) {
		b.WriteString(childIndent + formatMapKey(key) + " = ")
		if err := hclWriteValue(b, value[key], indent+2, sortOutput); err != nil {
			return err
		}
		b.WriteString("\n")
	}
	b.WriteString(strings.Repeat(" ", indent) + "}")
	return nil
}

func hclWriteList(b *strings.Builder, value []interface{}, indent int, sortOutput bool) error {
	if len(value) == 0 {
		b.WriteString("[]")
		return nil
	}

	b.WriteString("[\n")
	childIndent := strings.Repeat(" ", indent+2)
	for _, item := range value {
		b.WriteString(childIndent)
		if err := hclWriteValue(b, item, indent+2, sortOutput); err != nil {
			return err
		}
		b.WriteString(",\n")
	}
	b.WriteString(strings.Repeat(" ", indent) + "]")
	return nil
}

func sortedHCLKeys(value map[string]interface{}) []string {
	keys := make([]string, 0, len(value))
	for key := range value {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func appendHCLSection(base []byte, section []byte) []byte {
	base = bytes.TrimRight(base, "\n")
	section = bytes.TrimLeft(section, "\n")
	if len(bytes.TrimSpace(base)) == 0 {
		return section
	}
	if len(bytes.TrimSpace(section)) == 0 {
		return base
	}
	out := append([]byte{}, base...)
	out = append(out, '\n', '\n')
	out = append(out, section...)
	return out
}

func escapeRune(s string) string {
	return fmt.Sprintf("-%04X-", s)
}

// Sanitize name for terraform style
func TfSanitize(name string) string {
	name = unsafeChars.ReplaceAllStringFunc(name, escapeRune)
	name = "tfer--" + name
	return name
}

// Print hcl file from TerraformResource + provider
func HclPrintResource(resources []Resource, providerData map[string]interface{}, output string, sort bool) ([]byte, error) {
	resourcesByType := map[string]map[string]interface{}{}
	arguments := resourceArguments{}
	manifestResources := make([]Resource, 0)
	manifestResourceNames := map[string]struct{}{}
	indexRe := regexp.MustCompile(`\.[0-9]+`)
	for _, res := range resources {
		if output == "hcl" && res.InstanceInfo.Type == "kubernetes_manifest" {
			if _, exists := manifestResourceNames[res.ResourceName]; exists {
				log.Printf("[ERR]: duplicate resource found: %s.%s", res.InstanceInfo.Type, res.ResourceName)
				continue
			}
			manifestResourceNames[res.ResourceName] = struct{}{}
			manifestResources = append(manifestResources, res)
			continue
		}

		r := resourcesByType[res.InstanceInfo.Type]
		if r == nil {
			r = make(map[string]interface{})
			resourcesByType[res.InstanceInfo.Type] = r
		}

		if r[res.ResourceName] != nil {
			log.Printf("[ERR]: duplicate resource found: %s.%s", res.InstanceInfo.Type, res.ResourceName)
			continue
		}

		r[res.ResourceName] = res.Item
		if output != "hcl" {
			continue
		}
		typ := res.InstanceInfo.Type
		paths := arguments[typ]
		if paths == nil {
			paths = make(map[string]struct{})
			arguments[typ] = paths
		}
		for _, key := range res.ObjectArguments {
			paths[key] = struct{}{}
		}
		for k := range res.InstanceState.Attributes {
			if strings.HasSuffix(k, ".%") {
				key := strings.TrimSuffix(k, ".%")
				paths[indexRe.ReplaceAllString(key, "")] = struct{}{}
			}
		}
	}

	data := map[string]interface{}{}
	if len(resourcesByType) > 0 {
		data["resource"] = resourcesByType
	}
	if len(providerData) > 0 {
		data["provider"] = providerData
	}
	if output != "hcl" {
		return Print(data, nil, output, sort)
	}
	var err error
	var hclBytes []byte
	if len(manifestResources) > 0 {
		if len(data) > 0 {
			hclBytes, err = hclPrint(data, nil, arguments, sort)
			if err != nil {
				return []byte{}, err
			}
		}
		manifestBytes, err := hclPrintManifestResources(manifestResources, sort)
		if err != nil {
			return []byte{}, err
		}
		return appendHCLSection(hclBytes, manifestBytes), nil
	}

	return hclPrint(data, nil, arguments, sort)
}
