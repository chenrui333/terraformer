// SPDX-License-Identifier: Apache-2.0

package terraformutils

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"iter"
	"log"
	"slices"
	"sort"
	"strings"

	"github.com/chenrui333/terraformer/internal/lazyregexp"
	"github.com/chenrui333/terraformer/internal/sorting"
	"github.com/chenrui333/terraformer/terraformutils/typedjson"
	"github.com/hashicorp/hcl/v2/hclwrite"
)

var (
	unsafeChars       = lazyregexp.New(`[^0-9A-Za-z_\-]`)
	hclObjectKeyChars = lazyregexp.New(`^[A-Za-z_][0-9A-Za-z_-]*$`)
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
		return hclPrint(data, mapsObjects, sort)
	case "json":
		return jsonPrint(data)
	}
	return []byte{}, errors.New("error: unknown output format")
}

func hclPrint(data interface{}, mapsObjects map[string]struct{}, sort bool) ([]byte, error) {
	dataBytesJSON, err := json.Marshal(data)
	if err != nil {
		return nil, fmt.Errorf("error marshalling terraform data to json: %w", err)
	}
	root, err := typedjson.UnmarshalObject(dataBytesJSON)
	if err != nil {
		return nil, fmt.Errorf("error parsing terraform json: %w", err)
	}

	var b bytes.Buffer
	if err := hclWriteRoot(&b, root, mapsObjects, sort); err != nil {
		return nil, fmt.Errorf("error writing HCL: %w", err)
	}
	return hclwrite.Format(b.Bytes()), nil
}

// An HCLBlock is one labeled top-level block. Outputs have no Type.
type HCLBlock struct {
	Kind, Type, Name string
	Body             map[string]any
	// Arguments are the paths in Body to write as attributes, not nested blocks.
	Arguments map[string]struct{}
}

// Bytes to collect before each write of a configuration file.
const hclChunk = 32 << 10

// WriteHCLBlocks formats each block on its own. The result matches formatting
// the complete file, because blocks do not affect each other's alignment, but
// no more than one chunk or block has to be resident.
func WriteHCLBlocks(dst io.Writer, blocks iter.Seq[HCLBlock], sorted bool) error {
	var b bytes.Buffer
	var keys []string // Reused by each block.
	first := true
	for block := range blocks {
		if !first && block.Type != "" {
			b.WriteByte('\n')
		}
		first = false
		if err := writeHCLBlock(&b, block, sorted, &keys); err != nil {
			return err
		}
		if b.Len() >= hclChunk {
			if _, err := b.WriteTo(dst); err != nil {
				return err
			}
		}
	}
	_, err := b.WriteTo(dst)
	return err
}

func writeHCLBlock(b *bytes.Buffer, block HCLBlock, sorted bool, keys *[]string) error {
	if block.Type == "kubernetes_manifest" {
		return hclWriteManifest(b, block, sorted)
	}
	if ok, err := writeScalarBlock(b, block, sorted, keys); ok || err != nil {
		return err
	}
	labeled := map[string]any{block.Name: block.Body}
	if block.Type != "" {
		labeled = map[string]any{block.Type: labeled}
	}
	data, err := hclPrint(map[string]any{block.Kind: labeled}, block.Arguments, sorted)
	if err != nil {
		return err
	}
	b.Write(data)
	return nil
}

