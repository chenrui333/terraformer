// SPDX-License-Identifier: Apache-2.0

package terraformutils

import (
	"encoding/json"
	"log"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/chenrui333/terraformer/internal/sorting"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
	"github.com/chenrui333/terraformer/terraformutils/providerwrapper"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat/configschema"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat/providerproto"
	"github.com/zclconf/go-cty/cty"
	ctyjson "github.com/zclconf/go-cty/cty/json"
)

// sensitiveField is a sensitive attribute, or a parent on the way to one.
type sensitiveField struct {
	name     string
	nesting  configschema.NestingMode
	dynamic  bool             // the schema gives the blocks no type
	children []sensitiveField // empty for the sensitive attribute itself
}

type sensitiveType struct {
	fields    []sensitiveField
	paths     []json.RawMessage // set if the paths do not depend on the values
	arguments [][]string        // configurable ones; "*" is any key of a map of objects
}

// unmarkedCredentials lists credentials that the provider schema does not mark
// as sensitive. tests/providers/sensitive.json has the decision for each.
var unmarkedCredentials = [...]struct {
	kind  string
	paths []string
}{
	{"auth0_log_stream", []string{"sink.http_custom_headers", "sink.sumo_source_address"}},
	{"auth0_resource_server", []string{"signing_secret"}},
	{"aws_cloudfront_distribution", []string{"origin.custom_header.value"}},
	{"aws_cognito_identity_provider", []string{"provider_details.client_secret", "provider_details.private_key"}},
	{"aws_dx_private_virtual_interface", []string{"bgp_auth_key"}},
	{"aws_dx_public_virtual_interface", []string{"bgp_auth_key"}},
	{"aws_dx_transit_virtual_interface", []string{"bgp_auth_key"}},
	{"aws_kinesis_firehose_delivery_stream", []string{"splunk_configuration.hec_token"}},
	{"azurerm_data_factory_linked_service_azure_blob_storage", []string{"connection_string_insecure"}},
	{"azurerm_data_factory_linked_service_snowflake", []string{"connection_string"}},
	{"azurerm_data_factory_linked_service_sql_server", []string{"connection_string"}},
	{"azurerm_data_factory_linked_service_synapse", []string{"connection_string"}},
	{"datadog_synthetics_test", []string{
		"api_step.request_basicauth.session_token", "api_step.request_headers", "api_step.request_metadata", "api_step.request_proxy.headers",
		"request_basicauth.session_token", "request_headers", "request_metadata", "request_proxy.headers",
	}},
	{"heroku_app", []string{"config_vars"}},
	{"ibm_cd_tekton_pipeline_property", []string{"value"}},
	{"ibm_cd_tekton_pipeline_trigger", []string{"secret.value"}},
	{"ibm_cd_tekton_pipeline_trigger_property", []string{"value"}},
	{"kubernetes_secret_v1_data", []string{"data"}},
	{"logzio_endpoint", []string{
		"bigpanda.api_token", "custom.headers", "datadog.api_key", "microsoftteams.url", "opsgenie.api_key", "pagerduty.service_key",
		"servicenow.password", "slack.url", "victorops.service_api_key",
	}},
	{"panos_general_settings", []string{"ntp_primary_auth_key", "ntp_secondary_auth_key"}},
	{"tencentcloud_cdn_domain", []string{
		"authentication.type_a.backup_secret_key", "authentication.type_a.secret_key", "authentication.type_b.backup_secret_key", "authentication.type_b.secret_key",
		"authentication.type_c.backup_secret_key", "authentication.type_c.secret_key", "authentication.type_d.backup_secret_key", "authentication.type_d.secret_key",
	}},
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
			typ = newSensitiveType(name, block)
		}
		review.types[name] = typ
	}
	return typ
}

