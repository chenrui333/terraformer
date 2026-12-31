package providerwrapper

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/chenrui333/terraformer/terraformutils/tfcompat"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat/configschema"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat/providerproto"
	"github.com/chenrui333/terraformer/terraformutils/typedjson"
	"github.com/zclconf/go-cty/cty"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"
	"google.golang.org/protobuf/types/known/emptypb"
)

func TestShutdownRPCIsBounded(t *testing.T) {
	listener := bufconn.Listen(1 << 16)
	server := grpc.NewServer(grpc.UnknownServiceHandler(func(_ any, stream grpc.ServerStream) error {
		if _, ok := stream.Context().Deadline(); !ok {
			return errors.New("unbounded plugin shutdown")
		}
		return stream.SendMsg(&emptypb.Empty{})
	}))
	t.Cleanup(server.Stop)
	go func() { _ = server.Serve(listener) }()
	conn, err := grpc.NewClient("passthrough:///plugin",
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithDefaultServiceConfig(pluginServiceConfig),
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
			return listener.DialContext(ctx)
		}),
	)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if err := conn.Invoke(t.Context(), "/plugin.GRPCController/Shutdown", &emptypb.Empty{}, &emptypb.Empty{}); err != nil {
		t.Fatal(err)
	}
}

func TestPluginCommandEnvironmentIsolation(t *testing.T) {
	const key = "TERRAFORMER_TEST_ENDPOINT"
	t.Setenv(key, "original")
	t.Setenv("TERRAFORMER_TEST_INHERITED", "present")
	cmd := &exec.Cmd{}
	setPluginEnvironment(cmd, []string{key + "=child"})
	var endpoint, inherited string
	for _, entry := range cmd.Environ() {
		switch {
		case strings.HasPrefix(entry, key+"="):
			if endpoint != "" {
				t.Fatal("ambiguous child endpoint")
			}
			endpoint = entry
		case entry == "TERRAFORMER_TEST_INHERITED=present":
			inherited = entry
		}
	}
	if endpoint != key+"=child" || inherited == "" || os.Getenv(key) != "original" {
		t.Fatal("plugin environment override was lost or leaked to the host")
	}
}

func TestRestartPreservesCurrentProviderOnInitError(t *testing.T) {
	currentProvider := &providerproto.GRPCProvider{}
	currentSchema := &providerproto.GetProviderSchemaResponse{}
	provider := &ProviderWrapper{
		Provider:     currentProvider,
		providerName: "missing-provider-for-restart-test",
		config:       cty.EmptyObjectVal,
		schema:       currentSchema,
	}

	if err := provider.Restart(); err == nil {
		t.Fatal("Restart() error = nil, want provider initialization error")
	}
	if provider.Provider != currentProvider {
		t.Fatal("Restart() replaced the current provider after initialization failed")
	}
	if provider.schema != currentSchema {
		t.Fatal("Restart() replaced the current schema after initialization failed")
	}
}

func TestRefreshRequiresResourceSchema(t *testing.T) {
	for _, tc := range []struct {
		name   string
		schema providerproto.GetProviderSchemaResponse
		want   string
	}{
		{"missing type", providerproto.GetProviderSchemaResponse{}, "example"},
		{"missing block", providerproto.GetProviderSchemaResponse{
			ResourceTypes: map[string]configschema.Schema{"example": {}},
		}, "example"},
		{"schema error", providerproto.GetProviderSchemaResponse{
			Diagnostics: providerproto.Diagnostics{{Severity: providerproto.DiagnosticError, Summary: "schema failed"}},
		}, "provider schema failed (api; provider details withheld)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := ProviderWrapper{schema: &tc.schema}
			if _, err := p.GetReadOnlyAttributes(map[string]struct{}{"example": {}}); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("read-only schema error = %v, want %q", err, tc.want)
			}
			got, err := p.Refresh(&tfcompat.InstanceInfo{Type: "example"}, &tfcompat.InstanceState{ID: "id"})
			if got != nil || err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Refresh() = %v, %v, want no state and %q", got, err, tc.want)
			}
		})
	}
}

