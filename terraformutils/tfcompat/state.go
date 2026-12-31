// SPDX-License-Identifier: Apache-2.0

package tfcompat

import (
	"encoding/json"
	"maps"
	"strings"

	"github.com/zclconf/go-cty/cty"
	ctyjson "github.com/zclconf/go-cty/cty/json"
)

const (
	TerraformVersion     = "1.9.0"
	UnknownVariableValue = "74D93920-ED26-11E3-AC10-0800200C9A66"

	// MetaKeyImportBeforeRead requests provider initialization of discovery
	// state when a direct read would succeed but omit importer-only defaults.
	MetaKeyImportBeforeRead = "import_before_read"

	// MetaKeyPreserveIDAfterRefresh marks state whose import ID is not represented by provider attributes.
	MetaKeyPreserveIDAfterRefresh = "preserve_id_after_refresh"

	// MetaKeyDiscovered has a map[string]string of attributes that discovery
	// knows. RestoreDiscovered uses it if the provider reads no value.
	MetaKeyDiscovered = "discovered"
)

type InstanceInfo struct {
	Type string
	Id   string //nolint:revive
}

type ResourceAddress struct {
	Type string
	Name string
}

func (i *InstanceInfo) ResourceAddress() *ResourceAddress {
	name := strings.TrimPrefix(i.Id, i.Type+".")
	if name == i.Id {
		parts := strings.Split(i.Id, ".")
		if len(parts) > 0 {
			name = parts[len(parts)-1]
		}
	}
	return &ResourceAddress{Type: i.Type, Name: name}
}

func (r *ResourceAddress) String() string {
	if r == nil {
		return ""
	}
	return r.Type + "." + r.Name
}

// ResourceIdentity is a provider-defined object, versioned independently
// from both the resource attributes and the discovery/import ID.
type ResourceIdentity struct {
	Version uint64
	Data    ctyjson.SimpleJSONValue
}

type InstanceState struct {
	ID         string
	Attributes map[string]string
	// TypedAttributes is serialized only for Terraformer plan/import handoff.
	// Final tfstate output writes this payload as TfInstanceV4.Attributes.
	TypedAttributes        json.RawMessage `json:"typed_attributes,omitempty"`
	typedAttributesFlatmap map[string]string
	// SensitivePaths are encoded as in a version 4 state file. Resources of one
	// type can share them.
	SensitivePaths []json.RawMessage `json:"sensitive_paths,omitempty"`
	Meta           map[string]interface{}
	// Provider-owned metadata belongs in tfstate only, never in editable plans.
	Private  []byte            `json:"-"`
	Identity *ResourceIdentity `json:"-"`
}

type OutputState struct {
	Sensitive bool
	Type      string
	Value     interface{}
}

// NewInstanceStateShimmedFromValue needs the type from the schema: only that
// one tells which values are dynamic.
func NewInstanceStateShimmedFromValue(state cty.Value, schemaType cty.Type, schemaVersion int) *InstanceState {
	attributes := FlatmapValueFromHCL2(state)
	instanceState := &InstanceState{
		ID:              attributes["id"],
		Attributes:      attributes,
		TypedAttributes: TryTypedAttributesFromValue(state, schemaType),
		Meta: map[string]interface{}{
			"schema_version": schemaVersion,
		},
	}
	instanceState.trackTypedAttributesFlatmap()
	return instanceState
}

// RestoreDiscovered puts the text attributes that discovery knows into the value
// that a provider read, but only where that one is null or empty.
func (s *InstanceState) RestoreDiscovered(read cty.Value) cty.Value {
	if s == nil {
		return read
	}
	discovered, _ := s.Meta[MetaKeyDiscovered].(map[string]string)
	if len(discovered) == 0 {
		return read
	}
	values := read.AsValueMap()
	for name, text := range discovered {
		value, ok := values[name]
		if ok && value.Type() == cty.String && (value.IsNull() || value.RawEquals(cty.StringVal(""))) {
			values[name] = cty.StringVal(text)
		}
	}
	return cty.ObjectVal(values)
}

func TryTypedAttributesFromValue(state cty.Value, schemaType cty.Type) json.RawMessage {
	raw, err := MarshalTypedAttributesFromValue(state, schemaType)
	if err != nil {
		return nil
	}
	return raw
}

// MarshalTypedAttributesFromValue encodes attributes as in a version 4 state
// file, where a dynamic value is an object with its value and type.
func MarshalTypedAttributesFromValue(state cty.Value, schemaType cty.Type) (json.RawMessage, error) {
	if state == cty.NilVal || state.IsNull() {
		return nil, nil
	}
	unmarked, _ := state.UnmarkDeep()
	raw, err := ctyjson.Marshal(unmarked, schemaType)
	if err != nil {
		return nil, err
	}
	return raw, nil
}

func (s *InstanceState) HasCurrentTypedAttributes() bool {
	if s == nil || len(s.TypedAttributes) == 0 || s.typedAttributesFlatmap == nil {
		return false
	}
	return maps.Equal(s.typedAttributesFlatmap, s.Attributes)
}

func (s *InstanceState) SetTypedAttributes(raw json.RawMessage) {
	if s == nil {
		return
	}
	s.TypedAttributes = append(json.RawMessage(nil), raw...)
	s.trackTypedAttributesFlatmap()
}

func (s *InstanceState) trackTypedAttributesFlatmap() {
	if s == nil || len(s.TypedAttributes) == 0 {
		return
	}
	s.typedAttributesFlatmap = cloneStringMap(s.Attributes)
}

func (s *InstanceState) AttrsAsObjectValue(ty cty.Type) (cty.Value, error) {
	if s == nil {
		s = &InstanceState{}
	}
	// The ID is an input to the read, not a change to the provider snapshot.
	// Multiple discovery rows may also share the same attribute map.
	return hcl2ValueFromFlatmapObject(s.Attributes, "", concreteType(ty).AttributeTypes(), s.ID)
}

func cloneStringMap(input map[string]string) map[string]string {
	output := make(map[string]string, len(input))
	for key, value := range input {
		output[key] = value
	}
	return output
}
