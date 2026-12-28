// Copyright 2026 The Terraformer Authors.
// SPDX-License-Identifier: Apache-2.0

package providerproto

import (
	"context"
	"errors"
	"fmt"
	"net/rpc"
	"strings"
	"sync"
	"time"

	"github.com/chenrui333/terraformer/terraformutils/tfcompat"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat/configschema"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat/internal/tfplugin5"
	"github.com/hashicorp/go-plugin"
	"github.com/zclconf/go-cty/cty"
	ctyjson "github.com/zclconf/go-cty/cty/json"
	"github.com/zclconf/go-cty/cty/msgpack"
	"google.golang.org/grpc"
)

const ProviderPluginName = "provider"

// Some providers generate schemas larger than gRPC's default 4 MiB response
// limit. Terraform's upstream provider client raises this call to 64 MiB.
const maxSchemaRecvSize = 64 << 20

var Handshake = plugin.HandshakeConfig{
	ProtocolVersion:  4,
	MagicCookieKey:   "TF_PLUGIN_MAGIC_COOKIE",
	MagicCookieValue: "d602bf8f470bc67ca7faa0386276bbdd4330efaf76d1a219cb4d6991ca9872b2",
}

var VersionedPlugins = map[int]plugin.PluginSet{
	5: {
		ProviderPluginName: &GRPCProviderPlugin{},
	},
	6: {
		ProviderPluginName: &GRPCProviderPlugin6{},
	},
}

type GRPCProviderPlugin struct{}

func (p *GRPCProviderPlugin) Server(*plugin.MuxBroker) (interface{}, error) {
	return nil, errors.New("terraformer only supports provider gRPC plugins")
}

func (p *GRPCProviderPlugin) Client(*plugin.MuxBroker, *rpc.Client) (interface{}, error) {
	return nil, errors.New("terraformer only supports provider gRPC plugins")
}

func (p *GRPCProviderPlugin) GRPCClient(ctx context.Context, _ *plugin.GRPCBroker, conn *grpc.ClientConn) (interface{}, error) {
	return &GRPCProvider{
		client: provider5Client{client: tfplugin5.NewProviderClient(conn)},
		ctx:    ctx,
	}, nil
}

func (p *GRPCProviderPlugin) GRPCServer(*plugin.GRPCBroker, *grpc.Server) error {
	return errors.New("terraformer does not serve provider plugins")
}

type GRPCProvider struct {
	client   providerClient
	ctx      context.Context
	schemaMu sync.Mutex
	schema   *GetProviderSchemaResponse
}

// Context ends when either this refresh batch or the plugin exits.
func (p *GRPCProvider) Context() context.Context {
	return p.ctx
}

type providerClient interface {
	GetProviderSchema(context.Context) (GetProviderSchemaResponse, bool)
	ConfigureProvider(context.Context, ConfigureProviderRequest, GetProviderSchemaResponse) ConfigureProviderResponse
	ReadResource(context.Context, ReadResourceRequest, GetProviderSchemaResponse) ReadResourceResponse
	ImportResourceState(context.Context, ImportResourceStateRequest, GetProviderSchemaResponse) ImportResourceStateResponse
	ValidateResourceConfig(ctx context.Context, typeName string, config []byte) Diagnostics
}

type provider5Client struct {
	client tfplugin5.ProviderClient
}

type GetProviderSchemaResponse struct {
	Provider      configschema.Schema
	ProviderMeta  configschema.Schema
	ResourceTypes map[string]configschema.Schema
	DataSources   map[string]configschema.Schema
	Diagnostics   Diagnostics
	identities    map[string]identitySchema
	impliedTypes  *sync.Map // *configschema.Block -> cty.Type, scoped to this plugin's schema
}

// ResourceType shares the immutable cty shape across conversion, direct reads
// and imported-state verification. Uncached or hand-built schemas remain local.
func (r GetProviderSchemaResponse) ResourceType(block *configschema.Block) cty.Type {
	if r.impliedTypes == nil {
		return block.ImpliedType()
	}
	if typ, ok := r.impliedTypes.Load(block); ok {
		return typ.(cty.Type)
	}
	typ, _ := r.impliedTypes.LoadOrStore(block, block.ImpliedType())
	return typ.(cty.Type)
}

type ConfigureProviderRequest struct {
	TerraformVersion string
	Config           cty.Value
}

type ConfigureProviderResponse struct {
	Diagnostics Diagnostics
}

type ReadResourceRequest struct {
	TypeName        string
	PriorState      cty.Value
	ProviderMeta    cty.Value
	Private         []byte
	CurrentIdentity *tfcompat.ResourceIdentity
	Timeout         time.Duration // Zero uses the plugin's lifetime.
}