func TestConfigureRejectsSchemaDiagnostics(t *testing.T) {
	wrapper := &ProviderWrapper{
		schema: &providerproto.GetProviderSchemaResponse{
			Provider:    configschema.Schema{Block: configschema.EmptyBlock()},
			Diagnostics: providerproto.Diagnostics{{Severity: providerproto.DiagnosticError, Summary: "schema failed"}},
		},
		config: cty.StringVal("not an object"),
	}
	if err := wrapper.configureProvider(); err == nil || !strings.Contains(err.Error(), "provider schema failed") || !strings.Contains(err.Error(), "withheld") {
		t.Fatalf("configuration masked schema error: %v", err)
	}
}

func TestCancelBeforeRetryWithoutDelay(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	p := ProviderWrapper{retryCount: 3, ctx: ctx}
	calls := 0
	_, err := p.readPriorState("example", "trying import fallback", func() providerproto.ReadResourceResponse {
		calls++
		cancel()
		return providerproto.ReadResourceResponse{Diagnostics: providerproto.Diagnostics{{
			Severity: providerproto.DiagnosticError, Summary: "transient",
		}}}
	})
	if !errors.Is(err, context.Canceled) || calls != 1 {
		t.Fatalf("canceled retry: %d calls, err=%v", calls, err)
	}
}

func TestCancelDuringProviderBackoff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		start := time.Now()
		p := ProviderWrapper{retryCount: 4, retrySleepMs: 1000, ctx: ctx}
		calls := 0
		time.AfterFunc(50*time.Millisecond, cancel)
		_, err := p.readPriorState("example", "trying import fallback", func() providerproto.ReadResourceResponse {
			calls++
			return providerproto.ReadResourceResponse{Diagnostics: providerproto.Diagnostics{{
				Severity: providerproto.DiagnosticError, Summary: "throttled",
			}}}
		})
		if !errors.Is(err, context.Canceled) || calls != 1 || time.Since(start) != 50*time.Millisecond {
			t.Fatalf("canceled retry: %d calls, elapsed=%s, err=%v", calls, time.Since(start), err)
		}
	})
}

func TestImportPriorStateDefaultsOnlyDesignatedNullBoolean(t *testing.T) {
	unset := cty.NullVal(cty.Bool)
	for _, tc := range []struct {
		name        string
		key, seed   string
		prior, want cty.Value
	}{
		{"default missing preference", "preference", "false", unset, cty.False},
		{"provider returned true", "preference", "false", cty.True, cty.True},
		{"no opt-in", "", "false", unset, unset},
		{"never restore true", "preference", "true", unset, unset},
		{"no discovery value", "preference", "", unset, unset},
		{"different schema", "removed", "false", unset, unset},
		{"not a boolean", "preference", "false", cty.NullVal(cty.String), cty.NullVal(cty.String)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			discovery := &tfcompat.InstanceState{
				Attributes: map[string]string{"name": "stale", "other": "false", "preference": tc.seed, "removed": "false"},
				Meta:       map[string]any{MetaKeyImportDefaultFalse: tc.key},
			}
			imported := cty.ObjectVal(map[string]cty.Value{
				"name": cty.StringVal("current"), "other": unset, "preference": tc.prior,
			})
			want := cty.ObjectVal(map[string]cty.Value{
				"name": cty.StringVal("current"), "other": unset, "preference": tc.want,
			})
			if got := importPriorState(imported, discovery); !got.RawEquals(want) {
				t.Fatalf("prior state = %#v, want %#v", got, want)
			}
		})
	}
}

func TestReadResourceRetries(t *testing.T) {
	for _, tc := range []struct {
		name     string
		attempts int
		results  []string // Empty denotes a successful read.
	}{
		{"negative", -1, []string{"failed"}},
		{"zero", 0, []string{"failed"}},
		{"exhausted", 3, []string{"first", "second", "last"}},
		{"recovered", 3, []string{"throttled", ""}},
		{"expired credentials", 5, []string{"throttled", "ExpiredToken"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				start := time.Now()
				calls := 0
				p := ProviderWrapper{retryCount: tc.attempts, retrySleepMs: 1000}
				resp, err := p.readPriorState("example", "trying import fallback", func() providerproto.ReadResourceResponse {
					if calls >= len(tc.results) {
						t.Fatal("unexpected extra read")
					}
					result := tc.results[calls]
					calls++
					if result == "" {
						return providerproto.ReadResourceResponse{NewState: cty.EmptyObjectVal, Private: []byte("verified")}
					}
					return providerproto.ReadResourceResponse{
						Private:     []byte("unverified"),
						Diagnostics: providerproto.Diagnostics{{Severity: providerproto.DiagnosticError, Summary: result}},
					}
				})
				if calls != len(tc.results) || time.Since(start) != time.Duration(calls-1)*time.Second {
					t.Fatalf("got %d reads over %s, want %d reads with sleeps only between them", calls, time.Since(start), len(tc.results))
				}
				want := tc.results[len(tc.results)-1]
				if want == "" {
					if err != nil || !resp.NewState.RawEquals(cty.EmptyObjectVal) || string(resp.Private) != "verified" {
						t.Fatalf("readPriorState() error = %v, want recovered state and private data", err)
					}
				} else if err == nil || err.Error() != want || resp.NewState != cty.NilVal || resp.Private != nil {
					t.Fatalf("readPriorState() error = %v, want no state and %q", err, want)
				}
			})
		})
	}
}

