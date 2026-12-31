// SPDX-License-Identifier: Apache-2.0

package statecompat

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/chenrui333/terraformer/terraformutils/tfcompat/configschema"
	"github.com/zclconf/go-cty/cty"
)

// A tree is a block, or an object with nested attributes, while its values are
// still being chosen. Absent names are null. A child is a cty.Value, a tree, a
// []tree for lists and sets, or a map[string]tree.
type tree map[string]any

func (t tree) clone() tree {
	out := make(tree, len(t))
	for name, child := range t {
		switch child := child.(type) {
		case tree:
			out[name] = child.clone()
		case []tree:
			items := make([]tree, len(child))
			for i := range child {
				items[i] = child[i].clone()
			}
			out[name] = items
		case map[string]tree:
			items := make(map[string]tree, len(child))
			for key := range child {
				items[key] = child[key].clone()
			}
			out[name] = items
		default:
			out[name] = child
		}
	}
	return out
}

// A shape is what blocks and objects with nested attributes have in common.
type shape struct {
	attributes map[string]*configschema.Attribute
	blocks     map[string]*configschema.NestedBlock
	// A large schema has thousands of nested types, and each call needs them.
	kids   map[string]nested    // blocks, and attributes with nested ones, that a user can write
	absent map[string]cty.Value // of each attribute and block that is not set
}

func shapeOf(block *configschema.Block) shape { return newShape(block.Attributes, block.BlockTypes) }

func newShape(attributes map[string]*configschema.Attribute, blocks map[string]*configschema.NestedBlock) shape {
	s := shape{attributes: attributes, blocks: blocks, kids: make(map[string]nested), absent: make(map[string]cty.Value, len(attributes)+len(blocks))}
	for name, attr := range attributes {
		s.absent[name] = plainNull(attr)
		if attr.NestedType != nil && configurable(attr) {
			child := nestedAttribute(attr)
			if attr.Required {
				child.minItems = 1
			}
			s.kids[name] = child
		}
	}
	for name, block := range blocks {
		child := nested{shape: shapeOf(&block.Block), nesting: block.Nesting, minItems: block.MinItems, maxItems: block.MaxItems, block: true, typ: blockType(&block.Block)}
		switch block.Nesting {
		case configschema.NestingList:
			child.typ = cty.List(child.typ)
		case configschema.NestingSet:
			child.typ = cty.Set(child.typ)
		case configschema.NestingMap:
			child.typ = cty.Map(child.typ)
		}
		s.kids[name] = child
		switch block.Nesting {
		case configschema.NestingSingle:
			s.absent[name] = cty.NullVal(child.typ)
		case configschema.NestingGroup:
			s.absent[name] = child.shape.value(nil)
		default:
			s.absent[name] = child.value([]tree(nil))
		}
	}
	return s
}

func nestedAttribute(attr *configschema.Attribute) nested {
	return nested{shape: newShape(attr.NestedType.Attributes, nil), nesting: attr.NestedType.Nesting, typ: plainType(attr.NestedType.ImpliedType())}
}

// A nested child is a block type or an attribute with nested attributes.
type nested struct {
	shape
	nesting  configschema.NestingMode
	minItems int
	maxItems int
	block    bool
	typ      cty.Type // of the whole child, to build its value
}

func plainType(typ cty.Type) cty.Type { return typ.WithoutOptionalAttributesDeep() }

func blockType(block *configschema.Block) cty.Type { return plainType(block.ImpliedType()) }

func configurable(attr *configschema.Attribute) bool { return attr.Optional || attr.Required }

// value converts a tree to the type of its schema.
func (s shape) value(t tree) cty.Value {
	out := make(map[string]cty.Value, len(s.absent))
	for name, absent := range s.absent {
		switch child := t[name].(type) {
		case cty.Value:
			out[name] = child
		case nil:
			out[name] = absent
		default:
			kid, ok := s.kids[name]
			if !ok { // Computed, so only a state has it.
				kid = nestedAttribute(s.attributes[name])
			}
			out[name] = kid.value(child)
		}
	}
	return cty.ObjectVal(out)
}

