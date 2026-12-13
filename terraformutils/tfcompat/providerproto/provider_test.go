// Copyright 2026 The Terraformer Authors.
// SPDX-License-Identifier: Apache-2.0

package providerproto

import (
	"context"
	"errors"
	"net"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/chenrui333/terraformer/terraformutils/tfcompat/configschema"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat/internal/tfplugin5"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat/internal/tfplugin6"
	"github.com/zclconf/go-cty/cty"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"
)

func TestRefreshBatchCancellation(t *testing.T) {
	for _, source := range []string{"plugin", "command", "finish"} {
		t.Run(source, func(t *testing.T) {
			pluginCtx, closePlugin := context.WithCancel(t.Context())
			defer closePlugin()
			ctx, interrupt := context.WithCancel(t.Context())
			defer interrupt()
			provider := &GRPCProvider{ctx: pluginCtx, schema: &GetProviderSchemaResponse{}}
			batch, finish := provider.ForRefresh(ctx)
			defer finish()
			switch source {
			case "plugin":
				closePlugin()
			case "command":
				interrupt()
			case "finish":
				finish()
			}
			select {
			case <-batch.ctx.Done():
			case <-time.After(time.Second):
				t.Fatal("refresh did not stop")
			}
			if source != "plugin" && pluginCtx.Err() != nil {
				t.Fatal("batch cleanup terminated the owning provider")
			}
		})
	}
}

type startupClient struct {
	providerClient
	schema      GetProviderSchemaResponse
	stallSchema bool
	configured  bool
}

func (c *startupClient) GetProviderSchema(ctx context.Context) (GetProviderSchemaResponse, bool) {
	if c.stallSchema {
		if _, ok := ctx.Deadline(); !ok {
			return GetProviderSchemaResponse{Diagnostics: diagnosticsFromError(errors.New("unbounded schema RPC"))}, false
		}
		<-ctx.Done()
		return GetProviderSchemaResponse{Diagnostics: diagnosticsFromError(ctx.Err())}, false
	}
	return c.schema, true
}

func (c *startupClient) ConfigureProvider(ctx context.Context, _ ConfigureProviderRequest, _ GetProviderSchemaResponse) ConfigureProviderResponse {
	c.configured = true
	if _, ok := ctx.Deadline(); !ok {
		return ConfigureProviderResponse{Diagnostics: diagnosticsFromError(errors.New("unbounded configuration RPC"))}
	}
	<-ctx.Done()
	return ConfigureProviderResponse{Diagnostics: diagnosticsFromError(ctx.Err())}
}

func TestBoundedStartup(t *testing.T) {
	for _, stage := range []string{"schema", "configuration"} {
		t.Run(stage, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				client := &startupClient{stallSchema: stage == "schema"}
				provider := &GRPCProvider{client: client, ctx: t.Context()}
				resp := provider.ConfigureProvider(ConfigureProviderRequest{})
				if !errors.Is(resp.Diagnostics.Err(), context.DeadlineExceeded) || client.configured != (stage == "configuration") {
					t.Fatalf("configured = %v, startup error = %v", client.configured, resp.Diagnostics.Err())
				}
			})
		})
	}
}

func TestSchemaErrorStopsConfiguration(t *testing.T) {
	client := &startupClient{schema: GetProviderSchemaResponse{
		Diagnostics: Diagnostics{{Severity: DiagnosticError, Summary: "schema failed"}},
	}}
	provider := &GRPCProvider{client: client, ctx: t.Context()}
	if err := provider.ConfigureProvider(ConfigureProviderRequest{}).Diagnostics.Err(); err == nil || err.Error() != "schema failed" {
		t.Fatalf("lost schema error: %v", err)
	}
}

func TestMalformedSchemaIsDiagnostic(t *testing.T) {
	for _, version := range []string{"5", "6"} {
		t.Run(version, func(t *testing.T) {
			server := grpc.NewServer()
			var client providerClient
			if version == "5" {
				tfplugin5.RegisterProviderServer(server, &largeSchemaProvider5{malformed: true})
				conn := ServeBufConn(t, server, bufconn.Listen(1<<16))
				client = provider5Client{client: tfplugin5.NewProviderClient(conn)}
			} else {
				tfplugin6.RegisterProviderServer(server, &largeSchemaProvider6{malformed: true})
				conn := ServeBufConn(t, server, bufconn.Listen(1<<16))
				client = provider6Client{client: tfplugin6.NewProviderClient(conn)}
			}
			provider := &GRPCProvider{client: client, ctx: t.Context()}
			if err := provider.GetProviderSchema().Diagnostics.Err(); err == nil || !strings.Contains(err.Error(), "bad_field") {
				t.Fatalf("missing schema type diagnostic: %v", err)
			}
		})
	}
}

func TestVersionedPluginsRegistersProviderProtocols(t *testing.T) {
	for _, version := range []int{5, 6} {
		pluginSet, ok := VersionedPlugins[version]
		if !ok {
			t.Fatalf("protocol %d plugin set is not registered", version)
		}
		if _, ok := pluginSet[ProviderPluginName]; !ok {
			t.Fatalf("protocol %d provider plugin is not registered", version)
		}
	}
}

