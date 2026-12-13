// SPDX-License-Identifier: Apache-2.0

package providerproto_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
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
			{"missing ID", 1, 0, "", "provider read returned no resource ID"},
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
				// Even a zero retry budget must issue the initial read.
				wrapper := newRefreshFixture(t, version, script)
				got, err := wrapper.Refresh(&tfcompat.InstanceInfo{Type: "example"}, &tfcompat.InstanceState{
					ID: "discovery-id",
					Meta: map[string]any{
						"import_id":                            "parent:child",
						tfcompat.MetaKeyPreserveIDAfterRefresh: tc.name != "missing ID",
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

func newRefreshFixture(t testing.TB, version int, script *refreshScript) *providerwrapper.ProviderWrapper {
	t.Helper()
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
	return &providerwrapper.ProviderWrapper{Provider: client.(*providerproto.GRPCProvider)}
}

func BenchmarkRefreshRPC(b *testing.B) {
	for _, version := range []int{5, 6} {
		for _, scenario := range []string{"direct", "import"} {
			b.Run(fmt.Sprintf("v%d/%s", version, scenario), func(b *testing.B) {
				script := &refreshScript{scenario: scenario}
				wrapper := newRefreshFixture(b, version, script)
				info := &tfcompat.InstanceInfo{Type: "example"}
				seed := &tfcompat.InstanceState{ID: "discovery-id", Meta: map[string]any{"import_id": "parent:child"}}
				if err := wrapper.GetSchema().Diagnostics.Err(); err != nil {
					b.Fatal(err)
				}
				batch, finish := wrapper.ForRefresh(b.Context())
				defer finish()
				b.ReportAllocs()
				for b.Loop() {
					state, err := batch.Refresh(info, seed)
					if err != nil || state.ID != "provider-id" || state.Attributes["name"] != "verified" {
						b.Fatalf("refresh = %+v, %v", state, err)
					}
				}
				b.ReportMetric(float64(script.reads.Load())/float64(b.N), "reads/op")
				b.ReportMetric(float64(script.imports.Load())/float64(b.N), "imports/op")
				b.ReportMetric(float64(script.schemas.Load()), "schemas/batch")
			})
		}
	}
}

func TestConcurrentRefreshSharesSchema(t *testing.T) {
	for _, version := range []int{5, 6} {
		t.Run(fmt.Sprintf("v%d", version), func(t *testing.T) {
			script := &refreshScript{scenario: "direct"}
			wrapper := newRefreshFixture(t, version, script)
			batch, finish := wrapper.ForRefresh(t.Context())
			defer finish()
			const n = 12
			attrs := map[string]string{"name": "seed"}
			start := make(chan struct{})
			var wg sync.WaitGroup
			for range n {
				wg.Go(func() {
					<-start
					state, err := batch.Refresh(&tfcompat.InstanceInfo{Type: "example"}, &tfcompat.InstanceState{ID: "discovery-id", Attributes: attrs})
					if err != nil || state.ID != "provider-id" {
						t.Errorf("refresh = %+v, %v", state, err)
					}
				})
			}
			close(start)
			wg.Wait()
			if script.schemas.Load() != 1 || script.reads.Load() != n || script.imports.Load() != 0 {
				t.Errorf("schemas/reads/imports = %d/%d/%d, want 1/%d/0", script.schemas.Load(), script.reads.Load(), script.imports.Load(), n)
			}
			finish()
			if err := batch.Wait(0); !errors.Is(err, context.Canceled) {
				t.Errorf("finished batch still pacing new reads: %v", err)
			}
		})
	}
}

func TestAuthFailureStopsRefreshBatch(t *testing.T) {
	for _, prior := range []bool{true, false} {
		t.Run(fmt.Sprintf("prior=%t", prior), func(t *testing.T) {
			script := &refreshScript{scenario: "auth batch", started: make(chan struct{})}
			owner := newRefreshFixture(t, 6, script)
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
			defer cancel()
			batch, finish := owner.ForRefresh(ctx)
			defer finish()
			report := importreport.New()
			if prior {
				report.SetAuthFailed("session")
			}
			mapping := terraformutils.NewProvidersMapping(nil)
			service := &terraformutils.Service{Resources: []terraformutils.Resource{
				terraformutils.NewSimpleResource("blocked", "blocked", "example", "demo", nil),
				terraformutils.NewSimpleResource("discovery-id", "expired", "example", "demo", nil),
			}}
			mapping.AddService("examples", service)
			if err := terraformutils.RefreshResourcesByProvider(mapping, batch, report, "session"); err != nil {
				t.Fatal(err)
			}
			if ctx.Err() != nil || !report.IsAuthFailed("session") || len(service.Resources) != 0 {
				t.Fatalf("failed batch, context = %v, report = %+v", ctx.Err(), report.Events)
			}
			wantReads, wantFailures := int32(2), 1
			if prior {
				wantReads, wantFailures = 0, 0
			}
			summary := report.Summary()
			if script.reads.Load() != wantReads || script.imports.Load() != 0 ||
				summary.ResourcesFailed != wantFailures || summary.ResourcesSkipped != 2-wantFailures {
				t.Fatalf("reads/imports = %d/%d, report = %+v", script.reads.Load(), script.imports.Load(), report.Events)
			}
			if state, err := owner.Refresh(&tfcompat.InstanceInfo{Type: "example"}, &tfcompat.InstanceState{ID: "owner"}); err != nil || state.ID != "owner" {
				t.Fatalf("batch canceled owner: %+v, %v", state, err)
			}
		})
	}
}

type refreshScript struct {
	scenario      string
	started       chan struct{}
	schemas       atomic.Int32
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
	case "owner":
		return []byte(`{"id":"owner","name":"verified"}`), nil, nil
	case "blocked":
		close(s.started)
		<-ctx.Done()
		return nil, nil, ctx.Err()
	case "discovery-id":
		switch s.scenario {
		case "auth batch":
			select {
			case <-s.started:
				return nil, nil, status.Error(codes.Unauthenticated, "login required")
			case <-ctx.Done():
				return nil, nil, ctx.Err()
			}
		case "auth":
			return nil, nil, errors.New("ExpiredToken")
		case "verification error":
			return nil, nil, errors.New("missing parent key")
		case "unauthenticated":
			return nil, nil, status.Error(codes.Unauthenticated, "invalid credentials")
		case "direct":
			return []byte(`{"id":"provider-id","name":"verified"}`), nil, nil
		case "missing ID":
			return []byte(`{"id":null,"name":"verified"}`), nil, nil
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

func (s *refreshServer5) GetSchema(context.Context, *tfplugin5.GetProviderSchema_Request) (*tfplugin5.GetProviderSchema_Response, error) {
	s.script.schemas.Add(1)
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

func (s *refreshServer6) GetProviderSchema(context.Context, *tfplugin6.GetProviderSchema_Request) (*tfplugin6.GetProviderSchema_Response, error) {
	s.script.schemas.Add(1)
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
