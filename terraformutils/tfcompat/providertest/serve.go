// SPDX-License-Identifier: Apache-2.0

// Package providertest serves a synthetic Terraform provider plugin, so that
// tests can run an import through the real plugin protocol.
package providertest

import (
	"context"
	"errors"
	"net/rpc"

	"github.com/chenrui333/terraformer/terraformutils/tfcompat/configschema"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat/internal/tfplugin5"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat/providerproto"
	"github.com/hashicorp/go-plugin"
	"github.com/zclconf/go-cty/cty"
	ctyjson "github.com/zclconf/go-cty/cty/json"
	"github.com/zclconf/go-cty/cty/msgpack"
	"google.golang.org/grpc"
)

// Provider describes the plugin. Errors reach Terraformer as diagnostics.
type Provider struct {
	Config    *configschema.Block
	Types     map[string]*configschema.Block
	Configure func(config cty.Value) error
	Read      func(kind string, prior cty.Value) (cty.Value, error)
}

// Serve runs the plugin until Terraformer stops it.
func Serve(p Provider) {
	plugin.Serve(&plugin.ServeConfig{
		HandshakeConfig:  providerproto.Handshake,
		VersionedPlugins: map[int]plugin.PluginSet{5: {providerproto.ProviderPluginName: &servedPlugin{p}}},
		GRPCServer:       plugin.DefaultGRPCServer,
	})
}

type servedPlugin struct{ provider Provider }

func (*servedPlugin) Server(*plugin.MuxBroker) (any, error) { return nil, errors.New("gRPC only") }

func (*servedPlugin) Client(*plugin.MuxBroker, *rpc.Client) (any, error) {
	return nil, errors.New("gRPC only")
}

func (*servedPlugin) GRPCClient(context.Context, *plugin.GRPCBroker, *grpc.ClientConn) (any, error) {
	return nil, errors.New("server only")
}

func (s *servedPlugin) GRPCServer(_ *plugin.GRPCBroker, server *grpc.Server) error {
	tfplugin5.RegisterProviderServer(server, &providerServer{provider: s.provider})
	return nil
}

type providerServer struct {
	tfplugin5.UnimplementedProviderServer
	provider Provider
}

func (s *providerServer) GetSchema(context.Context, *tfplugin5.GetProviderSchema_Request) (*tfplugin5.GetProviderSchema_Response, error) {
	config, err := encodeBlock(s.provider.Config)
	if err != nil {
		return nil, err
	}
	resp := &tfplugin5.GetProviderSchema_Response{
		Provider: &tfplugin5.Schema{Block: config}, ResourceSchemas: make(map[string]*tfplugin5.Schema),
	}
	for kind, block := range s.provider.Types {
		encoded, err := encodeBlock(block)
		if err != nil {
			return nil, err
		}
		resp.ResourceSchemas[kind] = &tfplugin5.Schema{Block: encoded}
	}
	return resp, nil
}

func (*providerServer) GetResourceIdentitySchemas(context.Context, *tfplugin5.GetResourceIdentitySchemas_Request) (*tfplugin5.GetResourceIdentitySchemas_Response, error) {
	return &tfplugin5.GetResourceIdentitySchemas_Response{}, nil
}

func (s *providerServer) Configure(_ context.Context, req *tfplugin5.Configure_Request) (*tfplugin5.Configure_Response, error) {
	config, err := decodeValue(req.Config, s.provider.Config.ImpliedType())
	if err != nil {
		return nil, err
	}
	return &tfplugin5.Configure_Response{Diagnostics: diagnostics(s.provider.Configure(config))}, nil
}

func (s *providerServer) ReadResource(_ context.Context, req *tfplugin5.ReadResource_Request) (*tfplugin5.ReadResource_Response, error) {
	typ := s.provider.Types[req.TypeName].ImpliedType()
	prior, err := decodeValue(req.CurrentState, typ)
	if err != nil {
		return nil, err
	}
	state, err := s.provider.Read(req.TypeName, prior)
	if err != nil {
		return &tfplugin5.ReadResource_Response{NewState: req.CurrentState, Diagnostics: diagnostics(err)}, nil
	}
	encoded, err := msgpack.Marshal(state, typ)
	if err != nil {
		return nil, err
	}
	return &tfplugin5.ReadResource_Response{NewState: &tfplugin5.DynamicValue{Msgpack: encoded}}, nil
}

func (s *providerServer) ImportResourceState(_ context.Context, req *tfplugin5.ImportResourceState_Request) (*tfplugin5.ImportResourceState_Response, error) {
	return &tfplugin5.ImportResourceState_Response{Diagnostics: diagnostics(errors.New("no importer for " + req.Id))}, nil
}

func diagnostics(err error) []*tfplugin5.Diagnostic {
	if err == nil {
		return nil
	}
	return []*tfplugin5.Diagnostic{{Severity: tfplugin5.Diagnostic_ERROR, Summary: err.Error(), Detail: err.Error()}}
}

func decodeValue(value *tfplugin5.DynamicValue, typ cty.Type) (cty.Value, error) {
	if len(value.GetMsgpack()) != 0 {
		return msgpack.Unmarshal(value.Msgpack, typ)
	}
	return ctyjson.Unmarshal(value.GetJson(), typ)
}

// encodeBlock supports attributes with a cty type and blocks in lists or maps.
func encodeBlock(block *configschema.Block) (*tfplugin5.Schema_Block, error) {
	encoded := &tfplugin5.Schema_Block{}
	for name, attr := range block.Attributes {
		typ, err := ctyjson.MarshalType(attr.Type)
		if err != nil {
			return nil, err
		}
		encoded.Attributes = append(encoded.Attributes, &tfplugin5.Schema_Attribute{
			Name: name, Type: typ, Required: attr.Required, Optional: attr.Optional, Computed: attr.Computed, Sensitive: attr.Sensitive,
		})
	}
	for name, nested := range block.BlockTypes {
		inner, err := encodeBlock(&nested.Block)
		if err != nil {
			return nil, err
		}
		nesting := tfplugin5.Schema_NestedBlock_LIST
		if nested.Nesting == configschema.NestingMap {
			nesting = tfplugin5.Schema_NestedBlock_MAP
		}
		encoded.BlockTypes = append(encoded.BlockTypes, &tfplugin5.Schema_NestedBlock{TypeName: name, Block: inner, Nesting: nesting})
	}
	return encoded, nil
}
