// SPDX-License-Identifier: Apache-2.0

package terraformutils

import (
	_ "embed"
	"encoding/json"
	"strconv"
	"strings"
	"sync"

	"github.com/chenrui333/terraformer/terraformutils/tfcompat/configschema"
	"github.com/zclconf/go-cty/cty"
)

// argumentRules tells which arguments of a block a configuration has to have
// even if their value is empty or null.
type argumentRules struct {
	arguments map[string]*argumentRule
	complete  bool // an object without a schema of its own accepts no gaps
}

type argumentRule struct {
	keep   bool
	inside *argumentRules
}

// The old plugin SDK treats an empty value as unset, and adds an ID that a
// configuration could set. The plugin framework tells them apart, so an
// omitted empty value is a change in the next plan.
func treatsEmptyAsUnset(block *configschema.Block) bool {
	id := block.Attributes["id"]
	return id != nil && id.Optional && id.Computed
}

func blockRules(name, version string, block *configschema.Block) *argumentRules {
	rules := newArgumentRules(block.Attributes, block.BlockTypes, !treatsEmptyAsUnset(block))
	for tested, paths := range argumentDefaults()[name] {
		if selectsOnlyTested(version, tested) {
			for _, path := range paths {
				rules.keepAt(path)
			}
		}
	}
	return rules
}

// Generated files accept later patches of the installed provider, but no other
// minor version. Only those have the defaults that the check found.
func selectsOnlyTested(installed, tested string) bool {
	minor, patch, ok := strings.Cut(strings.TrimPrefix(installed, tested[:strings.LastIndexByte(tested, '.')]), ".")
	have, err := strconv.Atoi(patch)
	want, _ := strconv.Atoi(tested[strings.LastIndexByte(tested, '.')+1:])
	return ok && minor == "" && err == nil && have >= want
}

// The old plugin SDK gives an argument that is left out its default, so an empty
// value has to be written. The schema does not contain defaults. This file lists
// the arguments that the check in internal/statecompat found, by type and version.
//
//go:embed argument_defaults.json
var argumentDefaultsFile []byte

var argumentDefaults = sync.OnceValue(func() map[string]map[string][]string {
	var defaults map[string]map[string][]string
	if err := json.Unmarshal(argumentDefaultsFile, &defaults); err != nil {
		panic(err) // A test reads the file, too.
	}
	return defaults
})

// keepAt changes the rule for a path without indexes. Another version of the
// provider might not have the argument.
func (r *argumentRules) keepAt(path string) {
	parent, name, nested := strings.Cut(path, ".")
	rule := r.argument(parent)
	switch {
	case rule == nil:
	case nested:
		rule.inside.keepAt(name)
	default:
		rule.keep = true
	}
}

func newArgumentRules(attributes map[string]*configschema.Attribute, blocks map[string]*configschema.NestedBlock, exact bool) *argumentRules {
	rules := &argumentRules{arguments: make(map[string]*argumentRule)}
	for name, attr := range attributes {
		if !attr.Required && !attr.Optional {
			continue
		}
		rule := &argumentRule{keep: attr.Required || exact}
		if attr.NestedType != nil {
			rule.inside = newArgumentRules(attr.NestedType.Attributes, nil, exact)
		} else {
			rule.inside = typeRules(attr.Type)
		}
		rules.arguments[name] = rule
	}
	for name, nested := range blocks {
		rules.arguments[name] = &argumentRule{inside: newArgumentRules(nested.Attributes, nested.BlockTypes, exact)}
	}
	return rules
}

func typeRules(typ cty.Type) *argumentRules {
	for typ != cty.NilType && typ.IsCollectionType() {
		typ = typ.ElementType()
	}
	if typ == cty.NilType || !typ.IsObjectType() {
		return nil
	}
	rules := &argumentRules{arguments: make(map[string]*argumentRule), complete: true}
	for name, fieldType := range typ.AttributeTypes() {
		rules.arguments[name] = &argumentRule{keep: true, inside: typeRules(fieldType)}
	}
	return rules
}

