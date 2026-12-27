// SPDX-License-Identifier: Apache-2.0

package tfcompat

import (
	"encoding/json"

	"github.com/zclconf/go-cty/cty"
	ctyjson "github.com/zclconf/go-cty/cty/json"

	"github.com/chenrui333/terraformer/terraformutils/typedjson"
)

// UnwrapDynamic removes the types that state files keep next to dynamic values.
// It takes decoded attributes with the type from their schema and edits them in
// place.
func UnwrapDynamic(value any, schemaType cty.Type) any {
	if value == nil || !schemaType.HasDynamicTypes() {
		return value
	}
	if schemaType == cty.DynamicPseudoType {
		wrapped, _ := value.(map[string]any)
		return wrapped["value"]
	}
	switch value := value.(type) {
	case map[string]any:
		for key, item := range value {
			if schemaType.IsMapType() {
				value[key] = UnwrapDynamic(item, schemaType.ElementType())
			} else if schemaType.HasAttribute(key) {
				value[key] = UnwrapDynamic(item, schemaType.AttributeType(key))
			}
		}
	case []any:
		for i, item := range value {
			if schemaType.IsTupleType() {
				value[i] = UnwrapDynamic(item, schemaType.TupleElementType(i))
			} else {
				value[i] = UnwrapDynamic(item, schemaType.ElementType())
			}
		}
	}
	return value
}

// DynamicValue decodes one dynamic attribute of a state.
func DynamicValue(raw json.RawMessage) (any, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	wrapped, err := typedjson.UnmarshalObject(raw)
	return wrapped["value"], err
}

// MarshalDynamic encodes one dynamic attribute with the type that Terraform
// gives to the same value in a configuration.
func MarshalDynamic(value any) (json.RawMessage, error) {
	raw, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	typ, err := ctyjson.ImpliedType(raw)
	if err != nil {
		return nil, err
	}
	decoded, err := ctyjson.Unmarshal(raw, typ)
	if err != nil {
		return nil, err
	}
	return ctyjson.Marshal(decoded, cty.DynamicPseudoType)
}