func TestRefreshVerboseDiagnostics(t *testing.T) {
	for _, verbose := range []bool{false, true} {
		var diagnostics strings.Builder
		previous := log.Writer()
		log.SetOutput(&diagnostics)
		p := ProviderWrapper{verbose: verbose, retryCount: 2}
		_, err := p.readPriorState("example", "trying import fallback", func() providerproto.ReadResourceResponse {
			return providerproto.ReadResourceResponse{Diagnostics: providerproto.Diagnostics{{
				Severity: providerproto.DiagnosticError, Summary: "Throttling: sensitive-id", Detail: "sensitive-detail",
			}}}
		})
		log.SetOutput(previous)
		if err == nil || !strings.Contains(err.Error(), "sensitive-detail") {
			t.Fatal("expected the caller to receive the original diagnostic")
		}
		got := diagnostics.String()
		if !verbose {
			if got != "" {
				t.Fatalf("unexpected non-verbose output: %q", got)
			}
			continue
		}
		if strings.Contains(got, "sensitive") || strings.Count(got, "retrying") != 1 ||
			!strings.Contains(got, "example") || !strings.Contains(got, "attempt 1/2") ||
			!strings.Contains(got, "rate_limit") || strings.Count(got, "import fallback") != 1 {
			t.Fatalf("expected one redacted retry followed by the fallback, got %q", got)
		}
	}
}

func TestReadOnlyAttributePaths(t *testing.T) {
	fields := map[string]*configschema.Attribute{
		"status": {Type: cty.String, Computed: true},
		"name":   {Type: cty.String, Required: true},
	}
	block := &configschema.Block{
		Attributes: map[string]*configschema.Attribute{
			"history": {Type: cty.List(cty.String), Computed: true},
			"items": {Optional: true, NestedType: &configschema.Object{
				Nesting: configschema.NestingMap, Attributes: map[string]*configschema.Attribute{
					"status": fields["status"],
					"config": {Optional: true, Type: cty.Map(cty.String)},
				},
			}},
			"rules": {Optional: true, NestedType: &configschema.Object{
				Nesting: configschema.NestingSet, Attributes: map[string]*configschema.Attribute{
					"details": {Required: true, NestedType: &configschema.Object{Nesting: configschema.NestingSingle, Attributes: fields}},
				},
			}},
		},
		BlockTypes: map[string]*configschema.NestedBlock{
			"owner": {Nesting: configschema.NestingSingle, Block: configschema.Block{Attributes: fields}},
			"logs": {Nesting: configschema.NestingList, Block: configschema.Block{Attributes: map[string]*configschema.Attribute{
				"status": fields["status"],
			}}},
			"outer": {Nesting: configschema.NestingList, Block: configschema.Block{
				BlockTypes: map[string]*configschema.NestedBlock{
					"child": {Nesting: configschema.NestingSet, Block: configschema.Block{Attributes: fields}},
					"other": {Nesting: configschema.NestingList, Block: configschema.Block{
						Attributes: map[string]*configschema.Attribute{"status": {Type: cty.String, Optional: true, Computed: true}},
					}},
				},
			}},
		},
	}
	p := ProviderWrapper{schema: &providerproto.GetProviderSchemaResponse{
		ResourceTypes: map[string]configschema.Schema{"example": {Block: block}},
	}}
	keys, err := p.GetReadOnlyAttributes(map[string]struct{}{"example": {}})
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"history", "rules.4.details.status", "owner.status", "logs", "outer.0.child.42.status"} {
		if !isAttributeIgnored(path, keys["example"]) {
			t.Errorf("computed path %s escaped filtering", path)
		}
	}
	for _, path := range []string{"logs_enabled", "rules.4.details.name", "owner.name", "outer.0.other.1.status", "items.foo.config.status", "items.foo.bar.config.status"} {
		if isAttributeIgnored(path, keys["example"]) {
			t.Errorf("writable path %s was filtered", path)
		}
	}
}