func plainNull(attr *configschema.Attribute) cty.Value {
	switch {
	case attr.NestedType != nil:
		return cty.NullVal(plainType(attr.NestedType.ImpliedType()))
	case attr.Type == cty.NilType:
		return cty.NullVal(cty.DynamicPseudoType)
	default:
		return cty.NullVal(plainType(attr.Type))
	}
}

func (n nested) value(child any) cty.Value {
	var items []tree
	switch child := child.(type) {
	case tree:
		return n.shape.value(child)
	case map[string]tree:
		if len(child) == 0 {
			return cty.MapValEmpty(n.typ.ElementType())
		}
		values := make(map[string]cty.Value, len(child))
		for key, item := range child {
			values[key] = n.shape.value(item)
		}
		if n.typ.HasDynamicTypes() {
			return cty.ObjectVal(values)
		}
		return cty.MapVal(values)
	case []tree:
		items = child
	}
	values := make([]cty.Value, len(items))
	for i, item := range items {
		values[i] = n.shape.value(item)
	}
	switch {
	case n.nesting == configschema.NestingSet && len(values) == 0:
		return cty.SetValEmpty(n.typ.ElementType())
	case n.nesting == configschema.NestingSet:
		return cty.SetVal(values)
	case n.block && n.typ.HasDynamicTypes():
		return cty.TupleVal(values)
	case len(values) == 0 && n.nesting == configschema.NestingMap:
		return cty.MapValEmpty(n.typ.ElementType())
	case len(values) == 0:
		return cty.ListValEmpty(n.typ.ElementType())
	default:
		return cty.ListVal(values)
	}
}

// No API returns the values that such a block requires.
func (n nested) needsWriteOnly() bool {
	for _, attr := range n.attributes {
		if attr.Required && attr.WriteOnly {
			return true
		}
	}
	return false
}

// A block can be computed, which its schema does not show. No configuration
// repeats one that has only computed arguments.
func (n nested) readOnly() bool {
	if !n.block || len(n.blocks) != 0 || len(n.attributes) == 0 {
		return false
	}
	for _, attr := range n.attributes {
		if configurable(attr) {
			return false
		}
	}
	return true
}

// one wraps a block or object as the nesting of the child requires.
func (n nested) one(items ...tree) any {
	switch n.nesting {
	case configschema.NestingList, configschema.NestingSet:
		return items
	case configschema.NestingMap:
		return map[string]tree{"example": items[0]}
	default:
		return items[0]
	}
}

// A filler invents values. Its values differ, so that sets keep all of them.
type filler struct {
	dynamic cty.Value
	empty   bool // the zero value of each type, as the old SDK stores unset fields
	sparse  bool // only what each block or object requires
	count   int
	budget  int
	suffix  string // of each text
}

