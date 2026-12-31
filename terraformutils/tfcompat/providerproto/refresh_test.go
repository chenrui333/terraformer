// SPDX-License-Identifier: Apache-2.0

package providerproto_test

import (
	"bytes"
	"context"
	"encoding/base64"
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
	ctyjson "github.com/zclconf/go-cty/cty/json"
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
			{"import first", 1, 1, "provider-id", ""},
			{"import first deleted", 1, 1, "", "read imported resource: provider read returned null"},
			{"preserve ID", 2, 1, "discovery-id", ""},
			{"missing ID", 1, 0, "", "provider read returned no resource ID"},
			{"no ID in schema", 1, 0, "discovery-id", ""},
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
			{"bad identity", 2, 1, "", "invalid resource identity"},
			{"unknown identity", 2, 1, "", "invalid resource identity"},
			{"empty read envelope", 2, 1, "", "read imported resource: invalid resource identity"},
			{"empty read payload", 2, 1, "", "read imported resource: invalid resource identity"},
			{"empty import envelope", 1, 1, "", "invalid resource identity"},
			{"empty import payload", 1, 1, "", "invalid resource identity"},
		} {
			t.Run(fmt.Sprintf("v%d/%s", version, tc.name), func(t *testing.T) {
				script := &refreshScript{scenario: tc.name}
				if tc.name == "unknown identity" {
					script.identityMsgpack = identityMsgpack(t, cty.UnknownVal(cty.String))
				}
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
						tfcompat.MetaKeyImportBeforeRead:       strings.HasPrefix(tc.name, "import first"),
						tfcompat.MetaKeyPreserveIDAfterRefresh: tc.name != "missing ID" && tc.name != "no ID in schema",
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
				if got.Meta["import_id"] != "parent:child" || len(got.Meta) != 2 {
					t.Fatalf("expected the schema version and import ID, got %v", got.Meta)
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

// The provider returns one ID for all of these, as it does for an R2 bucket name
// that exists in several jurisdictions.
func TestRefreshKeepsImportIdentity(t *testing.T) {
	for _, version := range []int{5, 6} {
		wrapper := newRefreshFixture(t, version, &refreshScript{scenario: "direct"})
		row := func(importID string) terraformutils.Resource {
			r := terraformutils.NewSimpleResource("shared", "row "+importID, "example", "demo", nil)
			if importID != "" {
				r.InstanceState.Meta = map[string]any{"import_id": importID}
			}
			return r
		}
		service := terraformutils.Service{
			Filter: []terraformutils.ResourceFilter{{FieldPath: "id", AcceptableValues: []string{"shared"}}},
			Resources: []terraformutils.Resource{
				row("default/shared"), row("eu/shared"), row("eu/shared"), row(""), row(""),
			},
		}
		service.InitialCleanup()
		for i := range service.Resources {
			r := &service.Resources[i]
			before := r.InstanceState.Meta["import_id"]
			r.Refresh(wrapper)
			if r.RefreshError != nil {
				t.Fatal(r.RefreshError)
			}
			// Without an import ID, saved plans keep the exact metadata they had.
			if after, ok := r.InstanceState.Meta["import_id"]; after != before || ok != (before != nil) {
				t.Errorf("v%d: import ID %v became %v", version, before, after)
			}
		}
		service.PostRefreshCleanup()
		if len(service.Resources) != 3 {
			t.Errorf("v%d: kept %d objects, want 3", version, len(service.Resources))
		}
		state, err := terraformutils.PrintTfState(service.Resources)
		if err != nil || bytes.Contains(state, []byte("import_id")) || bytes.Contains(state, []byte("eu/shared")) {
			t.Errorf("v%d: the import ID reached the state: %v", version, err)
		}
	}
}

// An attribute filter must see the value from discovery if the provider reads none.
func TestRefreshRestoresDiscoveredValue(t *testing.T) {
	for _, version := range []int{5, 6} {
		for scenario, want := range map[string]string{"missing name": "listed", "direct": "verified"} {
			wrapper := newRefreshFixture(t, version, &refreshScript{scenario: scenario})
			r := terraformutils.NewSimpleResource("discovery-id", "row", "example", "demo", nil)
			r.InstanceState.Meta = map[string]any{tfcompat.MetaKeyDiscovered: map[string]string{"name": "listed", "unknown": "ignored"}}
			service := terraformutils.Service{
				Filter:    []terraformutils.ResourceFilter{{FieldPath: "name", AcceptableValues: []string{want}}},
				Resources: []terraformutils.Resource{r},
			}
			service.InitialCleanup()
			for i := range service.Resources {
				service.Resources[i].Refresh(wrapper)
				if err := service.Resources[i].RefreshError; err != nil {
					t.Fatal(err)
				}
			}
			service.PostRefreshCleanup()
			if len(service.Resources) != 1 {
				t.Fatalf("v%d %s: kept %d objects, want 1", version, scenario, len(service.Resources))
			}
			state := service.Resources[0].InstanceState
			if _, ok := state.Attributes["unknown"]; ok || !state.HasCurrentTypedAttributes() ||
				!strings.Contains(string(state.TypedAttributes), `"name":"`+want+`"`) || state.Meta[tfcompat.MetaKeyDiscovered] != nil {
				t.Errorf("v%d %s: got %v, %s and %v", version, scenario, state.Attributes, state.TypedAttributes, state.Meta)
			}
		}
	}
}

// Terraform needs the type of each dynamic value to read the state again, but
// the configuration contains the value alone.
func TestRefreshKeepsDynamicTypes(t *testing.T) {
	text, null := cty.StringVal, cty.NullVal
	size := cty.MustParseNumberVal("9007199254740993")
	value := cty.ObjectVal(map[string]cty.Value{
		"id": text("one"), "any": text("1.2"), "size": size, "unset": null(cty.DynamicPseudoType), "cleared": null(cty.String),
		"body": cty.ObjectVal(map[string]cty.Value{
			"list": cty.ListVal([]cty.Value{size}), "set": cty.SetVal([]cty.Value{text("b"), text("a")}),
			"tuple": cty.TupleVal([]cty.Value{cty.True, null(cty.String)}), "value": text("inner"), "type": text("named"),
		}),
		"items":  cty.ListVal([]cty.Value{text("a"), text("b")}),
		"groups": cty.SetVal([]cty.Value{cty.True}),
		"labels": cty.MapVal(map[string]cty.Value{"team.a": size}),
		"nested": cty.ObjectVal(map[string]cty.Value{"flags": cty.NumberIntVal(128), "tag": text("issue")}),
		"rule":   cty.TupleVal([]cty.Value{cty.ObjectVal(map[string]cty.Value{"match": cty.True, "key": text("synthetic")})}),
	})
	const want = `{"any":{"value":"1.2","type":"string"},"body":{"value":{"list":[9007199254740993],"set":["a","b"],"tuple":[true,null],
		"type":"named","value":"inner"},"type":["object",{"list":["list","number"],"set":["set","string"],"tuple":["tuple",["bool","string"]],
		"type":"string","value":"string"}]},"cleared":{"value":null,"type":"string"},"groups":[{"value":true,"type":"bool"}],"id":"one",
		"items":[{"value":"a","type":"string"},{"value":"b","type":"string"}],"labels":{"team.a":{"value":9007199254740993,"type":"number"}},
		"nested":{"flags":{"value":128,"type":"number"},"tag":"issue"},
		"rule":{"value":[{"key":"synthetic","match":true}],"type":["tuple",[["object",{"key":"string","match":"bool"}]]]},
		"size":{"value":9007199254740993,"type":"number"},"unset":null}`
	for _, version := range []int{5, 6} {
		script := &refreshScript{dynamicState: []byte("schema only")}
		wrapper := newRefreshFixture(t, version, script)
		typ := wrapper.GetSchema().ResourceTypes["example"].Block.ImpliedType()
		data, err := msgpack.Marshal(value, typ)
		if err != nil {
			t.Fatal(err)
		}
		script.dynamicState, script.importMsgpack = data, data
		r := terraformutils.NewSimpleResource("one", "one", "example", "demo", nil)
		r.InstanceState.Meta = map[string]any{"import_id": "parent:child"}
		r.Refresh(wrapper)
		if r.RefreshError != nil {
			t.Fatal(r.RefreshError)
		}
		var expected, got bytes.Buffer
		if err := errors.Join(json.Compact(&expected, []byte(want)), json.Compact(&got, r.InstanceState.TypedAttributes)); err != nil {
			t.Fatal(err)
		}
		if got.String() != expected.String() {
			t.Errorf("v%d: got  %s\nwant %s", version, &got, &expected)
		}
		// This is how Terraform decodes the attributes of a state file.
		decoded, err := ctyjson.Unmarshal(r.InstanceState.TypedAttributes, typ.WithoutOptionalAttributesDeep())
		if err != nil || !decoded.RawEquals(value) {
			t.Errorf("v%d: Terraform would read %#v: %v", version, decoded, err)
		}
		if err := errors.Join(r.ConvertTFstate(wrapper), r.ConvertTypedState(wrapper)); err != nil {
			t.Fatal(err)
		}
		if item, err := json.Marshal(r.Item); err != nil || !strings.HasPrefix(string(item), `{"any":"1.2","body":{"list":[9007199254740993],"set":["a","b"],`) ||
			!strings.Contains(string(item), `"items":["a","b"],"labels":{"team.a":9007199254740993},"nested":{"flags":128,"tag":"issue"},"rule":[{"key":"synthetic","match":true}],"size":9007199254740993`) {
			t.Errorf("v%d: configuration contains type information: %s, %v", version, item, err)
		}
	}
}

const (
	finalPrivate = "opaque-final\x00\xff"
	seedIdentity = `{"region":"fixture","key":"lookup-only"}`
)

func identityMsgpack(t *testing.T, key cty.Value) []byte {
	t.Helper()
	v := cty.ObjectVal(map[string]cty.Value{"key": key, "region": cty.StringVal("fixture")})
	raw, err := msgpack.Marshal(v, v.Type())
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestRefreshStateHandoff(t *testing.T) {
	for _, version := range []int{5, 6} {
		for _, scenario := range []string{"direct", "identity"} {
			t.Run(fmt.Sprintf("v%d/%s", version, scenario), func(t *testing.T) {
				script := &refreshScript{scenario: scenario}
				if scenario == "identity" {
					script.identityMsgpack = identityMsgpack(t, cty.StringVal("verified-key"))
				}
				wrapper := newRefreshFixture(t, version, script)
				r := terraformutils.NewSimpleResource("discovery-id", "test", "example", "demo", nil)
				r.InstanceState.Meta = map[string]any{"import_id": "parent:child"}
				r.Refresh(wrapper)
				if r.RefreshError != nil {
					t.Fatal(r.RefreshError)
				}
				if err := r.ConvertTFstate(wrapper); err != nil {
					t.Fatal(err)
				}
				if err := r.ConvertTypedState(wrapper); err != nil {
					t.Fatal(err)
				}

				private := base64.StdEncoding.EncodeToString([]byte(finalPrivate))
				plan, err := json.Marshal(r)
				if err != nil {
					t.Fatal(err)
				}
				hcl, err := terraformutils.HclPrintResource([]terraformutils.Resource{r}, nil, "hcl", true)
				if err != nil {
					t.Fatal(err)
				}
				for _, output := range [][]byte{plan, hcl} {
					for _, marker := range []string{"opaque", private, "lookup-only", "verified-key"} {
						if bytes.Contains(output, []byte(marker)) {
							t.Fatal("provider metadata leaked outside state")
						}
					}
				}
				other := terraformutils.NewSimpleResource("other", "a", "example", "demo", nil)
				raw, err := terraformutils.PrintTfState([]terraformutils.Resource{r, other})
				if err != nil {
					t.Fatal(err)
				}
				reversed, err := terraformutils.PrintTfState([]terraformutils.Resource{other, r})
				if err != nil || !bytes.Equal(raw, reversed) {
					t.Fatalf("state depends on discovery order: %v", err)
				}
				var state struct {
					Resources []struct {
						Instances []map[string]any `json:"instances"`
					} `json:"resources"`
				}
				if err := json.Unmarshal(raw, &state); err != nil {
					t.Fatal(err)
				}
				instance := state.Resources[1].Instances[0]
				if instance["private"] != private || instance["schema_version"] != 3.0 || instance["attributes"].(map[string]any)["id"] != "provider-id" {
					t.Error("state lost the verified private bytes, schema version or provider ID")
				}
				if scenario == "identity" {
					wantVersion := map[int]float64{5: 0, 6: 7}[version]
					id, _ := instance["identity"].(map[string]any)
					if id["key"] != "verified-key" || id["region"] != "fixture" || instance["identity_schema_version"] != wantVersion {
						t.Error("state lost the verified identity or its independent schema version")
					}
				} else if instance["identity"] != nil || instance["identity_schema_version"] != nil {
					t.Error("state invented an identity")
				}

				// A second read requires the verified metadata and then clears it.
				r.Refresh(wrapper)
				if r.RefreshError != nil || r.InstanceState.Attributes["name"] != "cleared" {
					t.Fatalf("read from verified state failed: %v", r.RefreshError)
				}
				cleared, err := terraformutils.PrintTfState([]terraformutils.Resource{r})
				if err != nil || bytes.Contains(cleared, []byte(`"private"`)) || bytes.Contains(cleared, []byte(`"identity`)) {
					t.Fatalf("state retained stale metadata: %v", err)
				}
			})
		}
	}
}

func newRefreshFixture(t testing.TB, version int, script *refreshScript) *providerwrapper.ProviderWrapper {
	t.Helper()
	return newRefreshPlugin(t.Context(), t, version, script)
}

// newRefreshPlugin ends the plugin with the context, as go-plugin does when
// its process exits.
func newRefreshPlugin(ctx context.Context, t testing.TB, version int, script *refreshScript) *providerwrapper.ProviderWrapper {
	t.Helper()
	server := grpc.NewServer()
	if version == 5 {
		tfplugin5.RegisterProviderServer(server, &refreshServer5{script: script})
	} else {
		tfplugin6.RegisterProviderServer(server, &refreshServer6{script: script})
	}
	conn := providerproto.ServeBufConn(t, server, bufconn.Listen(1<<16))
	factory := providerproto.VersionedPlugins[version][providerproto.ProviderPluginName].(plugin.GRPCPlugin)
	client, err := factory.GRPCClient(ctx, nil, conn)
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

func TestCanceledRefreshLeavesQueuedDiscoveryUntouched(t *testing.T) {
	script := &refreshScript{scenario: "direct"}
	owner := newRefreshFixture(t, 6, script)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	batch, finish := owner.ForRefresh(ctx)
	defer finish()
	regular := terraformutils.NewSimpleResource("discovery-id", "one", "example", "demo", nil)
	slow := terraformutils.NewSimpleResource("discovery-id", "two", "example", "demo", nil)
	slow.SlowQueryRequired = true
	got, err := terraformutils.RefreshResources([]*terraformutils.Resource{&regular}, batch,
		[][]*terraformutils.Resource{{&slow}}, &sync.Map{}, &atomic.Bool{})
	if !errors.Is(err, context.Canceled) || len(got) != 0 || regular.InstanceState == nil || slow.InstanceState == nil {
		t.Fatalf("canceled batch consumed the discovery queue: %v, %v", got, err)
	}
	if script.schemas.Load() != 0 || script.reads.Load() != 0 || script.imports.Load() != 0 {
		t.Fatal("started provider work after cancellation")
	}
}

// A crash of the plugin is not an interrupt. The report must name the resources
// that it leaves unread.
func TestPluginCrashFailsEachResource(t *testing.T) {
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	batch, finish := newRefreshPlugin(ctx, t, 6, &refreshScript{stop: stop}).ForRefresh(t.Context())
	defer finish()
	report := importreport.New()
	mapping := terraformutils.NewProvidersMapping(nil)
	service := &terraformutils.Service{Resources: []terraformutils.Resource{terraformutils.NewSimpleResource("crash", "one", "example", "demo", nil)}}
	mapping.AddService("examples", service)
	if err := terraformutils.RefreshResourcesByProvider(mapping, batch, report, "session"); err != nil {
		t.Fatalf("reported a crash as an interrupt: %v", err)
	}
	later := terraformutils.NewSimpleResource("shared", "two", "example", "demo", nil)
	if got, err := terraformutils.RefreshResources([]*terraformutils.Resource{&later}, batch, nil, &sync.Map{}, &atomic.Bool{}); err != nil || len(got) != 0 {
		t.Errorf("got %v and %v after the crash", got, err)
	}
	if len(report.Events) != 1 || report.Events[0].Status != importreport.StatusFailed || !strings.Contains(report.Events[0].Error, "plugin stopped") ||
		later.RefreshError == nil || !strings.Contains(later.RefreshError.Error(), "plugin stopped") {
		t.Errorf("report = %+v, later = %v", report.Events, later.RefreshError)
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
	scenario        string
	started         chan struct{}
	stop            func() // ends the plugin
	schemas         atomic.Int32
	reads           atomic.Int32
	imports         atomic.Int32
	importMsgpack   []byte
	readMsgpack     []byte
	identityMsgpack []byte
	dynamicState    []byte // selects the schema with dynamic attributes
}

// The types of the attributes that dynamicTestState sets.
var dynamicTestAttributes = map[string]string{
	"any": `"dynamic"`, "size": `"dynamic"`, "unset": `"dynamic"`, "cleared": `"dynamic"`, "body": `"dynamic"`,
	"items": `["list","dynamic"]`, "groups": `["set","dynamic"]`, "labels": `["map","dynamic"]`,
	"nested": `["object",{"flags":"dynamic","tag":"string"}]`,
}

func (s *refreshScript) read(ctx context.Context, state, private, identity []byte) (jsonState, msgpackState []byte, err error) {
	s.reads.Add(1)
	if s.dynamicState != nil {
		return nil, s.dynamicState, nil
	}
	if s.scenario == "no ID in schema" {
		return []byte(`{"name":"verified"}`), nil, nil
	}
	v, err := msgpack.Unmarshal(state, cty.Object(map[string]cty.Type{"id": cty.String, "name": cty.String}))
	if err != nil {
		return nil, nil, err
	}
	id := v.GetAttr("id").AsString()
	if s.scenario == "identity" && id != "discovery-id" {
		want := "lookup-only"
		if id == "provider-id" {
			want = "verified-key"
		}
		ident, err := msgpack.Unmarshal(identity, cty.Object(map[string]cty.Type{"key": cty.String, "region": cty.String}))
		if err != nil || !ident.GetAttr("key").RawEquals(cty.StringVal(want)) {
			return nil, nil, errors.New("missing current identity")
		}
	}
	switch id {
	case "provider-id":
		if string(private) != finalPrivate {
			return nil, nil, errors.New("missing verified private data")
		}
		return []byte(`{"id":"provider-id","name":"cleared"}`), nil, nil
	case "shared":
		return []byte(`{"id":"shared","name":"verified"}`), nil, nil
	case "owner":
		return []byte(`{"id":"owner","name":"verified"}`), nil, nil
	case "crash":
		s.stop()
		<-ctx.Done()
		return nil, nil, ctx.Err()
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
		case "missing name":
			return []byte(`{"id":"provider-id","name":null}`), nil, nil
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
		case "deleted", "import first deleted":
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
	if s.script.dynamicState != nil {
		block := &tfplugin5.Schema_Block{Attributes: []*tfplugin5.Schema_Attribute{{Name: "id", Type: []byte(`"string"`), Computed: true}}}
		for name, typ := range dynamicTestAttributes {
			block.Attributes = append(block.Attributes, &tfplugin5.Schema_Attribute{Name: name, Type: []byte(typ), Optional: true})
		}
		block.BlockTypes = []*tfplugin5.Schema_NestedBlock{{TypeName: "rule", Nesting: tfplugin5.Schema_NestedBlock_LIST, Block: &tfplugin5.Schema_Block{
			Attributes: []*tfplugin5.Schema_Attribute{{Name: "match", Type: []byte(`"dynamic"`), Optional: true}, {Name: "key", Type: []byte(`"string"`), Optional: true, Sensitive: true}},
		}}}
		return &tfplugin5.GetProviderSchema_Response{ResourceSchemas: map[string]*tfplugin5.Schema{"example": {Block: block}}}, nil
	}
	schema := &tfplugin5.Schema{Version: 3, Block: &tfplugin5.Schema_Block{Attributes: []*tfplugin5.Schema_Attribute{
		{Name: "id", Type: []byte(`"string"`), Computed: true},
		{Name: "name", Type: []byte(`"string"`), Required: true},
	}}}
	if s.script.scenario == "no ID in schema" {
		schema.Block.Attributes = schema.Block.Attributes[1:]
	}
	return &tfplugin5.GetProviderSchema_Response{ResourceSchemas: map[string]*tfplugin5.Schema{"example": schema, "other": schema}}, nil
}

func (*refreshServer5) GetResourceIdentitySchemas(context.Context, *tfplugin5.GetResourceIdentitySchemas_Request) (*tfplugin5.GetResourceIdentitySchemas_Response, error) {
	return &tfplugin5.GetResourceIdentitySchemas_Response{IdentitySchemas: map[string]*tfplugin5.ResourceIdentitySchema{
		"example": {Version: 0, IdentityAttributes: []*tfplugin5.ResourceIdentitySchema_IdentityAttribute{
			{Name: "key", Type: []byte(`"string"`)}, {Name: "region", Type: []byte(`"string"`)},
		}},
	}}, nil
}

func (s *refreshServer5) ReadResource(ctx context.Context, req *tfplugin5.ReadResource_Request) (*tfplugin5.ReadResource_Response, error) {
	state, mp, err := s.script.read(ctx, req.CurrentState.Msgpack, req.Private, req.CurrentIdentity.GetIdentityData().GetMsgpack())
	resp := &tfplugin5.ReadResource_Response{NewState: &tfplugin5.DynamicValue{Json: state, Msgpack: mp}}
	private, identity, identityMP := s.script.metadata(req.Private)
	resp.Private = private
	if s.script.scenario == "empty read envelope" && len(req.Private) > 0 {
		resp.NewIdentity = &tfplugin5.ResourceIdentityData{}
	} else if identity != nil || identityMP != nil {
		resp.NewIdentity = &tfplugin5.ResourceIdentityData{IdentityData: &tfplugin5.DynamicValue{Json: identity, Msgpack: identityMP}}
	}
	return resp, err
}

func (s *refreshScript) metadata(prior []byte) (private, identityJSON, identityMP []byte) {
	if string(prior) == finalPrivate {
		return nil, nil, nil
	}
	if len(prior) == 0 && s.scenario != "direct" {
		return []byte("discarded"), nil, nil
	}
	if s.scenario == "empty read payload" {
		return nil, []byte{}, nil
	}
	if s.scenario == "bad identity" {
		return nil, []byte(`{"key":{"opaque":"malformed"}}`), nil
	}
	return []byte(finalPrivate), nil, s.identityMsgpack
}

func (s *refreshServer5) ImportResourceState(_ context.Context, req *tfplugin5.ImportResourceState_Request) (*tfplugin5.ImportResourceState_Response, error) {
	typ, state, count, err := s.script.imported(req.Id)
	resp := &tfplugin5.ImportResourceState_Response{}
	for range count {
		resp.ImportedResources = append(resp.ImportedResources, &tfplugin5.ImportResourceState_ImportedResource{
			TypeName: typ, State: &tfplugin5.DynamicValue{Json: state, Msgpack: s.script.importMsgpack}, Private: []byte("opaque-import\x00"),
		})
		switch s.script.scenario {
		case "identity":
			resp.ImportedResources[0].Identity = &tfplugin5.ResourceIdentityData{IdentityData: &tfplugin5.DynamicValue{Json: []byte(seedIdentity)}}
		case "empty import envelope":
			resp.ImportedResources[0].Identity = &tfplugin5.ResourceIdentityData{}
		case "empty import payload":
			resp.ImportedResources[0].Identity = &tfplugin5.ResourceIdentityData{IdentityData: &tfplugin5.DynamicValue{}}
		}
	}
	return resp, err
}

type refreshServer6 struct {
	tfplugin6.UnimplementedProviderServer
	script *refreshScript
}

func (s *refreshServer6) GetProviderSchema(context.Context, *tfplugin6.GetProviderSchema_Request) (*tfplugin6.GetProviderSchema_Response, error) {
	s.script.schemas.Add(1)
	if s.script.dynamicState != nil {
		block := &tfplugin6.Schema_Block{Attributes: []*tfplugin6.Schema_Attribute{{Name: "id", Type: []byte(`"string"`), Computed: true}}}
		for name, typ := range dynamicTestAttributes {
			block.Attributes = append(block.Attributes, &tfplugin6.Schema_Attribute{Name: name, Type: []byte(typ), Optional: true})
		}
		block.BlockTypes = []*tfplugin6.Schema_NestedBlock{{TypeName: "rule", Nesting: tfplugin6.Schema_NestedBlock_LIST, Block: &tfplugin6.Schema_Block{
			Attributes: []*tfplugin6.Schema_Attribute{{Name: "match", Type: []byte(`"dynamic"`), Optional: true}, {Name: "key", Type: []byte(`"string"`), Optional: true, Sensitive: true}},
		}}}
		return &tfplugin6.GetProviderSchema_Response{ResourceSchemas: map[string]*tfplugin6.Schema{"example": {Block: block}}}, nil
	}
	schema := &tfplugin6.Schema{Version: 3, Block: &tfplugin6.Schema_Block{Attributes: []*tfplugin6.Schema_Attribute{
		{Name: "id", Type: []byte(`"string"`), Computed: true},
		{Name: "name", Type: []byte(`"string"`), Required: true},
	}}}
	if s.script.scenario == "no ID in schema" {
		schema.Block.Attributes = schema.Block.Attributes[1:]
	}
	return &tfplugin6.GetProviderSchema_Response{ResourceSchemas: map[string]*tfplugin6.Schema{"example": schema, "other": schema}}, nil
}

func (*refreshServer6) GetResourceIdentitySchemas(context.Context, *tfplugin6.GetResourceIdentitySchemas_Request) (*tfplugin6.GetResourceIdentitySchemas_Response, error) {
	return &tfplugin6.GetResourceIdentitySchemas_Response{IdentitySchemas: map[string]*tfplugin6.ResourceIdentitySchema{
		"example": {Version: 7, IdentityAttributes: []*tfplugin6.ResourceIdentitySchema_IdentityAttribute{
			{Name: "key", Type: []byte(`"string"`)}, {Name: "region", Type: []byte(`"string"`)},
		}},
	}}, nil
}

func (s *refreshServer6) ReadResource(ctx context.Context, req *tfplugin6.ReadResource_Request) (*tfplugin6.ReadResource_Response, error) {
	state, mp, err := s.script.read(ctx, req.CurrentState.Msgpack, req.Private, req.CurrentIdentity.GetIdentityData().GetMsgpack())
	resp := &tfplugin6.ReadResource_Response{NewState: &tfplugin6.DynamicValue{Json: state, Msgpack: mp}}
	private, identity, identityMP := s.script.metadata(req.Private)
	resp.Private = private
	if s.script.scenario == "empty read envelope" && len(req.Private) > 0 {
		resp.NewIdentity = &tfplugin6.ResourceIdentityData{}
	} else if identity != nil || identityMP != nil {
		resp.NewIdentity = &tfplugin6.ResourceIdentityData{IdentityData: &tfplugin6.DynamicValue{Json: identity, Msgpack: identityMP}}
	}
	return resp, err
}

func (s *refreshServer6) ImportResourceState(_ context.Context, req *tfplugin6.ImportResourceState_Request) (*tfplugin6.ImportResourceState_Response, error) {
	typ, state, count, err := s.script.imported(req.Id)
	resp := &tfplugin6.ImportResourceState_Response{}
	for range count {
		resp.ImportedResources = append(resp.ImportedResources, &tfplugin6.ImportResourceState_ImportedResource{
			TypeName: typ, State: &tfplugin6.DynamicValue{Json: state, Msgpack: s.script.importMsgpack}, Private: []byte("opaque-import\x00"),
		})
		switch s.script.scenario {
		case "identity":
			resp.ImportedResources[0].Identity = &tfplugin6.ResourceIdentityData{IdentityData: &tfplugin6.DynamicValue{Json: []byte(seedIdentity)}}
		case "empty import envelope":
			resp.ImportedResources[0].Identity = &tfplugin6.ResourceIdentityData{}
		case "empty import payload":
			resp.ImportedResources[0].Identity = &tfplugin6.ResourceIdentityData{IdentityData: &tfplugin6.DynamicValue{}}
		}
	}
	return resp, err
}