func TestReadOnlyMapBlockInsideSet(t *testing.T) {
	block := &configschema.Block{BlockTypes: map[string]*configschema.NestedBlock{
		"groups": {Nesting: configschema.NestingSet, Block: configschema.Block{BlockTypes: map[string]*configschema.NestedBlock{
			"members": {Nesting: configschema.NestingMap, Block: configschema.Block{
				Attributes: map[string]*configschema.Attribute{
					"status": {Computed: true, Type: cty.String},
					"config": {Optional: true, Computed: true, Type: cty.Map(cty.String)},
				},
			}},
		}}},
	}}
	member := map[string]any{"status": "computed", "config": map[string]any{"status": "keep"}}
	group := map[string]any{"members": map[string]any{"a.b": member}}
	ReadOnlyMapFilter(block).Apply(map[string]any{"groups": []any{group}})
	config, _ := member["config"].(map[string]any)
	if _, ok := member["status"]; ok || config["status"] != "keep" {
		t.Fatalf("incorrect map block filtering: %v", member)
	}
}

func TestIgnoredAttributes(t *testing.T) {
	attributes := map[string]*configschema.Attribute{
		"computed_attribute": {
			Type:     cty.Number,
			Computed: true,
		},
		"required_attribute": {
			Type:     cty.String,
			Required: true,
		},
	}

	testCases := map[string]struct {
		block                map[string]*configschema.NestedBlock
		ignoredAttributes    []string
		notIgnoredAttributes []string
	}{
		"nesting_set": {map[string]*configschema.NestedBlock{
			"attribute_one": {
				Block: configschema.Block{
					Attributes: attributes,
				},
				Nesting: configschema.NestingSet,
			},
		}, []string{"attribute_one.42.computed_attribute"},
			[]string{"attribute_one.42.required_attribute"}},
		"nesting_list": {map[string]*configschema.NestedBlock{
			"attribute_one": {
				Block: configschema.Block{
					Attributes: map[string]*configschema.Attribute{},
					BlockTypes: map[string]*configschema.NestedBlock{
						"attribute_two_nested": {
							Nesting: configschema.NestingList,
							Block: configschema.Block{
								Attributes: attributes,
							},
						},
					},
				},
				Nesting: configschema.NestingList,
			},
		}, []string{"attribute_one.0.attribute_two_nested.1.computed_attribute"},
			[]string{"attribute_one.0.attribute_two_nested.1.required_attribute"}},
	}

	for key, tc := range testCases {
		t.Run(key, func(t *testing.T) {
			readOnlyAttributes := readOnlyPaths(nil, "", nil, tc.block)
			for _, attr := range tc.ignoredAttributes {
				if ignored := isAttributeIgnored(attr, readOnlyAttributes); !ignored {
					t.Errorf("attribute \"%s\" was not ignored. Pattern list: %s", attr, readOnlyAttributes)
				}
			}

			for _, attr := range tc.notIgnoredAttributes {
				if ignored := isAttributeIgnored(attr, readOnlyAttributes); ignored {
					t.Errorf("attribute \"%s\" was ignored. Pattern list: %s", attr, readOnlyAttributes)
				}
			}
		})
	}
}

