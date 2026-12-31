// SPDX-License-Identifier: Apache-2.0

package terraformutils

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/chenrui333/terraformer/terraformutils/importreport"
	"github.com/chenrui333/terraformer/terraformutils/kubernetesmanifest"
	"github.com/chenrui333/terraformer/terraformutils/providerwrapper"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat/configschema"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat/providerproto"
	"github.com/chenrui333/terraformer/terraformutils/typedjson"
	"github.com/zclconf/go-cty/cty"
)

type Resource struct {
	InstanceInfo      *tfcompat.InstanceInfo
	InstanceState     *tfcompat.InstanceState
	Outputs           Outputs `json:",omitempty"`
	ResourceName      string
	SharedName        string `json:",omitempty"` // The name before Separate changed it.
	Provider          string
	Item              map[string]interface{} // Preserve empty configuration blocks in saved plans.
	IgnoreKeys        []string               `json:",omitempty"`
	AllowEmptyValues  []string               `json:",omitempty"`
	ObjectArguments   []string               `json:",omitempty"`
	AdditionalFields  map[string]interface{} `json:",omitempty"`
	SlowQueryRequired bool
	DataFiles         map[string][]byte
	RefreshError      error `json:"-"`

	emptyIsUnset bool // by its provider, see treatsEmptyAsUnset
}

type ApplicableFilter interface {
	IsApplicable(resourceName string) bool
}

type ResourceFilter struct {
	ApplicableFilter
	ServiceName      string
	FieldPath        string
	AcceptableValues []string
}

func (rf *ResourceFilter) Filter(resource Resource) bool {
	if !rf.IsApplicable(strings.TrimPrefix(resource.InstanceInfo.Type, resource.Provider+"_")) {
		return true
	}
	var vals []interface{}
	switch {
	case rf.FieldPath == "id":
		importID, _ := resource.InstanceState.Meta["import_id"].(string)
		return slices.Contains(rf.AcceptableValues, resource.InstanceState.ID) || importID != "" && slices.Contains(rf.AcceptableValues, importID)
	case rf.AcceptableValues == nil:
		var hasField = WalkAndCheckField(rf.FieldPath, resource.InstanceState.Attributes)
		if hasField {
			return true
		}
		return WalkAndCheckField(rf.FieldPath, resource.Item)
	default:
		vals = WalkAndGet(rf.FieldPath, resource.InstanceState.Attributes)
		if len(vals) == 0 {
			vals = WalkAndGet(rf.FieldPath, resource.Item)
		}
	}
	for _, val := range vals {
		for _, acceptableValue := range rf.AcceptableValues {
			if val == acceptableValue {
				return true
			}
		}
	}
	return false
}

func (rf *ResourceFilter) IsApplicable(serviceName string) bool {
	return rf.ServiceName == "" || rf.ServiceName == serviceName
}

func (rf *ResourceFilter) isInitial() bool {
	return rf.FieldPath == "id"
}

func NewResource(id, resourceName, resourceType, provider string,
	attributes map[string]string,
	allowEmptyValues []string,
	additionalFields map[string]interface{}) Resource {
	name := TfSanitize(resourceName)
	return Resource{
		ResourceName: name,
		Item:         nil,
		Provider:     provider,
		InstanceState: &tfcompat.InstanceState{
			ID:         id,
			Attributes: attributes,
		},
		InstanceInfo: &tfcompat.InstanceInfo{
			Type: resourceType,
			Id:   resourceType + "." + name,
		},
		AdditionalFields: additionalFields,
		AllowEmptyValues: allowEmptyValues,
	}
}

func NewSimpleResource(id, resourceName, resourceType, provider string, allowEmptyValues []string) Resource {
	return NewResource(
		id,
		resourceName,
		resourceType,
		provider,
		map[string]string{},
		allowEmptyValues,
		map[string]interface{}{},
	)
}

func (r *Resource) Refresh(provider *providerwrapper.ProviderWrapper) {
	var err error
	if r.SlowQueryRequired {
		if err := provider.Wait(200 * time.Millisecond); err != nil {
			r.InstanceState = nil
			r.RefreshError = err
			return
		}
	}
	r.InstanceState, err = provider.Refresh(r.InstanceInfo, r.InstanceState)
	if err != nil {
		r.RefreshError = importreport.ProviderFailure("resource refresh", err)
	}
}

func (r Resource) GetIDKey() string {
	if r.InstanceState.Attributes["self_link"] != "" {
		return "self_link"
	}
	return "id"
}

func (r *Resource) ParseTFstate(parser Flatmapper, impliedType cty.Type) error {
	attributes, err := parser.Parse(impliedType)
	if err != nil {
		return err
	}
	r.setItem(attributes)
	return nil
}

