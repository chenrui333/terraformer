// Copyright 2026 The Terraformer Authors.
// SPDX-License-Identifier: Apache-2.0

package providerproto

import (
	"context"
	"fmt"

	"github.com/chenrui333/terraformer/terraformutils/tfcompat"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat/configschema"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat/internal/tfplugin6"
	"github.com/zclconf/go-cty/cty"
	"github.com/zclconf/go-cty/cty/msgpack"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/encoding/protowire"
)

// pluginClient speaks both protocols with the messages of version 6. All that
// Terraformer uses has the same encoding in version 5, except in the
// attributes of a schema: see writeOnly5.
type pluginClient struct {
	client tfplugin6.ProviderClient
}

// protocol5Conn sends the requests of a protocol 6 client to a protocol 5
// provider, which has other names for the same service.
type protocol5Conn struct{ grpc.ClientConnInterface }

var protocol5Methods = map[string]string{
	tfplugin6.Provider_GetProviderSchema_FullMethodName:          "/tfplugin5.Provider/GetSchema",
	tfplugin6.Provider_GetResourceIdentitySchemas_FullMethodName: "/tfplugin5.Provider/GetResourceIdentitySchemas",
	tfplugin6.Provider_ValidateResourceConfig_FullMethodName:     "/tfplugin5.Provider/ValidateResourceTypeConfig",
	tfplugin6.Provider_ConfigureProvider_FullMethodName:          "/tfplugin5.Provider/Configure",
	tfplugin6.Provider_ReadResource_FullMethodName:               "/tfplugin5.Provider/ReadResource",
	tfplugin6.Provider_ImportResourceState_FullMethodName:        "/tfplugin5.Provider/ImportResourceState",
}

func (c protocol5Conn) Invoke(ctx context.Context, method string, args, reply any, opts ...grpc.CallOption) error {
	return c.ClientConnInterface.Invoke(ctx, protocol5Methods[method], args, reply, opts...)
}

func (p pluginClient) GetProviderSchema(ctx context.Context) (GetProviderSchemaResponse, bool) {
	protoResp, err := p.client.GetProviderSchema(
		ctx,
		&tfplugin6.GetProviderSchema_Request{},
		grpc.MaxCallRecvMsgSize(maxSchemaRecvSize),
	)
	if err != nil {
		return GetProviderSchemaResponse{
			Provider:      emptySchema(),
			ResourceTypes: map[string]configschema.Schema{},
			DataSources:   map[string]configschema.Schema{},
			Diagnostics:   diagnosticsFromError(err),
		}, false
	}
	resp := GetProviderSchemaResponse{
		ResourceTypes: make(map[string]configschema.Schema, len(protoResp.ResourceSchemas)),
		DataSources:   make(map[string]configschema.Schema, len(protoResp.DataSourceSchemas)),
		Diagnostics:   diagnosticsFromProto(protoResp.Diagnostics),
	}
	resp.Provider = resp.protoToProviderSchema(protoResp.Provider)
	if protoResp.ProviderMeta != nil {
		resp.ProviderMeta = resp.protoToProviderSchema(protoResp.ProviderMeta)
	}
	for name, schema := range protoResp.ResourceSchemas {
		resp.ResourceTypes[name] = resp.protoToProviderSchema(schema)
	}
	for name, schema := range protoResp.DataSourceSchemas {
		resp.DataSources[name] = resp.protoToProviderSchema(schema)
	}
	if resp.Diagnostics.HasErrors() {
		return resp, true
	}
	ids, err := p.client.GetResourceIdentitySchemas(ctx, &tfplugin6.GetResourceIdentitySchemas_Request{}, grpc.MaxCallRecvMsgSize(maxSchemaRecvSize))
	cache := setIdentitySchemas(&resp, ids.GetIdentitySchemas(), diagnosticsFromProto(ids.GetDiagnostics()), err)
	return resp, cache
}

func (p pluginClient) ConfigureProvider(ctx context.Context, r ConfigureProviderRequest, schema GetProviderSchemaResponse) ConfigureProviderResponse {
	configType := schema.Provider.Block.ImpliedType()
	mp, err := msgpack.Marshal(r.Config, configType)
	if err != nil {
		return ConfigureProviderResponse{Diagnostics: diagnosticsFromError(err)}
	}
	terraformVersion := r.TerraformVersion
	if terraformVersion == "" {
		terraformVersion = tfcompat.TerraformVersion
	}
	protoResp, err := p.client.ConfigureProvider(ctx, &tfplugin6.ConfigureProvider_Request{
		TerraformVersion: terraformVersion,
		Config:           &tfplugin6.DynamicValue{Msgpack: mp},
	})
	if err != nil {
		return ConfigureProviderResponse{Diagnostics: diagnosticsFromError(err)}
	}
	return ConfigureProviderResponse{Diagnostics: diagnosticsFromProto(protoResp.Diagnostics)}
}

