// SPDX-License-Identifier: Apache-2.0

package providerproto_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils/providerwrapper"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat/internal/tfplugin5"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat/internal/tfplugin6"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat/providerproto"
	"github.com/hashicorp/go-plugin"
	"github.com/zclconf/go-cty/cty"
	"github.com/zclconf/go-cty/cty/msgpack"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
)

func TestRefreshVerifiesImportedState(t *testing.T) {
	for _, version := range []int{5, 6} {
		for _, tc := range []struct {
			name        string
			wantReads   int32
			wantImports int32
			wantID      string
			wantErr     string
		}{
			{"direct", 1, 0, "provider-id", ""},
			{"import", 2, 1, "provider-id", ""},
			{"preserve ID", 2, 1, "discovery-id", ""},
			{"deleted", 2, 1, "", "read imported resource: provider read returned null"},
			{"auth", 1, 0, "", "ExpiredToken"},
			{"unauthenticated", 1, 0, "", "Unauthenticated"},
			{"verification error", 2, 1, "", "read denied"},
			{"wrong type", 1, 1, "", `import returned type "other", expected "example"`},
			{"no results", 1, 1, "", "import returned 0 resources, expected exactly one"},
			{"multiple", 1, 1, "", "import returned 2 resources, expected exactly one"},
			{"null import", 1, 1, "", "import returned null"},
			{"unknown import", 1, 1, "", "import returned unknown values"},
			{"unknown verification", 2, 1, "", "read imported resource: provider read returned unknown values"},
		} {
			t.Run(fmt.Sprintf("v%d/%s", version, tc.name), func(t *testing.T) {
				script := &refreshScript{scenario: tc.name}
				if tc.name == "unknown import" || tc.name == "unknown verification" {
					v := cty.ObjectVal(map[string]cty.Value{
						"id":   cty.StringVal("read-id"),
						"name": cty.UnknownVal(cty.String),
					})
					data, err := msgpack.Marshal(v, v.Type())
					if err != nil {
						t.Fatal(err)
					}
					if tc.name == "unknown import" {
						script.importMsgpack = data
					} else {
						script.readMsgpack = data
					}
				}
				server := grpc.NewServer()
				if version == 5 {
					tfplugin5.RegisterProviderServer(server, &refreshServer5{script: script})
				} else {
					tfplugin6.RegisterProviderServer(server, &refreshServer6{script: script})
				}
				conn := providerproto.ServeBufConn(t, server, bufconn.Listen(1<<16))
				factory := providerproto.VersionedPlugins[version][providerproto.ProviderPluginName].(plugin.GRPCPlugin)
				client, err := factory.GRPCClient(t.Context(), nil, conn)
				if err != nil {
					t.Fatal(err)
				}
				// Even a zero retry budget must issue the initial read.
				wrapper := providerwrapper.ProviderWrapper{Provider: client.(*providerproto.GRPCProvider)}
				got, err := wrapper.Refresh(&tfcompat.InstanceInfo{Type: "example"}, &tfcompat.InstanceState{
					ID: "discovery-id",
					Meta: map[string]any{
						"import_id":                            "parent:child",
						tfcompat.MetaKeyPreserveIDAfterRefresh: true,
					},
				})
				if reads, imports := script.reads.Load(), script.imports.Load(); reads != tc.wantReads || imports != tc.wantImports {
					t.Errorf("reads/imports = %d/%d, want %d/%d", reads, imports, tc.wantReads, tc.wantImports)
				}
				if tc.wantErr != "" {
					if got != nil || err == nil || !strings.Contains(err.Error(), tc.wantErr) || strings.Contains(err.Error(), "opaque") {
						t.Fatalf("got state = %t, error = %v, want no state and %q", got != nil, err, tc.wantErr)
					}
					if tc.name == "verification error" && !strings.Contains(err.Error(), "missing parent key") {
						t.Fatalf("fallback lost the original read error: %v", err)
					}
					return
				}
				if err != nil || got == nil || got.ID != tc.wantID || got.Attributes["name"] != "verified" || got.Meta["schema_version"] != 3 {
					t.Fatalf("expected verified state with ID %q, got %+v, error %v", tc.wantID, got, err)
				}
				if tc.name == "preserve ID" && got.Attributes["id"] != "" {
					t.Fatal("preserved internal ID leaked into provider attributes")
				}
				raw, err := json.Marshal(got)
				if err != nil || strings.Contains(string(raw), "opaque") || strings.Contains(string(raw), "b3BhcXVl") {
					t.Fatalf("expected serializable state without private bytes, error = %v", err)
				}
			})
		}
	}
}

type refreshScript struct {
	scenario      string
	reads         atomic.Int32
	imports       atomic.Int32
	importMsgpack []byte
	readMsgpack   []byte
}

