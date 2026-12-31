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
	"github.com/chenrui333/terraformer/terraformutils/tfcompat/internal/tfplugin6"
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

// GRPCProviderPlugin connects to a provider of protocol 5.
type GRPCProviderPlugin struct{}

// GRPCProviderPlugin6 connects to a provider of protocol 6.
type GRPCProviderPlugin6 struct{ GRPCProviderPlugin }

func (*GRPCProviderPlugin) Server(*plugin.MuxBroker) (interface{}, error) {
	return nil, errors.New("terraformer only supports provider gRPC plugins")
}

func (*GRPCProviderPlugin) Client(*plugin.MuxBroker, *rpc.Client) (interface{}, error) {
	return nil, errors.New("terraformer only supports provider gRPC plugins")
}

func (*GRPCProviderPlugin) GRPCServer(*plugin.GRPCBroker, *grpc.Server) error {
	return errors.New("terraformer does not serve provider plugins")
}

func (*GRPCProviderPlugin) GRPCClient(ctx context.Context, _ *plugin.GRPCBroker, conn *grpc.ClientConn) (interface{}, error) {
	return newGRPCProvider(ctx, protocol5Conn{conn}), nil
}

func (*GRPCProviderPlugin6) GRPCClient(ctx context.Context, _ *plugin.GRPCBroker, conn *grpc.ClientConn) (interface{}, error) {
	return newGRPCProvider(ctx, conn), nil
}

func newGRPCProvider(ctx context.Context, conn grpc.ClientConnInterface) *GRPCProvider {
	return &GRPCProvider{client: pluginClient{tfplugin6.NewProviderClient(conn)}, ctx: ctx}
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

func shouldSendProviderMeta(providerMeta cty.Value, schema configschema.Schema) bool {
	if schema.Block == nil || providerMeta == cty.NilVal {
		return false
	}
	return providerMeta.IsWhollyKnown() && !providerMeta.IsNull()
}

func decodeDynamicValue(v *tfplugin6.DynamicValue, ty cty.Type) (res cty.Value, err error) {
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
	case len(v.GetMsgpack()) > 0:
		res, err = msgpack.Unmarshal(v.GetMsgpack(), ty)
	case len(v.GetJson()) > 0:
		res, err = ctyjson.Unmarshal(v.GetJson(), ty)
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

func emptySchema() configschema.Schema {
	return configschema.Schema{Block: configschema.EmptyBlock()}
}

//go:noinline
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