func (r *argumentRules) argument(name string) *argumentRule {
	if r == nil {
		return nil
	}
	return r.arguments[name]
}

func (r *argumentRules) addNulls(values map[string]any, ignored func(string) bool) {
	if r == nil || !r.complete {
		return
	}
	for name := range r.arguments {
		if _, ok := values[name]; !ok && !ignored(name) {
			values[name] = nil
		}
	}
}

func (r *argumentRule) keepsEmpty() bool { return r != nil && r.keep }

func (r *argumentRule) nested() *argumentRules {
	if r == nil {
		return nil
	}
	return r.inside
}

// emptyValue replaces the nil that stands for an empty collection. An object
// without values stays null.
func emptyValue(value any, typ cty.Type) any {
	switch value := value.(type) {
	case []any:
		if value == nil {
			return []any{}
		}
	case map[string]any:
		if value == nil && !typ.IsObjectType() {
			return map[string]any{}
		}
		if value == nil {
			return nil
		}
	}
	return value
}

// element keeps an empty block or object as an item of its collection.
func (p *FlatmapParser) element(value any, typ cty.Type, rules *argumentRules) any {
	object, _ := value.(map[string]any)
	if object != nil || !typ.IsObjectType() {
		return emptyValue(value, typ)
	}
	object = map[string]any{}
	rules.addNulls(object, func(string) bool { return false })
	return object
}

// hasSingleObjects tells if a block can hold an object outside a collection.
func hasSingleObjects(block *configschema.Block) bool {
	for _, attr := range block.Attributes {
		if attr.NestedType != nil {
			return true
		}
	}
	for name, nested := range block.BlockTypes {
		if nested.Nesting == configschema.NestingSingle && name != "timeouts" || hasSingleObjects(&nested.Block) {
			return true
		}
	}
	return false
}

// keepObjects adds the nested objects without any value, which the flat state
// does not show. An object can be a choice that has no arguments of its own.
// A computed one stays out: written without values, it would get defaults.
func (p *FlatmapParser) keepObjects(item, state map[string]any, prefix string, attributes map[string]*configschema.Attribute, blocks map[string]*configschema.NestedBlock) {
	for name, attr := range attributes {
		if attr.NestedType == nil || !attr.Required && !attr.Optional || state[name] == nil || p.isAttributeIgnored(prefix+name) {
			continue
		}
		if attr.Computed && item[name] == nil && attr.NestedType.Nesting == configschema.NestingSingle {
			continue
		}
		p.keepNested(item, name, state[name], prefix+name, attr.NestedType.Nesting, attr.NestedType.Attributes, nil)
	}
	for name, block := range blocks {
		if state[name] == nil || p.isAttributeIgnored(prefix+name) {
			continue
		}
		if item[name] != nil || block.Nesting == configschema.NestingSingle && name != "timeouts" {
			p.keepNested(item, name, state[name], prefix+name, block.Nesting, block.Attributes, block.BlockTypes)
		}
	}
}

func (p *FlatmapParser) keepNested(item map[string]any, name string, state any, path string, nesting configschema.NestingMode, attributes map[string]*configschema.Attribute, blocks map[string]*configschema.NestedBlock) {
	switch state := state.(type) {
	case map[string]any:
		child, _ := item[name].(map[string]any)
		if child == nil {
			child = map[string]any{}
			item[name] = child
		}
		if nesting != configschema.NestingMap {
			p.keepObjects(child, state, path+".", attributes, blocks)
			return
		}
		for key := range state {
			if state[key] != nil {
				p.keepNested(child, key, state[key], path+"."+key, configschema.NestingSingle, attributes, blocks)
			}
		}
	case []any:
		items, _ := item[name].([]any)
		if len(items) != len(state) {
			return // Some are ignored.
		}
		for i := range state {
			fields, _ := state[i].(map[string]any)
			if child, ok := items[i].(map[string]any); ok {
				p.keepObjects(child, fields, path+"."+strconv.Itoa(i)+".", attributes, blocks)
			}
		}
	}
}