type ReadResourceResponse struct {
	NewState    cty.Value
	Private     []byte
	Identity    *tfcompat.ResourceIdentity
	Diagnostics Diagnostics
}

type ImportResourceStateRequest struct {
	TypeName string
	ID       string
}

type ImportResourceStateResponse struct {
	ImportedResources []ImportedResource
	Diagnostics       Diagnostics
}

type ImportedResource struct {
	TypeName string
	State    cty.Value
	Private  []byte
	Identity *tfcompat.ResourceIdentity
}

type DiagnosticSeverity int

const (
	DiagnosticWarning DiagnosticSeverity = iota
	DiagnosticError
)

type Diagnostic struct {
	Severity DiagnosticSeverity
	Summary  string
	Detail   string
	cause    error
}

type Diagnostics []Diagnostic

func (d Diagnostics) HasErrors() bool {
	for _, diag := range d {
		if diag.Severity == DiagnosticError {
			return true
		}
	}
	return false
}

func (d Diagnostics) Err() error {
	if !d.HasErrors() {
		return nil
	}
	// Preserve the gRPC status of transport failures for retry decisions.
	if len(d) == 1 && d[0].cause != nil {
		return d[0].cause
	}
	messages := make([]string, 0, len(d))
	for _, diag := range d {
		if diag.Severity != DiagnosticError {
			continue
		}
		if diag.Detail == "" {
			messages = append(messages, diag.Summary)
		} else {
			messages = append(messages, diag.Summary+": "+diag.Detail)
		}
	}
	return errors.New(strings.Join(messages, "; "))
}

// ErrPluginStopped is the cause of a refresh context that the end of the
// plugin process canceled, not the command.
var ErrPluginStopped = errors.New("the provider plugin stopped")

// ForRefresh scopes an already configured client to one worker batch. Keep
// plugin shutdown cancellation as well as command interrupt cancellation.
func (p *GRPCProvider) ForRefresh(ctx context.Context) (*GRPCProvider, func()) {
	child, cancel := context.WithCancelCause(ctx)
	stopped := func() { cancel(ErrPluginStopped) }
	stop := context.AfterFunc(p.ctx, stopped)
	if p.ctx.Err() != nil {
		stopped()
	}
	p.schemaMu.Lock()
	schema := p.schema
	p.schemaMu.Unlock()
	return &GRPCProvider{client: p.client, ctx: child, schema: schema}, func() {
		stop()
		cancel(nil)
	}
}

const providerRPCTimeout = 5 * time.Minute

func (p *GRPCProvider) GetProviderSchema() GetProviderSchemaResponse {
	p.schemaMu.Lock()
	defer p.schemaMu.Unlock()
	if p.schema != nil {
		return *p.schema
	}

	ctx, cancel := context.WithTimeout(p.ctx, providerRPCTimeout)
	defer cancel()
	resp, cache := p.client.GetProviderSchema(ctx)
	if cache {
		resp.impliedTypes = new(sync.Map)
		p.schema = &resp
	}
	return resp
}

func (p *GRPCProvider) ConfigureProvider(r ConfigureProviderRequest) ConfigureProviderResponse {
	schema := p.GetProviderSchema()
	if schema.Diagnostics.HasErrors() {
		return ConfigureProviderResponse{Diagnostics: schema.Diagnostics}
	}
	ctx, cancel := context.WithTimeout(p.ctx, providerRPCTimeout)
	defer cancel()
	return p.client.ConfigureProvider(ctx, r, schema)
}

func (p *GRPCProvider) ReadResource(r ReadResourceRequest) ReadResourceResponse {
	schema := p.GetProviderSchema()
	if schema.Diagnostics.HasErrors() {
		return ReadResourceResponse{Diagnostics: schema.Diagnostics}
	}
	ctx := p.ctx
	if r.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, r.Timeout)
		defer cancel()
	}
	return p.client.ReadResource(ctx, r, schema)
}

func (p *GRPCProvider) ImportResourceState(r ImportResourceStateRequest) ImportResourceStateResponse {
	schema := p.GetProviderSchema()
	if schema.Diagnostics.HasErrors() {
		return ImportResourceStateResponse{Diagnostics: schema.Diagnostics}
	}
	ctx, cancel := context.WithTimeout(p.ctx, providerRPCTimeout)
	defer cancel()
	return p.client.ImportResourceState(ctx, r, schema)
}