func newSensitiveType(name string, block *configschema.Block) *sensitiveType {
	fields := sensitiveFields(block.Attributes, block.BlockTypes)
	arguments := sensitiveArguments(nil, block.Attributes, block.BlockTypes)
	for _, entry := range unmarkedCredentials {
		if entry.kind == name {
			for _, path := range entry.paths {
				arguments = append(arguments, strings.Split(path, "."))
			}
		}
	}
	if len(fields) == 0 && len(arguments) == 0 {
		return nil
	}
	sorting.Func(arguments, slices.Compare)
	// A later provider version may mark an argument that is listed above.
	arguments = slices.CompactFunc(arguments, slices.Equal)
	typ := &sensitiveType{fields: fields, arguments: arguments}
	if !slices.ContainsFunc(fields, func(f sensitiveField) bool { return len(f.children) != 0 }) {
		for _, f := range fields {
			typ.paths = append(typ.paths, statePath(attributeStep("", f.name)))
		}
	}
	return typ
}

func sensitiveFields(attrs map[string]*configschema.Attribute, blocks map[string]*configschema.NestedBlock) []sensitiveField {
	var fields []sensitiveField
	add := func(name string, nesting configschema.NestingMode, dynamic bool, children []sensitiveField) {
		if len(children) != 0 {
			fields = append(fields, sensitiveField{name, nesting, dynamic, children})
		}
	}
	for name, attr := range attrs {
		if attr.Sensitive {
			fields = append(fields, sensitiveField{name: name})
		} else if attr.NestedType != nil {
			add(name, attr.NestedType.Nesting, false, sensitiveFields(attr.NestedType.Attributes, nil))
		}
	}
	for name, block := range blocks {
		// Terraform cannot give a list or map of such blocks one element type.
		dynamic := (block.Nesting == configschema.NestingList || block.Nesting == configschema.NestingMap) && block.ImpliedType().HasDynamicTypes()
		add(name, block.Nesting, dynamic, sensitiveFields(block.Attributes, block.BlockTypes))
	}
	sorting.Func(fields, func(a, b sensitiveField) int { return strings.Compare(a.name, b.name) })
	return fields
}

func sensitiveArguments(parent []string, attrs map[string]*configschema.Attribute, blocks map[string]*configschema.NestedBlock) [][]string {
	var arguments [][]string
	for name, attr := range attrs {
		path := append(slices.Clip(parent), name)
		if attr.Sensitive {
			if attr.Required || attr.Optional {
				arguments = append(arguments, path)
			}
		} else if attr.NestedType != nil {
			if attr.NestedType.Nesting == configschema.NestingMap {
				path = append(path, "*")
			}
			arguments = append(arguments, sensitiveArguments(path, attr.NestedType.Attributes, nil)...)
		}
	}
	for name, block := range blocks {
		path := append(slices.Clip(parent), name)
		if block.Nesting == configschema.NestingMap {
			path = append(path, "*")
		}
		arguments = append(arguments, sensitiveArguments(path, block.Attributes, block.BlockTypes)...)
	}
	return arguments
}

// ReviewSensitiveValues warns about credentials in the generated configuration
// and records the paths that Terraform stores as sensitive_attributes. Saved
// plans keep these paths, because replay has no schema.
func (p *ProvidersMapping) ReviewSensitiveValues(wrapper *providerwrapper.ProviderWrapper, report *importreport.Report) {
	p.reviewSensitiveValues(wrapper.GetSchema(), report)
}

func (p *ProvidersMapping) reviewSensitiveValues(schema *providerproto.GetProviderSchemaResponse, report *importreport.Report) {
	review := newSensitiveReview(schema)
	for _, name := range p.GetServices() {
		rows := p.services[name].GetResources()
		for i := range rows {
			review.warn(&rows[i])
			if err := review.markState(&rows[i]); err != nil {
				report.Add(importreport.ResourceEvent{
					Service: name, ResourceType: rows[i].InstanceInfo.Type, ResourceID: rows[i].InstanceInfo.Id,
					Status: importreport.StatusFailed, Category: importreport.CategoryConvert, Error: "cannot mark sensitive state",
				})
			}
		}
	}
}