func TestPopulateKubernetesManifestFromObject(t *testing.T) {
	state := &tfcompat.InstanceState{
		Attributes: map[string]string{
			"id": "apiVersion=example.com/v1,kind=Widget,name=sample",
		},
		TypedAttributes: json.RawMessage(`{
			"id": "apiVersion=example.com/v1,kind=Widget,name=sample",
			"manifest": {"value": null, "type": ["object", {}]},
			"wait_for": null,
			"wait": null,
			"object": {"type": "dynamic", "value": {
				"apiVersion": "example.com/v1",
				"kind": "Widget",
				"metadata": {
					"name": "sample",
					"namespace": "default",
					"resourceVersion": "123",
					"uid": "uid-123",
					"managedFields": [
						{
							"manager": "controller"
						}
					]
				},
				"status": {
					"phase": "Ready"
				}
			}}
		}`),
	}

	populateKubernetesManifestFromObject(kubernetesManifestResourceType, manifestBlock, state)

	attributes := manifestValues(t, state)
	manifest, ok := attributes["manifest"].(map[string]interface{})
	if !ok {
		t.Fatalf("manifest type = %T, want map[string]interface{}", attributes["manifest"])
	}
	if manifest["apiVersion"] != "example.com/v1" {
		t.Fatalf("manifest.apiVersion = %v, want %q", manifest["apiVersion"], "example.com/v1")
	}
	if manifest["kind"] != "Widget" {
		t.Fatalf("manifest.kind = %v, want %q", manifest["kind"], "Widget")
	}
	metadata := manifest["metadata"].(map[string]interface{})
	if metadata["name"] != "sample" {
		t.Fatalf("manifest.metadata.name = %v, want %q", metadata["name"], "sample")
	}
	for _, key := range []string{"resourceVersion", "uid", "managedFields"} {
		if _, ok := metadata[key]; ok {
			t.Fatalf("manifest.metadata.%s was not stripped", key)
		}
	}
	if _, ok := manifest["status"]; ok {
		t.Fatal("manifest.status was not stripped")
	}
	object, ok := attributes["object"].(map[string]interface{})
	if !ok {
		t.Fatalf("object type = %T, want map[string]interface{}", attributes["object"])
	}
	if object["kind"] != "Widget" {
		t.Fatalf("object.kind = %v, want %q", object["kind"], "Widget")
	}
	objectMetadata := object["metadata"].(map[string]interface{})
	if objectMetadata["uid"] != "uid-123" {
		t.Fatalf("object.metadata.uid = %v, want %q", objectMetadata["uid"], "uid-123")
	}
	if _, ok := object["status"]; !ok {
		t.Fatal("object.status was not preserved")
	}
	if wait, ok := attributes["wait"].([]any); !ok || len(wait) != 0 || attributes["wait_for"] != nil {
		t.Fatalf("wait = %v, wait_for = %v, want an empty block list and a null attribute", attributes["wait"], attributes["wait_for"])
	}
	if !state.HasCurrentTypedAttributes() {
		t.Fatal("typed attributes were not marked current after manifest population")
	}
}

func TestPopulateKubernetesManifestFromObjectPreservesExistingManifest(t *testing.T) {
	state := &tfcompat.InstanceState{
		Attributes: map[string]string{
			"id": "apiVersion=example.com/v1,kind=Widget,name=sample",
		},
		TypedAttributes: json.RawMessage(`{
			"manifest": {"type": "dynamic", "value": {
				"apiVersion": "example.com/v1",
				"kind": "Widget",
				"metadata": {
					"name": "configured"
				}
			}},
			"object": {"type": "dynamic", "value": {
				"apiVersion": "example.com/v1",
				"kind": "Widget",
				"metadata": {
					"name": "sample"
				}
			}}
		}`),
	}

	populateKubernetesManifestFromObject(kubernetesManifestResourceType, manifestBlock, state)

	attributes := manifestValues(t, state)
	manifest := attributes["manifest"].(map[string]interface{})
	metadata := manifest["metadata"].(map[string]interface{})
	if metadata["name"] != "configured" {
		t.Fatalf("manifest.metadata.name = %v, want %q", metadata["name"], "configured")
	}
	object, ok := attributes["object"].(map[string]interface{})
	if !ok {
		t.Fatalf("object type = %T, want map[string]interface{}", attributes["object"])
	}
	if object["kind"] != "Widget" {
		t.Fatalf("object.kind = %v, want %q", object["kind"], "Widget")
	}
}