// ValidateResourceConfig asks the provider to check a configuration. A plugin
// does not need to be configured for this.
func (p *GRPCProvider) ValidateResourceConfig(typeName string, config cty.Value) Diagnostics {
	schema := p.GetProviderSchema()
	if schema.Diagnostics.HasErrors() {
		return schema.Diagnostics
	}
	block := schema.ResourceTypes[typeName].Block
	if block == nil {
		return diagnosticsFromError(fmt.Errorf("missing schema for resource type %q", typeName))
	}
	raw, err := msgpack.Marshal(config, schema.ResourceType(block).WithoutOptionalAttributesDeep())
	if err != nil {
		return diagnosticsFromError(err)
	}
	ctx, cancel := context.WithTimeout(p.ctx, providerRPCTimeout)
	defer cancel()
	return p.client.ValidateResourceConfig(ctx, typeName, raw)
}

func (p provider5Client) GetProviderSchema(ctx context.Context) (GetProviderSchemaResponse, bool) {
	protoResp, err := p.client.GetSchema(
		ctx,
		&tfplugin5.GetProviderSchema_Request{},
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
	ids, err := p.client.GetResourceIdentitySchemas(ctx, &tfplugin5.GetResourceIdentitySchemas_Request{}, grpc.MaxCallRecvMsgSize(maxSchemaRecvSize))
	cache := setIdentitySchemas(&resp, ids.GetIdentitySchemas(), diagnosticsFromProto(ids.GetDiagnostics()), err)
	return resp, cache
}

func (p provider5Client) ConfigureProvider(ctx context.Context, r ConfigureProviderRequest, schema GetProviderSchemaResponse) ConfigureProviderResponse {
	configType := schema.Provider.Block.ImpliedType()
	mp, err := msgpack.Marshal(r.Config, configType)
	if err != nil {
		return ConfigureProviderResponse{Diagnostics: diagnosticsFromError(err)}
	}
	terraformVersion := r.TerraformVersion
	if terraformVersion == "" {
		terraformVersion = tfcompat.TerraformVersion
	}
	protoResp, err := p.client.Configure(ctx, &tfplugin5.Configure_Request{
		TerraformVersion: terraformVersion,
		Config:           &tfplugin5.DynamicValue{Msgpack: mp},
	})
	if err != nil {
		return ConfigureProviderResponse{Diagnostics: diagnosticsFromError(err)}
	}
	return ConfigureProviderResponse{Diagnostics: diagnosticsFromProto(protoResp.Diagnostics)}
}

func (p provider5Client) ReadResource(ctx context.Context, r ReadResourceRequest, schema GetProviderSchemaResponse) ReadResourceResponse {
	resourceSchema, ok := schema.ResourceTypes[r.TypeName]
	if !ok {
		return ReadResourceResponse{Diagnostics: diagnosticsFromError(fmt.Errorf("missing schema for resource type %q", r.TypeName))}
	}
	stateType := schema.ResourceType(resourceSchema.Block)
	mp, err := msgpack.Marshal(r.PriorState, stateType)
	if err != nil {
		return ReadResourceResponse{Diagnostics: diagnosticsFromError(err)}
	}
	protoReq := &tfplugin5.ReadResource_Request{
		TypeName:     r.TypeName,
		CurrentState: &tfplugin5.DynamicValue{Msgpack: mp},
		Private:      r.Private,
	}
	if r.CurrentIdentity != nil {
		data, err := schema.marshalIdentity(r.TypeName, r.CurrentIdentity)
		if err != nil {
			return ReadResourceResponse{Diagnostics: diagnosticsFromError(err)}
		}
		protoReq.CurrentIdentity = &tfplugin5.ResourceIdentityData{IdentityData: &tfplugin5.DynamicValue{Msgpack: data}}
	}
	if shouldSendProviderMeta(r.ProviderMeta, schema.ProviderMeta) {
		metaMP, err := msgpack.Marshal(r.ProviderMeta, schema.ProviderMeta.Block.ImpliedType())
		if err != nil {
			return ReadResourceResponse{Diagnostics: diagnosticsFromError(err)}
		}
		protoReq.ProviderMeta = &tfplugin5.DynamicValue{Msgpack: metaMP}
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
	identity, err := decodeIdentity(schema, r.TypeName, protoResp.NewIdentity, decodeDynamicValue)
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

func (p provider5Client) ImportResourceState(ctx context.Context, r ImportResourceStateRequest, schema GetProviderSchemaResponse) ImportResourceStateResponse {
	protoResp, err := p.client.ImportResourceState(ctx, &tfplugin5.ImportResourceState_Request{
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
		identity, err := decodeIdentity(schema, imported.TypeName, imported.Identity, decodeDynamicValue)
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

func (p provider5Client) ValidateResourceConfig(ctx context.Context, typeName string, config []byte) Diagnostics {
	resp, err := p.client.ValidateResourceTypeConfig(ctx, &tfplugin5.ValidateResourceTypeConfig_Request{
		TypeName: typeName,
		Config:   &tfplugin5.DynamicValue{Msgpack: config},
	})
	if err != nil {
		return diagnosticsFromError(err)
	}
	return diagnosticsFromProto(resp.Diagnostics)
}

func shouldSendProviderMeta(providerMeta cty.Value, schema configschema.Schema) bool {
	if schema.Block == nil || providerMeta == cty.NilVal {
		return false
	}
	return providerMeta.IsWhollyKnown() && !providerMeta.IsNull()
}

func decodeDynamicValue(v *tfplugin5.DynamicValue, ty cty.Type) (cty.Value, error) {
	return decodeWireValue(v.GetMsgpack(), v.GetJson(), ty)
}

func decodeWireValue(packed, raw []byte, ty cty.Type) (res cty.Value, err error) {
	// Optional attributes constrain configuration, not concrete state. A null
	// nested object otherwise retains a different type than its populated peers.
	ty = ty.WithoutOptionalAttributesDeep()
	res = cty.NullVal(ty)
	defer func() {
		if rec := recover(); rec != nil {
			res = cty.NullVal(ty)
			err = fmt.Errorf("decode provider dynamic value: %v", rec)
		}
	}()
	switch {
	case len(packed) > 0:
		res, err = msgpack.Unmarshal(packed, ty)
	case len(raw) > 0:
		res, err = ctyjson.Unmarshal(raw, ty)
	}
	return res, err
}

func (r *GetProviderSchemaResponse) attributeType(name string, raw []byte) cty.Type {
	ty, err := ctyjson.UnmarshalType(raw)
	if err != nil {
		r.Diagnostics = append(r.Diagnostics, Diagnostic{
			Severity: DiagnosticError,
			Summary:  fmt.Sprintf("invalid provider schema type for attribute %q", name),
			Detail:   err.Error(),
		})
		return cty.NilType
	}
	return ty
}

func (r *GetProviderSchemaResponse) protoToProviderSchema(s *tfplugin5.Schema) configschema.Schema {
	if s == nil {
		return emptySchema()
	}
	return configschema.Schema{
		Version: s.Version,
		Block:   r.protoToConfigSchema(s.Block),
	}
}

func emptySchema() configschema.Schema {
	return configschema.Schema{Block: configschema.EmptyBlock()}
}

func (r *GetProviderSchemaResponse) protoToConfigSchema(b *tfplugin5.Schema_Block) *configschema.Block {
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
		attr := &configschema.Attribute{
			Description:     a.Description,
			DescriptionKind: schemaStringKind(a.DescriptionKind),
			Required:        a.Required,
			Optional:        a.Optional,
			Computed:        a.Computed,
			Sensitive:       a.Sensitive,
			Deprecated:      a.Deprecated,
			WriteOnly:       a.WriteOnly,
		}
		if len(a.Type) == 0 {
			attr.Type = cty.DynamicPseudoType
		} else {
			attr.Type = r.attributeType(a.Name, a.Type)
		}
		block.Attributes[a.Name] = attr
	}
	for _, nested := range b.BlockTypes {
		block.BlockTypes[nested.TypeName] = r.protoToNestedBlock(nested)
	}
	return block
}

func (r *GetProviderSchemaResponse) protoToNestedBlock(b *tfplugin5.Schema_NestedBlock) *configschema.NestedBlock {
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

func schemaStringKind(k tfplugin5.StringKind) configschema.StringKind {
	switch k {
	case tfplugin5.StringKind_MARKDOWN:
		return configschema.StringMarkdown
	default:
		return configschema.StringPlain
	}
}

func schemaNestingMode(n tfplugin5.Schema_NestedBlock_NestingMode) configschema.NestingMode {
	switch n {
	case tfplugin5.Schema_NestedBlock_SINGLE:
		return configschema.NestingSingle
	case tfplugin5.Schema_NestedBlock_GROUP:
		return configschema.NestingGroup
	case tfplugin5.Schema_NestedBlock_LIST:
		return configschema.NestingList
	case tfplugin5.Schema_NestedBlock_SET:
		return configschema.NestingSet
	case tfplugin5.Schema_NestedBlock_MAP:
		return configschema.NestingMap
	default:
		return 0
	}
}

func diagnosticsFromProto(ds []*tfplugin5.Diagnostic) Diagnostics {
	diags := make(Diagnostics, 0, len(ds))
	for _, d := range ds {
		severity := DiagnosticWarning
		if d.Severity == tfplugin5.Diagnostic_ERROR {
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

func diagnosticsFromError(err error) Diagnostics {
	if err == nil {
		return nil
	}
	return Diagnostics{{
		Severity: DiagnosticError,
		Summary:  err.Error(),
		cause:    err,
	}}
}
