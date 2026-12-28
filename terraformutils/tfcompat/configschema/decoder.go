// SPDX-License-Identifier: Apache-2.0

package configschema

import (
	"slices"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hcldec"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/zclconf/go-cty/cty"
)

// DecodeResource reads the only resource block of a configuration, without the
// arguments that belong to Terraform. References have unknown values.
func DecodeResource(source []byte, spec hcldec.Spec) (cty.Value, hcl.Diagnostics) {
	return DecodeResourceAs(source, spec, "", "")
}

// DecodeResourceAs also refuses a reference of the resource to itself, as
// Terraform does.
func DecodeResourceAs(source []byte, spec hcldec.Spec, kind, name string) (cty.Value, hcl.Diagnostics) {
	file, diags := hclsyntax.ParseConfig(source, "resource.tf", hcl.InitialPos)
	if diags.HasErrors() {
		return cty.NilVal, diags
	}
	body := file.Body.(*hclsyntax.Body).Blocks[0].Body
	for _, name := range []string{"count", "depends_on", "for_each", "provider"} {
		delete(body.Attributes, name)
	}
	body.Blocks = slices.DeleteFunc(body.Blocks, func(b *hclsyntax.Block) bool { return b.Type == "lifecycle" })
	unknown := make(map[string]cty.Value)
	for _, reference := range hcldec.Variables(body, spec) {
		if step, ok := second(reference).(hcl.TraverseAttr); ok && reference.RootName() == kind && step.Name == name {
			return cty.NilVal, hcl.Diagnostics{{Severity: hcl.DiagError, Summary: "Self-referential block", Detail: "a resource cannot refer to itself"}}
		}
		unknown[reference.RootName()] = cty.DynamicVal
	}
	return hcldec.Decode(body, spec, &hcl.EvalContext{Variables: unknown})
}

func second(reference hcl.Traversal) hcl.Traverser {
	if len(reference) < 2 {
		return nil
	}
	return reference[1]
}

// DecoderSpec reads a configuration like Terraform does with the same schema.
func (block *Block) DecoderSpec() hcldec.ObjectSpec {
	spec := make(hcldec.ObjectSpec)
	for name, attr := range block.Attributes {
		spec[name] = &hcldec.AttrSpec{Name: name, Type: argumentType(attr), Required: attr.Required}
	}
	for name, nested := range block.BlockTypes {
		child := nested.DecoderSpec()
		switch nested.Nesting {
		case NestingSingle:
			spec[name] = &hcldec.BlockSpec{TypeName: name, Nested: child, Required: nested.MinItems == 1}
		case NestingGroup:
			spec[name] = &hcldec.DefaultSpec{
				Primary: &hcldec.BlockSpec{TypeName: name, Nested: child},
				Default: &hcldec.LiteralSpec{Value: nested.EmptyValue()},
			}
		case NestingSet:
			spec[name] = &hcldec.BlockSetSpec{TypeName: name, Nested: child, MinItems: nested.MinItems, MaxItems: nested.MaxItems}
		case NestingMap:
			if nested.ImpliedType().HasDynamicTypes() {
				spec[name] = &hcldec.BlockObjectSpec{TypeName: name, Nested: child, LabelNames: []string{"key"}}
			} else {
				spec[name] = &hcldec.BlockMapSpec{TypeName: name, Nested: child, LabelNames: []string{"key"}}
			}
		default:
			if nested.ImpliedType().HasDynamicTypes() {
				spec[name] = &hcldec.BlockTupleSpec{TypeName: name, Nested: child, MinItems: nested.MinItems, MaxItems: nested.MaxItems}
			} else {
				spec[name] = &hcldec.BlockListSpec{TypeName: name, Nested: child, MinItems: nested.MinItems, MaxItems: nested.MaxItems}
			}
		}
	}
	return spec
}

// argumentType allows nested arguments to be absent unless they are required.
func argumentType(attr *Attribute) cty.Type {
	if attr.NestedType == nil {
		if attr.Type == cty.NilType {
			return cty.DynamicPseudoType
		}
		return attr.Type
	}
	types := make(map[string]cty.Type)
	var optional []string
	for name, child := range attr.NestedType.Attributes {
		types[name] = argumentType(child)
		if !child.Required {
			optional = append(optional, name)
		}
	}
	object := cty.ObjectWithOptionalAttrs(types, optional)
	switch attr.NestedType.Nesting {
	case NestingList:
		return cty.List(object)
	case NestingSet:
		return cty.Set(object)
	case NestingMap:
		return cty.Map(object)
	default:
		return object
	}
}