func (r *Resource) setItem(attributes map[string]interface{}) {
	if attributes == nil {
		attributes = map[string]interface{}{} // ensure HCL can represent empty resource correctly
	}

	// add Additional Fields to resource
	for key, value := range r.AdditionalFields {
		attributes[key] = value
	}

	r.Item = attributes
}

func (r *Resource) ConvertTFstate(provider *providerwrapper.ProviderWrapper) error {
	return newConversion(provider.GetSchema(), provider.Version).convert(r)
}

// A conversion pass owns one immutable schema generation. Patterns are keyed
// individually because generators can override them even within a single type.
type conversion struct {
	schema     *providerproto.GetProviderSchemaResponse
	version    string // of the installed provider
	types      map[string]cty.Type
	patterns   map[string]*regexp.Regexp
	objects    map[string][]string
	rules      map[string]*argumentRules
	mapFilters map[string]providerwrapper.MapFieldFilter
}

func newConversion(schema *providerproto.GetProviderSchemaResponse, version string) *conversion {
	return &conversion{schema: schema, version: version, types: make(map[string]cty.Type), patterns: make(map[string]*regexp.Regexp), objects: make(map[string][]string), rules: make(map[string]*argumentRules)}
}

func (c *conversion) impliedType(name string) (cty.Type, error) {
	if typ, ok := c.types[name]; ok {
		return typ, nil
	}
	block := c.schema.ResourceTypes[name].Block
	if block == nil {
		return cty.NilType, fmt.Errorf("missing schema for resource type %q", name)
	}
	typ := c.schema.ResourceType(block)
	if filter := providerwrapper.ReadOnlyMapFilter(block); len(filter) != 0 {
		if c.mapFilters == nil {
			c.mapFilters = make(map[string]providerwrapper.MapFieldFilter)
		}
		c.mapFilters[name] = filter
	}
	// Object arguments and nested blocks can have identical flat state.
	// Keep the distinction for HCL generation, including offline replay.
	objects := objectArgumentPaths(nil, "", block)
	if len(objects) != 0 {
		slices.Sort(objects)
		c.objects[name] = objects
	}
	c.rules[name] = blockRules(name, c.version, block)
	c.types[name] = typ
	return typ, nil
}

func objectArgumentPaths(paths []string, prefix string, block *configschema.Block) []string {
	for key, attr := range block.Attributes {
		if !attr.Required && !attr.Optional {
			continue
		}
		ty := attr.Type
		if attr.NestedType != nil || ty == cty.DynamicPseudoType || ty.IsObjectType() || ty.IsMapType() || ty.IsTupleType() ||
			(ty.IsCollectionType() && !ty.ElementType().IsPrimitiveType()) {
			paths = append(paths, prefix+key)
		}
	}
	for key, nested := range block.BlockTypes {
		paths = objectArgumentPaths(paths, prefix+key+".", &nested.Block)
	}
	return paths
}

func (c *conversion) compile(patterns []string, skipEmpty bool) ([]*regexp.Regexp, error) {
	result := make([]*regexp.Regexp, 0, len(patterns))
	for _, pattern := range patterns {
		if skipEmpty && pattern == "" {
			continue
		}
		re := c.patterns[pattern]
		if re == nil {
			var err error
			re, err = regexp.Compile(pattern)
			if err != nil {
				return nil, err
			}
			c.patterns[pattern] = re
		}
		result = append(result, re)
	}
	return result, nil
}

func (c *conversion) convert(r *Resource) error {
	impliedType, err := c.impliedType(r.InstanceInfo.Type)
	if err != nil {
		return err
	}
	r.ObjectArguments = c.objects[r.InstanceInfo.Type]
	r.emptyIsUnset = treatsEmptyAsUnset(c.schema.ResourceTypes[r.InstanceInfo.Type].Block)
	ignoreKeys, err := c.compile(r.IgnoreKeys, false)
	if err != nil {
		return err
	}
	allowEmptyValues, err := c.compile(r.AllowEmptyValues, true)
	if err != nil {
		return err
	}
	parser := NewFlatmapParser(r.InstanceState.Attributes, ignoreKeys, allowEmptyValues)
	parser.rules = c.rules[r.InstanceInfo.Type]
	filter := c.mapFilters[r.InstanceInfo.Type]
	parsed, err := parser.Parse(impliedType)
	if err == nil {
		block := c.schema.ResourceTypes[r.InstanceInfo.Type].Block
		if r.InstanceInfo.Type != "kubernetes_manifest" && hasSingleObjects(block) && r.InstanceState.HasCurrentTypedAttributes() {
			state, err := typedjson.UnmarshalObject(r.InstanceState.TypedAttributes)
			if err != nil {
				return err
			}
			if parsed == nil {
				parsed = map[string]any{}
			}
			parser.keepObjects(parsed, state, "", block.Attributes, block.BlockTypes)
		}
		filter.Apply(parsed)
		r.setItem(parsed)
		if !needsTypedManifestAttributes(r.InstanceInfo.Type, r.Item) {
			return nil
		}
	}

	attributes, typedErr := typedAttributesAsMap(r.InstanceState.TypedAttributes, impliedType, ignoreKeys)
	if typedErr != nil {
		if err == nil {
			return nil
		}
		return err
	}
	filter.Apply(attributes)
	attributes = resourceTypeConfigAttributes(r.InstanceInfo.Type, c.schema.ResourceTypes[r.InstanceInfo.Type].Block, attributes)
	if err == nil && needsTypedManifestAttributes(r.InstanceInfo.Type, attributes) {
		return nil
	}
	r.setItem(attributes)
	return nil
}