func (f *filler) fill(s shape, depth int) tree {
	out := make(tree)
	for _, name := range slices.Sorted(maps.Keys(s.attributes)) {
		attr := s.attributes[name]
		if attr.NestedType != nil || attr.WriteOnly || f.sparse && depth > 0 && !attr.Required {
			continue
		}
		f.count++
		if attr.Type == cty.NilType {
			out[name] = f.value(cty.DynamicPseudoType)
		} else {
			out[name] = f.value(plainType(attr.Type))
		}
	}
	kids := maps.Clone(s.kids)
	for name, attr := range s.attributes {
		if attr.NestedType != nil && !configurable(attr) {
			kids[name] = nestedAttribute(attr)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(kids)) {
		child := kids[name]
		if name == "timeouts" || child.minItems == 0 && (child.needsWriteOnly() || child.readOnly()) {
			continue
		}
		if f.count > f.budget && child.minItems == 0 {
			continue
		}
		if f.empty && depth > 1 && child.minItems == 0 {
			continue
		}
		items := []tree{f.fill(child.shape, depth+1)}
		if child.minItems > 1 && f.empty { // Equal items of a set are one item.
			other := *f
			other.empty = false
			items = append(items, other.fill(child.shape, depth+1))
		}
		for len(items) < child.minItems || len(items) < 2 && depth == 0 && !f.empty && child.maxItems != 1 {
			items = append(items, f.fill(child.shape, depth+1))
		}
		out[name] = child.one(items...)
	}
	return out
}

func (f *filler) value(typ cty.Type) cty.Value {
	f.count++
	switch {
	case typ == cty.DynamicPseudoType:
		if f.dynamic == cty.NilVal {
			return cty.StringVal("dynamic")
		}
		return f.dynamic
	case typ == cty.String && f.empty:
		return cty.StringVal("")
	case typ == cty.String:
		return cty.StringVal(fmt.Sprintf("value %d", f.count) + f.suffix)
	case typ == cty.Number && f.empty:
		return cty.Zero
	case typ == cty.Number:
		return cty.NumberIntVal(int64(f.count))
	case typ == cty.Bool:
		return cty.BoolVal(!f.empty)
	case typ.IsObjectType():
		fields := make(map[string]cty.Value)
		types := typ.AttributeTypes()
		for _, name := range slices.Sorted(maps.Keys(types)) {
			fieldType := types[name]
			if f.sparse {
				fields[name] = cty.NullVal(fieldType)
			} else {
				fields[name] = f.value(fieldType)
			}
		}
		return cty.ObjectVal(fields)
	case typ.IsTupleType():
		var items []cty.Value
		for _, item := range typ.TupleElementTypes() {
			items = append(items, f.value(item))
		}
		return cty.TupleVal(items)
	case typ.IsMapType():
		if f.empty {
			return cty.MapValEmpty(typ.ElementType())
		}
		items := map[string]cty.Value{"key": f.value(typ.ElementType()), "example.com/dotted": f.value(typ.ElementType())}
		if typ.ElementType() == cty.String {
			items["without-value"] = cty.StringVal("")
		}
		return cty.MapVal(items)
	case typ.IsListType() && f.empty && typ.ElementType().IsPrimitiveType():
		return cty.ListValEmpty(typ.ElementType())
	case typ.IsSetType() && f.empty && typ.ElementType().IsPrimitiveType():
		return cty.SetValEmpty(typ.ElementType())
	case typ.IsListType():
		return cty.ListVal([]cty.Value{f.value(typ.ElementType())})
	default:
		return cty.SetVal([]cty.Value{f.value(typ.ElementType())})
	}
}

// emptyish tells values that the old SDK does not distinguish from null.
func emptyish(value cty.Value) bool {
	if value.IsNull() || !value.IsKnown() { // A reference is unknown.
		return value.IsNull()
	}
	typ := value.Type()
	return typ == cty.String && value.AsString() == "" || typ.IsCollectionType() && value.LengthInt() == 0
}

// desired is the part of a state that a configuration has to repeat.
func (s shape) desired(state cty.Value, legacy bool) cty.Value {
	if state.IsNull() {
		return state
	}
	fields := state.AsValueMap()
	for name, attr := range s.attributes {
		value, ok := fields[name]
		switch {
		case !ok:
		case !configurable(attr) || attr.WriteOnly:
			fields[name] = cty.NullVal(value.Type())
		case attr.NestedType != nil:
			fields[name] = eachItem(value, s.kids[name].shape, legacy)
		case legacy:
			fields[name] = withoutEmpty(value)
		}
		// Terraform keeps the state of a computed object that is left out.
		if value := fields[name]; ok && attr.Computed && value.Type().IsObjectType() && withoutValues(value) {
			fields[name] = cty.NullVal(value.Type())
		}
	}
	for name := range s.blocks {
		if value, ok := fields[name]; ok {
			fields[name] = eachItem(value, s.kids[name].shape, legacy)
		}
	}
	return cty.ObjectVal(fields)
}

func withoutValues(object cty.Value) bool {
	if object.IsNull() || !object.IsKnown() {
		return object.IsNull()
	}
	for _, value := range object.AsValueMap() {
		if !value.IsNull() && (!value.Type().IsObjectType() || !withoutValues(value)) {
			return false
		}
	}
	return true
}

func eachItem(value cty.Value, s shape, legacy bool) cty.Value {
	if value.IsNull() || value.Type().IsObjectType() && !isObjectMap(value, s) {
		return s.desired(value, legacy)
	}
	return rebuild(value, func(item cty.Value) cty.Value { return s.desired(item, legacy) })
}

// isObjectMap tells a map of blocks with dynamic values from one block.
func isObjectMap(value cty.Value, s shape) bool {
	for name := range value.Type().AttributeTypes() {
		if s.attributes[name] == nil && s.blocks[name] == nil {
			return true
		}
	}
	return false
}

func withoutEmpty(value cty.Value) cty.Value {
	if !value.IsKnown() {
		return value
	}
	if emptyish(value) {
		return cty.NullVal(value.Type())
	}
	typ := value.Type()
	if typ.IsPrimitiveType() || typ.IsCollectionType() && typ.ElementType().IsPrimitiveType() {
		return value // Including the entries of a map: a key means something alone.
	}
	return rebuild(value, withoutEmpty)
}

// rebuild replaces the items of a collection, or the fields of an object.
func rebuild(value cty.Value, replace func(cty.Value) cty.Value) cty.Value {
	typ := value.Type()
	if value.LengthInt() == 0 {
		return value
	}
	if typ.IsObjectType() || typ.IsMapType() {
		items := value.AsValueMap()
		for key := range items {
			items[key] = replace(items[key])
		}
		if typ.IsMapType() {
			return cty.MapVal(items)
		}
		return cty.ObjectVal(items)
	}
	items := value.AsValueSlice()
	for i := range items {
		items[i] = replace(items[i])
	}
	switch {
	case typ.IsSetType():
		return cty.SetVal(items)
	case typ.IsListType():
		return cty.ListVal(items)
	default:
		return cty.TupleVal(items)
	}
}

// A difference names an argument without the indexes of its parents.
type difference struct{ path, kind string }

func differences(path string, want, got cty.Value) []difference {
	if want.RawEquals(got) || !got.IsKnown() {
		return nil
	}
	switch {
	case want.IsNull():
		return []difference{{path, "is written although it is unset"}}
	case got.IsNull() && emptyish(want):
		return []difference{{path, "has an empty value that is not written"}}
	case got.IsNull():
		return []difference{{path, "is not written"}}
	}
	typ := want.Type()
	var found []difference
	switch {
	case typ.IsObjectType() && got.Type().IsObjectType():
		for _, name := range slices.Sorted(maps.Keys(typ.AttributeTypes())) {
			if got.Type().HasAttribute(name) {
				found = append(found, differences(strings.TrimPrefix(path+"."+name, "."), want.GetAttr(name), got.GetAttr(name))...)
			}
		}
	case (typ.IsListType() || typ.IsTupleType() || typ.IsSetType()) && got.CanIterateElements():
		left, right := want.AsValueSlice(), got.AsValueSlice()
		if len(left) != len(right) {
			return []difference{{path, fmt.Sprintf("has %d items instead of %d", len(right), len(left))}}
		}
		for i := range left {
			found = append(found, differences(path, left[i], right[i])...)
		}
	case typ.IsMapType() && got.Type().IsMapType():
		left, right := want.AsValueMap(), got.AsValueMap()
		for _, key := range slices.Sorted(maps.Keys(left)) {
			if other, ok := right[key]; !ok {
				kind := "loses a key"
				if emptyish(left[key]) {
					kind = "loses a key with an empty value"
				}
				found = append(found, difference{path, kind})
			} else {
				found = append(found, differences(path, left[key], other)...)
			}
		}
	}
	if len(found) == 0 {
		return []difference{{path, "changes its value"}}
	}
	return found
}