func (p pluginClient) ReadResource(ctx context.Context, r ReadResourceRequest, schema GetProviderSchemaResponse) ReadResourceResponse {
	resourceSchema, ok := schema.ResourceTypes[r.TypeName]
	if !ok {
		return ReadResourceResponse{Diagnostics: diagnosticsFromError(fmt.Errorf("missing schema for resource type %q", r.TypeName))}
	}
	stateType := schema.ResourceType(resourceSchema.Block)
	mp, err := msgpack.Marshal(r.PriorState, stateType)
	if err != nil {
		return ReadResourceResponse{Diagnostics: diagnosticsFromError(err)}
	}
	protoReq := &tfplugin6.ReadResource_Request{
		TypeName:     r.TypeName,
		CurrentState: &tfplugin6.DynamicValue{Msgpack: mp},
		Private:      r.Private,
	}
	if r.CurrentIdentity != nil {
		data, err := schema.marshalIdentity(r.TypeName, r.CurrentIdentity)
		if err != nil {
			return ReadResourceResponse{Diagnostics: diagnosticsFromError(err)}
		}
		protoReq.CurrentIdentity = &tfplugin6.ResourceIdentityData{IdentityData: &tfplugin6.DynamicValue{Msgpack: data}}
	}
	if shouldSendProviderMeta(r.ProviderMeta, schema.ProviderMeta) {
		metaMP, err := msgpack.Marshal(r.ProviderMeta, schema.ProviderMeta.Block.ImpliedType())
		if err != nil {
			return ReadResourceResponse{Diagnostics: diagnosticsFromError(err)}
		}
		protoReq.ProviderMeta = &tfplugin6.DynamicValue{Msgpack: metaMP}
	}
	protoResp, err := p.client.ReadResource(ctx, protoReq)
	if err != nil {
		return ReadResourceResponse{Diagnostics: diagnosticsFromError(err)}
	}
	diags := diagnosticsFromProto(protoResp.Diagnostics)
	newState, err := decodeDynamicValue(protoResp.NewState, stateType)
	if err != nil {
		diags = append(diags, diagnosticsFromError(err)...)
	}
	identity, err := decodeIdentity(schema, r.TypeName, protoResp.NewIdentity)
	if err != nil {
		diags = append(diags, diagnosticsFromError(err)...)
	}
	return ReadResourceResponse{
		NewState:    newState,
		Private:     protoResp.Private,
		Identity:    identity,
		Diagnostics: diags,
	}
}

func (p pluginClient) ImportResourceState(ctx context.Context, r ImportResourceStateRequest, schema GetProviderSchemaResponse) ImportResourceStateResponse {
	protoResp, err := p.client.ImportResourceState(ctx, &tfplugin6.ImportResourceState_Request{
		TypeName: r.TypeName,
		Id:       r.ID,
	})
	if err != nil {
		return ImportResourceStateResponse{Diagnostics: diagnosticsFromError(err)}
	}
	resp := ImportResourceStateResponse{Diagnostics: diagnosticsFromProto(protoResp.Diagnostics)}
	for _, imported := range protoResp.ImportedResources {
		resourceSchema, ok := schema.ResourceTypes[imported.TypeName]
		if !ok {
			resp.Diagnostics = append(resp.Diagnostics, diagnosticsFromError(fmt.Errorf("missing schema for resource type %q", imported.TypeName))...)
			continue
		}
		state, err := decodeDynamicValue(imported.State, schema.ResourceType(resourceSchema.Block))
		if err != nil {
			resp.Diagnostics = append(resp.Diagnostics, diagnosticsFromError(err)...)
			continue
		}
		identity, err := decodeIdentity(schema, imported.TypeName, imported.Identity)
		if err != nil {
			resp.Diagnostics = append(resp.Diagnostics, diagnosticsFromError(err)...)
			continue
		}
		resp.ImportedResources = append(resp.ImportedResources, ImportedResource{
			TypeName: imported.TypeName,
			State:    state,
			Private:  imported.Private,
			Identity: identity,
		})
	}
	return resp
}

func (p pluginClient) ValidateResourceConfig(ctx context.Context, typeName string, config []byte) Diagnostics {
	resp, err := p.client.ValidateResourceConfig(ctx, &tfplugin6.ValidateResourceConfig_Request{
		TypeName: typeName,
		Config:   &tfplugin6.DynamicValue{Msgpack: config},
	})
	if err != nil {
		return diagnosticsFromError(err)
	}
	return diagnosticsFromProto(resp.Diagnostics)
}

func (r *GetProviderSchemaResponse) protoToProviderSchema(s *tfplugin6.Schema) configschema.Schema {
	if s == nil {
		return emptySchema()
	}
	return configschema.Schema{
		Version: s.Version,
		Block:   r.protoToConfigSchema(s.Block),
	}
}

func (r *GetProviderSchemaResponse) protoToConfigSchema(b *tfplugin6.Schema_Block) *configschema.Block {
	if b == nil {
		return configschema.EmptyBlock()
	}
	block := &configschema.Block{
		Attributes:      map[string]*configschema.Attribute{},
		BlockTypes:      map[string]*configschema.NestedBlock{},
		Description:     b.Description,
		DescriptionKind: schemaStringKind(b.DescriptionKind),
		Deprecated:      b.Deprecated,
	}
	for _, a := range b.Attributes {
		block.Attributes[a.Name] = r.protoToAttribute(a)
	}
	for _, nested := range b.BlockTypes {
		block.BlockTypes[nested.TypeName] = r.protoToNestedBlock(nested)
	}
	return block
}