// warn names the arguments only. Their values must not reach the log.
func (review *sensitiveReview) warn(r *Resource) {
	typ := review.lookup(r.InstanceInfo.Type)
	if typ == nil {
		return
	}
	// Most pipeline properties are plain text. Their type tells which are not.
	if strings.HasPrefix(r.InstanceInfo.Type, "ibm_cd_tekton_") && strings.HasSuffix(r.InstanceInfo.Type, "_property") && r.Item["type"] != "secure" {
		return
	}
	var found []string
	for _, path := range typ.arguments {
		if holdsSensitiveValue(r, path) {
			found = append(found, strings.Join(path, "."))
		}
	}
	if found != nil {
		log.Printf("[WARN] %s.%s: the generated configuration contains sensitive values: %s", r.InstanceInfo.Type, r.ResourceName, strings.Join(found, ", "))
	}
}

// holdsSensitiveValue ignores arguments that hold only plain request headers.
func holdsSensitiveValue(r *Resource, path []string) bool {
	return holdsValue(r.Item, path) &&
		(!strings.HasSuffix(path[len(path)-1], "headers") || len(PrivateHeaders(r, strings.Join(path, "."))) != 0)
}

// holdsValue reports whether value has a literal at path, in any list element.
func holdsValue(value any, path []string) bool {
	switch value := value.(type) {
	case nil:
		return false
	case string:
		reference := strings.HasPrefix(value, "${") && strings.IndexByte(value, '}') == len(value)-1
		return len(path) == 0 && value != "" && !reference
	case []any:
		return slices.ContainsFunc(value, func(item any) bool { return holdsValue(item, path) })
	case []map[string]any:
		return slices.ContainsFunc(value, func(item map[string]any) bool { return holdsValue(item, path) })
	case map[string]any:
		if len(path) != 0 && path[0] != "*" {
			return holdsValue(value[path[0]], path[1:])
		}
		for _, item := range value {
			if holdsValue(item, path[min(1, len(path)):]) {
				return true
			}
		}
		return false
	default:
		return len(path) == 0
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
		if f.dynamic && len(child) != 0 {
			value, err := ctyjson.Unmarshal(child, cty.DynamicPseudoType)
			if err != nil {
				return nil, err
			}
			if paths, err = appendDynamicPaths(paths, step, f, value); err != nil {
				return nil, err
			}
			continue
		}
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

// appendDynamicPaths continues in a dynamic value. Its own type decides the
// steps: a map of blocks is an object there, unless all blocks have one type.
func appendDynamicPaths(paths []json.RawMessage, step string, f sensitiveField, value cty.Value) ([]json.RawMessage, error) {
	if len(f.children) == 0 {
		return append(paths, statePath(step)), nil
	}
	if value.IsNull() {
		return paths, nil
	}
	if f.nesting == configschema.NestingSingle || f.nesting == configschema.NestingGroup {
		return appendDynamicBlock(paths, step, f, value)
	}
	typ := value.Type()
	for it := value.ElementIterator(); it.Next(); {
		key, block := it.Element()
		if typ.IsSetType() {
			inner, err := appendDynamicBlock(nil, "", f, block)
			if err != nil {
				return nil, err
			}
			if len(inner) != 0 {
				return append(paths, statePath(step)), nil
			}
			continue
		}
		encoded, err := ctyjson.Marshal(key, key.Type())
		if err != nil {
			return nil, err
		}
		next := step + `{"type":"get_attr","value":` + string(encoded) + `},`
		if !typ.IsObjectType() {
			next = indexStep(step, string(encoded), key.Type().FriendlyName())
		}
		if paths, err = appendDynamicBlock(paths, next, f, block); err != nil {
			return nil, err
		}
	}
	return paths, nil
}

func appendDynamicBlock(paths []json.RawMessage, step string, f sensitiveField, block cty.Value) ([]json.RawMessage, error) {
	if block.IsNull() {
		return paths, nil
	}
	var err error
	for _, child := range f.children {
		if !block.Type().HasAttribute(child.name) {
			continue
		}
		if paths, err = appendDynamicPaths(paths, attributeStep(step, child.name), child, block.GetAttr(child.name)); err != nil {
			return nil, err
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