func TestGetProviderSchemaAllowsLargeResponses(t *testing.T) {
	largeDescription := strings.Repeat("x", 5<<20)
	t.Run("protocol 5", func(t *testing.T) {
		listener := bufconn.Listen(8 << 20)
		server := grpc.NewServer()
		tfplugin5.RegisterProviderServer(server, &largeSchemaProvider5{description: largeDescription})
		conn := ServeBufConn(t, server, listener)

		provider := &GRPCProvider{
			client: provider5Client{client: tfplugin5.NewProviderClient(conn)},
			ctx:    context.Background(),
		}
		assertLargeSchema(t, provider, largeDescription)
	})
	t.Run("protocol 6", func(t *testing.T) {
		listener := bufconn.Listen(8 << 20)
		server := grpc.NewServer()
		tfplugin6.RegisterProviderServer(server, &largeSchemaProvider6{description: largeDescription})
		conn := ServeBufConn(t, server, listener)

		provider := &GRPCProvider{
			client: provider6Client{client: tfplugin6.NewProviderClient(conn)},
			ctx:    context.Background(),
		}
		assertLargeSchema(t, provider, largeDescription)
	})
}

// ServeBufConn connects protocol and wrapper tests to an in-memory provider.
func ServeBufConn(t testing.TB, server *grpc.Server, listener *bufconn.Listener) *grpc.ClientConn {
	t.Helper()
	t.Cleanup(server.Stop)
	t.Cleanup(func() {
		_ = listener.Close()
	})
	go func() {
		_ = server.Serve(listener)
	}()

	conn, err := grpc.NewClient(
		"passthrough:///bufnet",
		grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) {
			return listener.Dial()
		}),
		grpc.WithTransportCredentials(insecure.NewCredentials()),
	)
	if err != nil {
		t.Fatalf("create grpc client: %v", err)
	}
	t.Cleanup(func() {
		_ = conn.Close()
	})
	return conn
}

func assertLargeSchema(t *testing.T, provider *GRPCProvider, largeDescription string) {
	t.Helper()

	resp := provider.GetProviderSchema()
	if resp.Diagnostics.HasErrors() {
		t.Fatalf("GetProviderSchema returned diagnostics: %v", resp.Diagnostics.Err())
	}
	if got := resp.Provider.Block.Description; got != largeDescription {
		t.Fatalf("schema description length = %d, want %d", len(got), len(largeDescription))
	}
}

func TestShouldSendProviderMeta(t *testing.T) {
	metaSchema := configschema.Schema{Block: configschema.EmptyBlock()}
	testCases := map[string]struct {
		value  cty.Value
		schema configschema.Schema
		want   bool
	}{
		"missing schema": {
			value: cty.EmptyObjectVal,
			want:  false,
		},
		"nil value": {
			value:  cty.NilVal,
			schema: metaSchema,
			want:   false,
		},
		"null value": {
			value:  cty.NullVal(cty.EmptyObject),
			schema: metaSchema,
			want:   false,
		},
		"unknown value": {
			value:  cty.UnknownVal(cty.EmptyObject),
			schema: metaSchema,
			want:   false,
		},
		"known value": {
			value:  cty.EmptyObjectVal,
			schema: metaSchema,
			want:   true,
		},
	}

	for name, tc := range testCases {
		t.Run(name, func(t *testing.T) {
			if got := shouldSendProviderMeta(tc.value, tc.schema); got != tc.want {
				t.Fatalf("shouldSendProviderMeta() = %t, want %t", got, tc.want)
			}
		})
	}
}

func TestDecodeDynamicValueReportsMalformedPayloads(t *testing.T) {
	value, err := decodeDynamicValue(&tfplugin5.DynamicValue{Msgpack: []byte{0xc1}}, cty.String)
	if err == nil {
		t.Fatal("decodeDynamicValue() error = nil, want malformed payload error")
	}
	if !value.IsNull() {
		t.Fatalf("decodeDynamicValue() value = %#v, want null fallback", value)
	}

	value, err = decodeDynamicValue6(&tfplugin6.DynamicValue{Msgpack: []byte{0xc1}}, cty.String)
	if err == nil {
		t.Fatal("decodeDynamicValue6() error = nil, want malformed payload error")
	}
	if !value.IsNull() {
		t.Fatalf("decodeDynamicValue6() value = %#v, want null fallback", value)
	}
}

type largeSchemaProvider5 struct {
	tfplugin5.UnimplementedProviderServer

	description string
	malformed   bool
}

func (p *largeSchemaProvider5) GetSchema(context.Context, *tfplugin5.GetProviderSchema_Request) (*tfplugin5.GetProviderSchema_Response, error) {
	block := &tfplugin5.Schema_Block{Description: p.description}
	if p.malformed {
		block.Attributes = []*tfplugin5.Schema_Attribute{{Name: "bad_field", Type: []byte("!")}}
	}
	return &tfplugin5.GetProviderSchema_Response{Provider: &tfplugin5.Schema{Block: block}}, nil
}

type largeSchemaProvider6 struct {
	tfplugin6.UnimplementedProviderServer

	description string
	malformed   bool
}

func (p *largeSchemaProvider6) GetProviderSchema(context.Context, *tfplugin6.GetProviderSchema_Request) (*tfplugin6.GetProviderSchema_Response, error) {
	block := &tfplugin6.Schema_Block{Description: p.description}
	if p.malformed {
		block.Attributes = []*tfplugin6.Schema_Attribute{{Name: "parent", NestedType: &tfplugin6.Schema_Object{
			Attributes: []*tfplugin6.Schema_Attribute{{Name: "bad_field", Type: []byte("!")}},
		}}}
	}
	return &tfplugin6.GetProviderSchema_Response{Provider: &tfplugin6.Schema{Block: block}}, nil
}