func (r *GetProviderSchemaResponse) protoToAttribute(a *tfplugin6.Schema_Attribute) *configschema.Attribute {
	attr := &configschema.Attribute{
		Description:     a.Description,
		DescriptionKind: schemaStringKind(a.DescriptionKind),
		Required:        a.Required,
		Optional:        a.Optional,
		Computed:        a.Computed,
		Sensitive:       a.Sensitive,
		Deprecated:      a.Deprecated,
		WriteOnly:       a.WriteOnly || writeOnly5(a),
	}
	if len(a.Type) > 0 {
		attr.Type = r.attributeType(a.Name, a.Type)
	} else if a.NestedType == nil {
		attr.Type = cty.DynamicPseudoType
	}
	if a.NestedType != nil {
		attr.NestedType = r.protoToObject(a.NestedType)
	}
	return attr
}

// Field 10 of an attribute is write_only in protocol 5 and nested_type in
// protocol 6. A boolean cannot be decoded as a message, so it stays unknown.
func writeOnly5(a *tfplugin6.Schema_Attribute) bool {
	set := false
	for b := a.ProtoReflect().GetUnknown(); len(b) > 0; {
		number, kind, tag := protowire.ConsumeTag(b)
		size := protowire.ConsumeFieldValue(number, kind, b[tag:])
		if number == 10 && kind == protowire.VarintType {
			value, _ := protowire.ConsumeVarint(b[tag:])
			set = protowire.DecodeBool(value)
		}
		b = b[tag+size:] // The decoder accepts only complete fields.
	}
	return set
}

func (r *GetProviderSchemaResponse) protoToNestedBlock(b *tfplugin6.Schema_NestedBlock) *configschema.NestedBlock {
	if b == nil {
		return &configschema.NestedBlock{Block: *configschema.EmptyBlock()}
	}
	nested := &configschema.NestedBlock{
		Nesting:  schemaNestingMode(b.Nesting),
		MinItems: int(b.MinItems),
		MaxItems: int(b.MaxItems),
	}
	nested.Block = *r.protoToConfigSchema(b.Block)
	return nested
}

func (r *GetProviderSchemaResponse) protoToObject(b *tfplugin6.Schema_Object) *configschema.Object {
	if b == nil {
		return nil
	}
	// Protocol 6 still carries these deprecated fields in schema objects, and
	// configschema.Object preserves them for compatibility with provider schemas.
	minItems := int(b.MinItems) //nolint:staticcheck
	maxItems := int(b.MaxItems) //nolint:staticcheck
	object := &configschema.Object{
		Attributes: map[string]*configschema.Attribute{},
		Nesting:    schemaObjectNestingMode(b.Nesting),
		MinItems:   minItems,
		MaxItems:   maxItems,
	}
	for _, a := range b.Attributes {
		object.Attributes[a.Name] = r.protoToAttribute(a)
	}
	return object
}

func schemaStringKind(k tfplugin6.StringKind) configschema.StringKind {
	switch k {
	case tfplugin6.StringKind_MARKDOWN:
		return configschema.StringMarkdown
	default:
		return configschema.StringPlain
	}
}

func schemaNestingMode(n tfplugin6.Schema_NestedBlock_NestingMode) configschema.NestingMode {
	switch n {
	case tfplugin6.Schema_NestedBlock_SINGLE:
		return configschema.NestingSingle
	case tfplugin6.Schema_NestedBlock_GROUP:
		return configschema.NestingGroup
	case tfplugin6.Schema_NestedBlock_LIST:
		return configschema.NestingList
	case tfplugin6.Schema_NestedBlock_SET:
		return configschema.NestingSet
	case tfplugin6.Schema_NestedBlock_MAP:
		return configschema.NestingMap
	default:
		return 0
	}
}

func schemaObjectNestingMode(n tfplugin6.Schema_Object_NestingMode) configschema.NestingMode {
	switch n {
	case tfplugin6.Schema_Object_SINGLE:
		return configschema.NestingSingle
	case tfplugin6.Schema_Object_LIST:
		return configschema.NestingList
	case tfplugin6.Schema_Object_SET:
		return configschema.NestingSet
	case tfplugin6.Schema_Object_MAP:
		return configschema.NestingMap
	default:
		return 0
	}
}

//go:noinline
func diagnosticsFromProto(ds []*tfplugin6.Diagnostic) Diagnostics {
	diags := make(Diagnostics, 0, len(ds))
	for _, d := range ds {
		severity := DiagnosticWarning
		if d.Severity == tfplugin6.Diagnostic_ERROR {
			severity = DiagnosticError
		}
		diags = append(diags, Diagnostic{
			Severity: severity,
			Summary:  d.Summary,
			Detail:   d.Detail,
		})
	}
	return diags
}