func needsTypedManifestAttributes(resourceType string, attributes map[string]interface{}) bool {
	if resourceType != "kubernetes_manifest" {
		return false
	}
	return !manifestAttributeHasValue(attributes["manifest"])
}

func manifestAttributeHasValue(value interface{}) bool {
	switch value := value.(type) {
	case nil:
		return false
	case map[string]interface{}:
		return len(value) > 0
	default:
		return true
	}
}

func resourceTypeConfigAttributes(resourceType string, block *configschema.Block, attributes map[string]interface{}) map[string]interface{} {
	if resourceType != "kubernetes_manifest" {
		return attributes
	}
	if !manifestAttributeHasValue(attributes["manifest"]) {
		if object, ok := attributes["object"].(map[string]interface{}); ok && len(object) > 0 {
			attributes["manifest"] = kubernetesmanifest.ConfigFromObject(object)
		}
	}
	delete(attributes, "object")
	for key, value := range attributes {
		blocks, ok := value.([]any)
		if value == nil || ok && len(blocks) == 0 && block.BlockTypes[key] != nil {
			delete(attributes, key)
		}
	}
	return attributes
}

func typedAttributesAsMap(raw json.RawMessage, schemaType cty.Type, ignoreKeys []*regexp.Regexp) (map[string]interface{}, error) {
	if len(raw) == 0 {
		return nil, fmt.Errorf("typed attributes are empty")
	}

	attributes, err := typedjson.UnmarshalObject(raw)
	if err != nil {
		return nil, err
	}
	tfcompat.UnwrapDynamic(attributes, schemaType)
	if len(ignoreKeys) != 0 {
		parser := FlatmapParser{ignoreKeys: ignoreKeys}
		parser.filterTypedObject(attributes, "")
	}
	return attributes, nil
}

// Typed fallback must apply the same qualified paths as flatmap conversion.
// Only the decoded config is edited; the provider snapshot remains intact.
func (p *FlatmapParser) filterTypedObject(fields map[string]any, prefix string) {
	for key, value := range fields {
		path := prefix + key
		if p.isAttributeIgnored(path) {
			delete(fields, key)
			continue
		}
		fields[key] = p.filterTypedValue(value, path)
	}
}

func (p *FlatmapParser) filterTypedValue(value any, path string) any {
	switch v := value.(type) {
	case map[string]any:
		p.filterTypedObject(v, path+".")
	case []any:
		out := v[:0]
		for i, elem := range v {
			key := path + "." + strconv.Itoa(i)
			if !p.isAttributeIgnored(key) {
				out = append(out, p.filterTypedValue(elem, key))
			}
		}
		return out
	}
	return value
}

func (r *Resource) ConvertTypedState(provider *providerwrapper.ProviderWrapper) error {
	if r.InstanceState.HasCurrentTypedAttributes() {
		return nil
	}

	return newConversion(provider.GetSchema(), provider.Version).encode(r)
}

func (c *conversion) encode(r *Resource) error {
	typ, err := c.impliedType(r.InstanceInfo.Type)
	if err != nil {
		return err
	}
	value, err := r.InstanceState.AttrsAsObjectValue(typ)
	if err != nil {
		return err
	}
	typedAttributes, err := tfcompat.MarshalTypedAttributesFromValue(value, typ)
	if err != nil {
		return err
	}
	r.InstanceState.SetTypedAttributes(typedAttributes)
	return nil
}

func (r *Resource) ServiceName() string {
	return strings.TrimPrefix(r.InstanceInfo.Type, r.Provider+"_")
}