func (s *refreshScript) read(ctx context.Context, state, private []byte) (jsonState, msgpackState []byte, err error) {
	s.reads.Add(1)
	v, err := msgpack.Unmarshal(state, cty.Object(map[string]cty.Type{"id": cty.String, "name": cty.String}))
	if err != nil {
		return nil, nil, err
	}
	switch v.GetAttr("id").AsString() {
	case "discovery-id":
		switch s.scenario {
		case "auth":
			return nil, nil, errors.New("ExpiredToken")
		case "verification error":
			return nil, nil, errors.New("missing parent key")
		case "unauthenticated":
			return nil, nil, status.Error(codes.Unauthenticated, "invalid credentials")
		case "direct":
			return []byte(`{"id":"provider-id","name":"verified"}`), nil, nil
		}
		return []byte(`null`), nil, nil
	case "read-id":
		if _, ok := ctx.Deadline(); !ok {
			return nil, nil, errors.New("unbounded verification read")
		}
		if string(private) != "opaque-import\x00" {
			return nil, nil, errors.New("missing importer private data")
		}
		switch s.scenario {
		case "deleted":
			return []byte(`null`), nil, nil
		case "verification error":
			return nil, nil, errors.New("read denied")
		case "preserve ID":
			return []byte(`{"id":null,"name":"verified"}`), nil, nil
		case "unknown verification":
			return nil, s.readMsgpack, nil
		}
		return []byte(`{"id":"provider-id","name":"verified"}`), nil, nil
	default:
		return nil, nil, errors.New("unexpected seed")
	}
}

func (s *refreshScript) imported(id string) (string, []byte, int, error) {
	s.imports.Add(1)
	if id != "parent:child" {
		return "", nil, 0, errors.New("expected the composite import ID")
	}
	typ, state, count := "example", []byte(`{"id":"read-id","name":null}`), 1
	switch s.scenario {
	case "wrong type":
		typ = "other"
	case "no results":
		count = 0
	case "multiple":
		count = 2
	case "null import":
		state = []byte(`null`)
	case "unknown import":
		state = nil
	}
	return typ, state, count, nil
}

type refreshServer5 struct {
	tfplugin5.UnimplementedProviderServer
	script *refreshScript
}

func (*refreshServer5) GetSchema(context.Context, *tfplugin5.GetProviderSchema_Request) (*tfplugin5.GetProviderSchema_Response, error) {
	schema := &tfplugin5.Schema{Version: 3, Block: &tfplugin5.Schema_Block{Attributes: []*tfplugin5.Schema_Attribute{
		{Name: "id", Type: []byte(`"string"`), Computed: true},
		{Name: "name", Type: []byte(`"string"`), Required: true},
	}}}
	return &tfplugin5.GetProviderSchema_Response{ResourceSchemas: map[string]*tfplugin5.Schema{"example": schema, "other": schema}}, nil
}

func (s *refreshServer5) ReadResource(ctx context.Context, req *tfplugin5.ReadResource_Request) (*tfplugin5.ReadResource_Response, error) {
	state, mp, err := s.script.read(ctx, req.CurrentState.Msgpack, req.Private)
	return &tfplugin5.ReadResource_Response{NewState: &tfplugin5.DynamicValue{Json: state, Msgpack: mp}, Private: []byte("opaque-final")}, err
}

func (s *refreshServer5) ImportResourceState(_ context.Context, req *tfplugin5.ImportResourceState_Request) (*tfplugin5.ImportResourceState_Response, error) {
	typ, state, count, err := s.script.imported(req.Id)
	resp := &tfplugin5.ImportResourceState_Response{}
	for range count {
		resp.ImportedResources = append(resp.ImportedResources, &tfplugin5.ImportResourceState_ImportedResource{
			TypeName: typ, State: &tfplugin5.DynamicValue{Json: state, Msgpack: s.script.importMsgpack}, Private: []byte("opaque-import\x00"),
		})
	}
	return resp, err
}

type refreshServer6 struct {
	tfplugin6.UnimplementedProviderServer
	script *refreshScript
}

func (*refreshServer6) GetProviderSchema(context.Context, *tfplugin6.GetProviderSchema_Request) (*tfplugin6.GetProviderSchema_Response, error) {
	schema := &tfplugin6.Schema{Version: 3, Block: &tfplugin6.Schema_Block{Attributes: []*tfplugin6.Schema_Attribute{
		{Name: "id", Type: []byte(`"string"`), Computed: true},
		{Name: "name", Type: []byte(`"string"`), Required: true},
	}}}
	return &tfplugin6.GetProviderSchema_Response{ResourceSchemas: map[string]*tfplugin6.Schema{"example": schema, "other": schema}}, nil
}

func (s *refreshServer6) ReadResource(ctx context.Context, req *tfplugin6.ReadResource_Request) (*tfplugin6.ReadResource_Response, error) {
	state, mp, err := s.script.read(ctx, req.CurrentState.Msgpack, req.Private)
	return &tfplugin6.ReadResource_Response{NewState: &tfplugin6.DynamicValue{Json: state, Msgpack: mp}, Private: []byte("opaque-final")}, err
}

func (s *refreshServer6) ImportResourceState(_ context.Context, req *tfplugin6.ImportResourceState_Request) (*tfplugin6.ImportResourceState_Response, error) {
	typ, state, count, err := s.script.imported(req.Id)
	resp := &tfplugin6.ImportResourceState_Response{}
	for range count {
		resp.ImportedResources = append(resp.ImportedResources, &tfplugin6.ImportResourceState_ImportedResource{
			TypeName: typ, State: &tfplugin6.DynamicValue{Json: state, Msgpack: s.script.importMsgpack}, Private: []byte("opaque-import\x00"),
		})
	}
	return resp, err
}