func TestPopulateKubernetesManifestFromObjectPreservesJSONNumbers(t *testing.T) {
	state := &tfcompat.InstanceState{
		TypedAttributes: json.RawMessage("{\"manifest\":null,\"object\":{\"value\":{\"apiVersion\":\"example.com/v1\",\"kind\":\"Widget\",\"metadata\":{\"name\":\"sample\"},\"spec\":{\"bigInteger\":9007199254740993,\"preciseDecimal\":0.1234567890123456789}}}}"),
	}

	populateKubernetesManifestFromObject(kubernetesManifestResourceType, manifestBlock, state)

	attributes := manifestValues(t, state)
	manifest := attributes["manifest"].(map[string]interface{})
	manifestSpec := manifest["spec"].(map[string]interface{})
	assertJSONNumber(t, manifestSpec["bigInteger"], "9007199254740993")
	assertJSONNumber(t, manifestSpec["preciseDecimal"], "0.1234567890123456789")

	object := attributes["object"].(map[string]interface{})
	objectSpec := object["spec"].(map[string]interface{})
	assertJSONNumber(t, objectSpec["bigInteger"], "9007199254740993")
	assertJSONNumber(t, objectSpec["preciseDecimal"], "0.1234567890123456789")
}

func TestPreserveKubernetesManifestID(t *testing.T) {
	previous := &tfcompat.InstanceState{ID: "apiVersion=example.com/v1,kind=Widget,name=sample"}
	next := &tfcompat.InstanceState{}

	preserveKubernetesManifestID(kubernetesManifestResourceType, next, previous)
	if next.ID != previous.ID {
		t.Fatalf("manifest ID = %q, want %q", next.ID, previous.ID)
	}

	next.ID = "provider-id"
	preserveKubernetesManifestID(kubernetesManifestResourceType, next, previous)
	if next.ID != "provider-id" {
		t.Fatalf("manifest ID = %q, want existing provider ID", next.ID)
	}

	nonManifest := &tfcompat.InstanceState{}
	preserveKubernetesManifestID("kubernetes_service_v1", nonManifest, previous)
	if nonManifest.ID != "" {
		t.Fatalf("non-manifest ID = %q, want empty", nonManifest.ID)
	}
}

func TestPreservePriorStateID(t *testing.T) {
	previous := &tfcompat.InstanceState{
		ID: "arn:aws:logs:us-east-1:123456789012:anomaly-detector:detector-1",
		Meta: map[string]interface{}{
			tfcompat.MetaKeyPreserveIDAfterRefresh: true,
		},
	}
	next := &tfcompat.InstanceState{}
	block := &configschema.Block{Attributes: map[string]*configschema.Attribute{"id": {Type: cty.String, Computed: true}}}

	preservePriorStateID(next, previous, block)
	if next.ID != previous.ID {
		t.Fatalf("preserved ID = %q, want %q", next.ID, previous.ID)
	}

	next.ID = "provider-id"
	preservePriorStateID(next, previous, block)
	if next.ID != "provider-id" {
		t.Fatalf("existing ID = %q, want provider-id", next.ID)
	}

	withoutOptIn := &tfcompat.InstanceState{ID: "import-id"}
	next = &tfcompat.InstanceState{}
	preservePriorStateID(next, withoutOptIn, block)
	if next.ID != "" {
		t.Fatalf("unmarked ID = %q, want empty", next.ID)
	}
}

func assertJSONNumber(t *testing.T, value interface{}, want string) {
	t.Helper()
	number, ok := value.(json.Number)
	if !ok {
		t.Fatalf("number type = %T, want json.Number", value)
	}
	if number.String() != want {
		t.Fatalf("number = %s, want %s", number.String(), want)
	}
}

func TestGetProviderFileNameUsesTerraform1DataDirCache(t *testing.T) {
	homeDir := t.TempDir()
	dataDir := filepath.Join(t.TempDir(), ".terraform")
	t.Setenv("HOME", homeDir)
	t.Setenv("TF_DATA_DIR", dataDir)

	want := writeProviderBinary(t,
		filepath.Join(dataDir, "providers", "registry.terraform.io", "hashicorp", "aws", "1.0.0", runtime.GOOS+"_"+runtime.GOARCH),
		"terraform-provider-aws_v1.0.0",
	)

	got, err := getProviderFileName("aws")
	if err != nil {
		t.Fatalf("getProviderFileName returned error: %s", err)
	}
	if got != want {
		t.Fatalf("getProviderFileName = %q, want %q", got, want)
	}
}