// Scalar blocks need only ASCII attribute alignment. Avoid a JSON round trip
// and a full tokenization for them. Complex expressions, heredocs and typed
// containers use the general writer and HCL formatter.
// Publication still parses the resulting files and checks state identities.
func writeScalarBlock(b *bytes.Buffer, block HCLBlock, sorted bool, keys *[]string) (bool, error) {
	if block.Body == nil {
		return false, nil
	}
	width := 0
	for key, v := range block.Body {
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
	hclWriteHeader(b, block)
	*keys = appendHCLKeys((*keys)[:0], block.Body, sorted)
	for _, k := range *keys {
		b.WriteString("  ")
		b.WriteString(k)
		b.WriteString(strings.Repeat(" ", width-len(k)))
		b.WriteString(" = ")
		if err := hclWriteTerraformValue(b, block.Body[k], 2, sorted); err != nil {
			return true, err
		}
		b.WriteByte('\n')
	}
	b.WriteString("}\n")
	return true, nil
}

func hclWriteHeader(b *bytes.Buffer, block HCLBlock) {
	b.WriteString(block.Kind)
	if block.Type != "" {
		b.WriteByte(' ')
		hclWriteString(b, block.Type)
	}
	b.WriteByte(' ')
	hclWriteString(b, block.Name)
	b.WriteString(" {\n")
}

var simpleTraversal = lazyregexp.New(`^\$\{[A-Za-z_][A-Za-z0-9_-]*(\.[A-Za-z_][A-Za-z0-9_-]*)+\}$`)

func hclWriteRoot(b *bytes.Buffer, root map[string]interface{}, mapsObjects map[string]struct{}, sortOutput bool) error {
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
				if err := hclWriteLabeledBlocks(b, key, types[typ], typ, 0, mapsObjects, sortOutput); err != nil {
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

func hclWriteLabeledBlocks(b *bytes.Buffer, kind string, value interface{}, typ string, indent int, mapsObjects map[string]struct{}, sortOutput bool) error {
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

func hclWriteBlockBody(b *bytes.Buffer, body map[string]interface{}, parentPath string, indent int, mapsObjects map[string]struct{}, sortOutput bool) error {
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

func hclWriteRequiredProviders(b *bytes.Buffer, value interface{}, indent int, sortOutput bool) error {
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

func hclWriteConfigEntry(b *bytes.Buffer, key string, value interface{}, path string, indent int, mapsObjects map[string]struct{}, sortOutput bool) error {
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

func hclWriteTerraformValue(b *bytes.Buffer, value interface{}, indent int, sortOutput bool) error {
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
		hclWriteString(b, value)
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

func hclWriteTerraformMap(b *bytes.Buffer, value map[string]interface{}, indent int, sortOutput bool) error {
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

func hclWriteTerraformList(b *bytes.Buffer, value []interface{}, indent int, sortOutput bool) error {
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

// Most labels and values need no escapes and can skip the JSON encoder.
func hclWriteString(b *bytes.Buffer, value string) {
	for i := range len(value) {
		switch c := value[i]; {
		case c < ' ', c > '~', c == '"', c == '\\', c == '<', c == '>', c == '&':
			b.WriteString(quoteRawHCLString(value))
			return
		}
	}
	b.WriteByte('"')
	b.WriteString(value)
	b.WriteByte('"')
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
	return appendHCLKeys(make([]string, 0, len(value)), value, sortOutput)
}

func appendHCLKeys[T any](keys []string, value map[string]T, sortOutput bool) []string {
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

func hclWriteManifest(b *bytes.Buffer, block HCLBlock, sorted bool) error {
	hclWriteHeader(b, block)
	item := manifestConfigAttributes(block.Body)
	for _, key := range sortedHCLKeys(item) {
		b.WriteString("  " + formatMapKey(key) + " = ")
		if err := hclWriteValue(b, item[key], 2, sorted); err != nil {
			return err
		}
		b.WriteString("\n")
	}
	b.WriteString("}\n")
	return nil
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

func hclWriteValue(b *bytes.Buffer, value interface{}, indent int, sortOutput bool) error {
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

func hclWriteMap(b *bytes.Buffer, value map[string]interface{}, indent int, sortOutput bool) error {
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

func hclWriteList(b *bytes.Buffer, value []interface{}, indent int, sortOutput bool) error {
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
	if output == "hcl" {
		var b bytes.Buffer
		if len(providerData) > 0 {
			section, err := hclPrint(map[string]any{"provider": providerData}, nil, sort)
			if err != nil {
				return nil, err
			}
			b.Write(section)
			if len(resources) > 0 {
				b.WriteByte('\n')
			}
		}
		if err := WriteHCLResources(&b, resources, sort); err != nil {
			return nil, err
		}
		return b.Bytes(), nil
	}

	resourcesByType := map[string]map[string]interface{}{}
	for _, res := range resources {
		r := resourcesByType[res.InstanceInfo.Type]
		if r == nil {
			r = make(map[string]interface{})
			resourcesByType[res.InstanceInfo.Type] = r
		}
		if r[res.ResourceName] != nil {
			logDuplicate(&res)
			continue
		}
		r[res.ResourceName] = res.Item
	}
	data := map[string]interface{}{}
	if len(resourcesByType) > 0 {
		data["resource"] = resourcesByType
	}
	if len(providerData) > 0 {
		data["provider"] = providerData
	}
	return Print(data, nil, output, sort)
}

func logDuplicate(r *Resource) {
	log.Printf("[ERR]: duplicate resource found: %s.%s", r.InstanceInfo.Type, r.ResourceName)
}

var flatIndex = lazyregexp.New(`\.[0-9]+`)

// WriteHCLResources writes resource blocks in address order, or in input order
// if not sorted. Kubernetes manifests are always last.
func WriteHCLResources(dst io.Writer, resources []Resource, sorted bool) error {
	rows := make([]int, len(resources))
	for i := range rows {
		rows[i] = i
	}
	manifest := func(r *Resource) int {
		if r.InstanceInfo.Type == "kubernetes_manifest" {
			return 1
		}
		return 0
	}
	sorting.Func(rows, func(i, j int) int {
		a, b := &resources[i], &resources[j]
		return cmp.Or(manifest(a)-manifest(b), strings.Compare(a.InstanceInfo.Type, b.InstanceInfo.Type),
			strings.Compare(a.ResourceName, b.ResourceName), i-j) // The first of any duplicates wins.
	})
	rows = slices.CompactFunc(rows, func(i, j int) bool {
		a, b := &resources[i], &resources[j]
		if a.InstanceInfo.Type != b.InstanceInfo.Type || a.ResourceName != b.ResourceName {
			return false
		}
		logDuplicate(b)
		return true
	})
	if !sorted {
		sorting.Func(rows, func(i, j int) int {
			return cmp.Or(manifest(&resources[i])-manifest(&resources[j]), i-j)
		})
	}

	// Rows of one type share these paths. Dropped duplicates must not add any.
	arguments := map[string]map[string]struct{}{}
	for _, i := range rows {
		r := &resources[i]
		if manifest(r) != 0 {
			continue // Has its own writer.
		}
		paths := arguments[r.InstanceInfo.Type]
		if paths == nil {
			paths = make(map[string]struct{})
			arguments[r.InstanceInfo.Type] = paths
		}
		for _, key := range r.ObjectArguments {
			paths[key] = struct{}{}
		}
		for k := range r.InstanceState.Attributes {
			if key, ok := strings.CutSuffix(k, ".%"); ok {
				paths[flatIndex.ReplaceAllString(key, "")] = struct{}{}
			}
		}
	}
	return WriteHCLBlocks(dst, func(yield func(HCLBlock) bool) {
		for _, i := range rows {
			r := &resources[i]
			if !yield(HCLBlock{"resource", r.InstanceInfo.Type, r.ResourceName, r.Item, arguments[r.InstanceInfo.Type]}) {
				return
			}
		}
	}, sorted)
}
