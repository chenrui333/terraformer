// SPDX-License-Identifier: Apache-2.0

package terraformutils

import (
	"encoding/json"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/chenrui333/terraformer/internal/sorting"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
	"github.com/chenrui333/terraformer/terraformutils/providerwrapper"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat/configschema"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat/providerproto"
)

// sensitiveField is a sensitive attribute, or a parent on the way to one.
type sensitiveField struct {
	name     string
	nesting  configschema.NestingMode
	children []sensitiveField // empty for the sensitive attribute itself
}

type sensitiveType struct {
	fields []sensitiveField
	paths  []json.RawMessage // set if the paths do not depend on the values
}

// sensitiveReview compiles each resource type once. Most types have nothing
// sensitive and cost one lookup for each resource.
type sensitiveReview struct {
	schema *providerproto.GetProviderSchemaResponse
	types  map[string]*sensitiveType
}

func newSensitiveReview(schema *providerproto.GetProviderSchemaResponse) *sensitiveReview {
	return &sensitiveReview{schema: schema, types: make(map[string]*sensitiveType)}
}

func (review *sensitiveReview) lookup(name string) *sensitiveType {
	typ, ok := review.types[name]
	if !ok {
		if block := review.schema.ResourceTypes[name].Block; block != nil {
			typ = newSensitiveType(sensitiveFields(block.Attributes, block.BlockTypes))
		}
		review.types[name] = typ
	}
	return typ
}

func newSensitiveType(fields []sensitiveField) *sensitiveType {
	if len(fields) == 0 {
		return nil
	}
	typ := &sensitiveType{fields: fields}
	if !slices.ContainsFunc(fields, func(f sensitiveField) bool { return len(f.children) != 0 }) {
		for _, f := range fields {
			typ.paths = append(typ.paths, statePath(attributeStep("", f.name)))
		}
	}
	return typ
}

func sensitiveFields(attrs map[string]*configschema.Attribute, blocks map[string]*configschema.NestedBlock) []sensitiveField {
	var fields []sensitiveField
	add := func(name string, nesting configschema.NestingMode, children []sensitiveField) {
		if len(children) != 0 {
			fields = append(fields, sensitiveField{name, nesting, children})
		}
	}
	for name, attr := range attrs {
		if attr.Sensitive {
			fields = append(fields, sensitiveField{name: name})
		} else if attr.NestedType != nil {
			add(name, attr.NestedType.Nesting, sensitiveFields(attr.NestedType.Attributes, nil))
		}
	}
	for name, block := range blocks {
		add(name, block.Nesting, sensitiveFields(block.Attributes, block.BlockTypes))
	}
	sorting.Func(fields, func(a, b sensitiveField) int { return strings.Compare(a.name, b.name) })
	return fields
}

// MarkSensitiveState records the paths that Terraform stores as
// sensitive_attributes. Saved plans keep them, because replay has no schema.
func (p *ProvidersMapping) MarkSensitiveState(wrapper *providerwrapper.ProviderWrapper, report *importreport.Report) {
	p.markSensitiveState(wrapper.GetSchema(), report)
}

func (p *ProvidersMapping) markSensitiveState(schema *providerproto.GetProviderSchemaResponse, report *importreport.Report) {
	review := newSensitiveReview(schema)
	for _, name := range p.GetServices() {
		rows := p.services[name].GetResources()
		for i := range rows {
			if err := review.markState(&rows[i]); err != nil {
				report.Add(importreport.ResourceEvent{
					Service: name, ResourceType: rows[i].InstanceInfo.Type, ResourceID: rows[i].InstanceInfo.Id,
					Status: importreport.StatusFailed, Category: importreport.CategoryConvert, Error: "cannot mark sensitive state",
				})
			}
		}
	}
}

func (review *sensitiveReview) markState(r *Resource) error {
	typ := review.lookup(r.InstanceInfo.Type)
	if typ == nil || len(r.InstanceState.TypedAttributes) == 0 {
		return nil
	}
	paths := typ.paths
	if paths == nil {
		var err error
		if paths, err = appendStatePaths(nil, "", typ.fields, r.InstanceState.TypedAttributes); err != nil {
			return err
		}
	}
	r.InstanceState.SensitivePaths = paths
	return nil
}

// appendStatePaths follows Terraform: a null attribute is still sensitive, a
// null or empty block has no paths, and a set is sensitive as a whole. Its
// elements are identified by their value, which must not be written again.
func appendStatePaths(paths []json.RawMessage, parent string, fields []sensitiveField, raw json.RawMessage) ([]json.RawMessage, error) {
	var values map[string]json.RawMessage
	if err := json.Unmarshal(raw, &values); err != nil || values == nil {
		return paths, err
	}
	var err error
	for _, f := range fields {
		step := attributeStep(parent, f.name)
		if len(f.children) == 0 {
			paths = append(paths, statePath(step))
			continue
		}
		child := values[f.name]
		if len(child) == 0 {
			continue
		}
		switch f.nesting {
		case configschema.NestingList, configschema.NestingSet:
			var items []json.RawMessage
			if err := json.Unmarshal(child, &items); err != nil {
				return nil, err
			}
			for i, item := range items {
				if f.nesting == configschema.NestingList {
					paths, err = appendStatePaths(paths, indexStep(step, strconv.Itoa(i), "number"), f.children, item)
				} else {
					var inner []json.RawMessage
					if inner, err = appendStatePaths(nil, "", f.children, item); len(inner) != 0 {
						paths = append(paths, statePath(step))
						break
					}
				}
				if err != nil {
					return nil, err
				}
			}
		case configschema.NestingMap:
			var items map[string]json.RawMessage
			if err := json.Unmarshal(child, &items); err != nil {
				return nil, err
			}
			for _, key := range slices.Sorted(maps.Keys(items)) {
				quoted, err := json.Marshal(key)
				if err != nil {
					return nil, err
				}
				paths, err = appendStatePaths(paths, indexStep(step, string(quoted), "string"), f.children, items[key])
				if err != nil {
					return nil, err
				}
			}
		default:
			if paths, err = appendStatePaths(paths, step, f.children, child); err != nil {
				return nil, err
			}
		}
	}
	return paths, nil
}

// Steps are encoded as in a version 4 state file, each followed by a comma.
func attributeStep(parent, name string) string {
	return parent + `{"type":"get_attr","value":"` + name + `"},`
}

func indexStep(parent, key, typ string) string {
	return parent + `{"type":"index","value":{"value":` + key + `,"type":"` + typ + `"}},`
}

func statePath(steps string) json.RawMessage {
	return json.RawMessage("[" + strings.TrimSuffix(steps, ",") + "]")
}