func TestGetProviderFileNameUsesTerraform1HomePluginMirror(t *testing.T) {
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)
	t.Setenv("TF_DATA_DIR", filepath.Join(t.TempDir(), ".terraform"))

	want := writeProviderBinary(t,
		filepath.Join(homeDir, ".terraform.d", "plugins", "registry.terraform.io", "hashicorp", "aws", "1.0.0", runtime.GOOS+"_"+runtime.GOARCH),
		"terraform-provider-aws_v1.0.0",
	)

	got, err := getProviderFileName("aws")
	if err != nil {
		t.Fatalf("getProviderFileName returned error: %s", err)
	}
	if got != want {
		t.Fatalf("getProviderFileName = %q, want %q", got, want)
	}
}

func TestGetProviderFileNameIgnoresLegacyPluginDirectory(t *testing.T) {
	dataDir := filepath.Join(t.TempDir(), ".terraform")
	t.Setenv("HOME", t.TempDir())
	t.Setenv("TF_DATA_DIR", dataDir)

	writeProviderBinary(t,
		filepath.Join(dataDir, "plugins", runtime.GOOS+"_"+runtime.GOARCH),
		"terraform-provider-aws_v1.0.0",
	)

	got, _ := getProviderFileName("aws")
	if got != "" {
		t.Fatalf("getProviderFileName found legacy pre-1.9 plugin path %q", got)
	}
}

func TestGetProviderFileNameReturnsAllRegistryDirErrors(t *testing.T) {
	homeDir := t.TempDir()
	dataDir := filepath.Join(t.TempDir(), ".terraform")
	t.Setenv("HOME", homeDir)
	t.Setenv("TF_DATA_DIR", dataDir)

	_, err := getProviderFileName("aws")
	if err == nil {
		t.Fatal("getProviderFileName returned nil error")
	}

	wantParts := []string{
		filepath.Join(dataDir, "providers", "registry.terraform.io"),
		filepath.Join(homeDir, ".terraform.d", "plugins", "registry.terraform.io"),
	}
	for _, want := range wantParts {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error %q does not include registry dir %q", err, want)
		}
	}
}

func TestGetProviderFileNameReturnsErrorWhenProviderMissing(t *testing.T) {
	homeDir := t.TempDir()
	dataDir := filepath.Join(t.TempDir(), ".terraform")
	t.Setenv("HOME", homeDir)
	t.Setenv("TF_DATA_DIR", dataDir)

	registryDirs := []string{
		filepath.Join(dataDir, "providers", "registry.terraform.io"),
		filepath.Join(homeDir, ".terraform.d", "plugins", "registry.terraform.io"),
	}
	for _, registryDir := range registryDirs {
		if err := os.MkdirAll(registryDir, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	got, err := getProviderFileName("aws")
	if err == nil {
		t.Fatal("getProviderFileName returned nil error")
	}
	if got != "" {
		t.Fatalf("getProviderFileName = %q, want empty path", got)
	}
	if !strings.Contains(err.Error(), `provider "aws" not found`) {
		t.Fatalf("error %q does not include missing provider context", err)
	}
	for _, registryDir := range registryDirs {
		if !strings.Contains(err.Error(), registryDir) {
			t.Fatalf("error %q does not include registry dir %q", err, registryDir)
		}
	}
}

func writeProviderBinary(t *testing.T, dir, name string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte("test provider"), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func isAttributeIgnored(name string, patterns []string) bool {
	ignored := false
	for _, pattern := range patterns {
		if match, _ := regexp.MatchString(pattern, name); match {
			ignored = true
			break
		}
	}
	return ignored
}

var manifestBlock = &configschema.Block{BlockTypes: map[string]*configschema.NestedBlock{"wait": {Nesting: configschema.NestingList}}}

func manifestValues(t *testing.T, state *tfcompat.InstanceState) map[string]any {
	t.Helper()
	attributes, err := typedjson.UnmarshalObject(state.TypedAttributes)
	if err != nil {
		t.Fatal(err)
	}
	if manifest, _ := attributes["manifest"].(map[string]any); manifest["type"] == nil {
		t.Fatalf("manifest has no type: %v", manifest)
	}
	schemaType := cty.Object(map[string]cty.Type{"manifest": cty.DynamicPseudoType, "object": cty.DynamicPseudoType})
	return tfcompat.UnwrapDynamic(attributes, schemaType).(map[string]any)
}
