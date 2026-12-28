// SPDX-License-Identifier: Apache-2.0

package statecompat

import (
	"context"
	"maps"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat/configschema"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat/providerproto"
	"github.com/zclconf/go-cty/cty"
	ctyjson "github.com/zclconf/go-cty/cty/json"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
	"google.golang.org/protobuf/encoding/protowire"
)

// fakeType is a resource type of an in-memory provider. Its state decoder and
// planner follow the plugin framework.
type fakeType struct {
	block    *configschema.Block
	validate func(config cty.Value) []Problem
	crashes  bool // while it validates
	// plan changes the proposed state. The default accepts it.
	plan      func(prior, proposed map[string]cty.Value) (replace bool, err error)
	configure func()
}

func startFake(t *testing.T, types map[string]fakeType) *Plugin {
	t.Helper()
	listener := bufconn.Listen(1 << 20)
	server := grpc.NewServer(grpc.ForceServerCodec(rawCodec{}), grpc.UnknownServiceHandler(func(_ any, stream grpc.ServerStream) error {
		var in rawMessage
		if err := stream.RecvMsg(&in); err != nil {
			return err
		}
		method, _ := grpc.MethodFromServerStream(stream)
		out, err := answer(types, method[strings.LastIndexByte(method, '/')+1:], in)
		if err != nil {
			return err
		}
		reply := rawMessage(out)
		return stream.SendMsg(&reply)
	}))
	go func() { _ = server.Serve(listener) }()
	plugin := &Plugin{service: "/tfplugin6.Provider/", validate: "ValidateResourceConfig"}
	conn, err := grpc.NewClient("passthrough:///fake", grpc.WithTransportCredentials(insecure.NewCredentials()), grpc.WithUnaryInterceptor(plugin.intercept),
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return listener.DialContext(ctx) }))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close(); server.Stop() })
	provider, err := new(providerproto.GRPCProviderPlugin6).GRPCClient(t.Context(), nil, conn)
	if err != nil {
		t.Fatal(err)
	}
	plugin.conn, plugin.provider = conn, provider.(*providerproto.GRPCProvider)
	return plugin
}

func answer(types map[string]fakeType, method string, in []byte) ([]byte, error) {
	kind := types[string(field(in, 1))]
	var out []byte
	switch method {
	case "GetProviderSchema":
		out = appendBytes(out, 1, appendBytes(nil, 2, nil))
		for name, typ := range types {
			if typ.block == nil {
				continue
			}
			entry := appendBytes(appendBytes(nil, 1, []byte(name)), 2, appendBytes(nil, 2, encodeBlock(typ.block)))
			out = appendBytes(out, 2, entry)
		}
	case "ValidateResourceConfig":
		if kind.crashes {
			return nil, status.Error(codes.Unavailable, "error reading from server: EOF")
		}
		config, err := decodeValue(field(in, 2), blockType(kind.block))
		if err != nil {
			return nil, err
		}
		for _, problem := range kind.validate(config) {
			var path []byte
			for _, step := range problem.Path {
				path = appendBytes(path, 1, appendBytes(nil, 1, []byte(step)))
			}
			diag := protowire.AppendVarint(protowire.AppendTag(nil, 1, protowire.VarintType), 1)
			out = appendBytes(out, 1, appendBytes(appendBytes(diag, 2, []byte(problem.Message)), 4, path))
		}
	case "UpgradeResourceState":
		value, err := ctyjson.Unmarshal(field(field(in, 3), 1), blockType(kind.block))
		if err != nil {
			diag := protowire.AppendVarint(protowire.AppendTag(nil, 1, protowire.VarintType), 1)
			return appendBytes(nil, 2, appendBytes(diag, 2, []byte(err.Error()))), nil //nolint:nilerr // the provider reports it
		}
		raw, err := encodeValue(value, blockType(kind.block))
		return appendBytes(nil, 1, raw), err
	case "ConfigureProvider":
		types[""].configure()
	case "PlanResourceChange":
		if kind.plan == nil && !legacySDK(kind.block) {
			return appendBytes(nil, 1, field(in, 3)), nil
		}
		prior, err := decodeValue(field(in, 2), blockType(kind.block))
		if err != nil {
			return nil, err
		}
		proposed, err := decodeValue(field(in, 3), blockType(kind.block))
		if err != nil {
			return nil, err
		}
		var before map[string]cty.Value
		if !prior.IsNull() {
			before = prior.AsValueMap()
		}
		after := proposed.AsValueMap()
		var replace bool
		if kind.plan != nil {
			if replace, err = kind.plan(before, after); err != nil {
				return nil, err
			}
		} else if before != nil && withoutEmpty(prior).RawEquals(withoutEmpty(proposed)) {
			after = before // The old plugin SDK ignores such a difference.
		}
		raw, err := encodeValue(cty.ObjectVal(after), blockType(kind.block))
		if out = appendBytes(nil, 1, raw); replace {
			out = appendBytes(out, 2, nil)
		}
		return out, err
	default:
		return nil, status.Error(codes.Unimplemented, method)
	}
	return out, nil
}

func encodeBlock(block *configschema.Block) []byte {
	var out []byte
	flag := func(b []byte, number protowire.Number, set bool) []byte {
		return protowire.AppendVarint(protowire.AppendTag(b, number, protowire.VarintType), protowire.EncodeBool(set))
	}
	for name, attr := range block.Attributes {
		raw, _ := ctyjson.MarshalType(attr.Type)
		item := appendBytes(appendBytes(nil, 1, []byte(name)), 2, raw)
		out = appendBytes(out, 2, flag(flag(flag(flag(item, 4, attr.Required), 5, attr.Optional), 6, attr.Computed), 11, attr.WriteOnly))
	}
	for name, nested := range block.BlockTypes {
		item := appendBytes(appendBytes(nil, 1, []byte(name)), 2, encodeBlock(&nested.Block))
		out = appendBytes(out, 3, protowire.AppendVarint(protowire.AppendTag(item, 3, protowire.VarintType), 2)) // A list.
	}
	return out
}

func check(t *testing.T, typ fakeType) Result {
	t.Helper()
	return checkService(t, typ, nil)
}

func checkService(t *testing.T, typ fakeType, service terraformutils.ServiceGenerator) Result {
	t.Helper()
	if typ.validate == nil {
		typ.validate = func(cty.Value) []Problem { return nil }
	}
	plugin := startFake(t, map[string]fakeType{"example_thing": typ})
	checker := &Checker{Plugin: plugin, Provider: "example"}
	if service != nil {
		checker.Owners = map[string][]string{"example_thing": {"things"}}
		checker.Services = func() map[string]terraformutils.ServiceGenerator {
			return map[string]terraformutils.ServiceGenerator{"things": service}
		}
	}
	return checker.Check("example_thing")
}

type fakeService struct {
	terraformutils.Service
	hook func(*fakeService) error
}

func (s *fakeService) PostConvertHook() error { return s.hook(s) }

func keys(findings []Finding) (out []string) {
	for _, f := range findings {
		out = append(out, strings.TrimSpace(f.key()))
	}
	return out
}

// The check has to say what it did not test.
func TestServiceHooksAndCrashes(t *testing.T) {
	number := &configschema.Attribute{Type: cty.Number, Optional: true}
	plain := fakeType{block: &configschema.Block{Attributes: map[string]*configschema.Attribute{"id": legacyID, "size": number}}}
	// Only the hook can correct this one: the message comes with any size.
	picky := plain
	picky.validate = func(config cty.Value) []Problem {
		if config.GetAttr("size").IsNull() {
			return []Problem{{Path: []string{"size"}, Message: "size is needed"}}
		}
		return nil
	}
	for name, tc := range map[string]struct {
		typ                fakeType
		hook               func(*fakeService) error
		findings, untested []string
	}{
		"nothing to do": {plain, func(*fakeService) error { return nil }, nil, nil},
		"crash in a hook": {plain, func(s *fakeService) error {
			_ = s.Resources[0].Item["missing"].([]any)[0]
			return nil
		}, []string{"hook things"}, []string{"untested service"}},
		"invalid value from a hook": {plain, func(s *fakeService) error {
			s.Resources[0].Item["unknown"] = "a"
			return nil
		}, []string{"config unknown", "invalid"}, nil},
		"value that a hook leaves out": {plain, func(s *fakeService) error {
			delete(s.Resources[0].Item, "size")
			return nil
		}, []string{"default size"}, nil},
		"service without objects": {plain, func(s *fakeService) error {
			s.Resources = nil
			return nil
		}, nil, []string{"untested service"}},
		"crash of the plugin": {fakeType{block: plain.block, crashes: true}, func(*fakeService) error { return nil }, []string{"crash validate"}, []string{"untested configuration"}},
		"hook that breaks a valid object": {picky, func(s *fakeService) error {
			delete(s.Resources[0].Item, "size")
			return nil
		}, []string{"invalid size"}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			result := checkService(t, tc.typ, &fakeService{hook: tc.hook})
			if got := keys(result.Findings); !slices.Equal(got, tc.findings) {
				t.Errorf("findings = %q, want %q", got, tc.findings)
			}
			if got := keys(result.Untested); !slices.Equal(got, tc.untested) {
				t.Errorf("untested = %q, want %q", got, tc.untested)
			}
			if _, planned := result.Stages[stagePlan]; planned != tc.typ.crashes && name != "invalid value from a hook" && name != "hook that breaks a valid object" {
				t.Errorf("stages = %q", result.Stages)
			}
		})
	}
}

// A service that never imports an object cannot excuse the shared code.
func TestSkippedObjectsKeepFindings(t *testing.T) {
	typ := fakeType{block: &configschema.Block{Attributes: map[string]*configschema.Attribute{
		"id": legacyID, "secret": {Type: cty.String, Required: true, WriteOnly: true}, // No state has it.
	}}}
	for _, drop := range []bool{false, true} {
		result := checkService(t, typ, &fakeService{hook: func(s *fakeService) error {
			if drop {
				s.Resources = nil
			}
			return nil
		}})
		if len(result.Findings) == 0 {
			t.Errorf("drop %v: lost the finding: %+v", drop, result)
		}
	}
}

var (
	frameworkID = &configschema.Attribute{Type: cty.String, Computed: true}
	legacyID    = &configschema.Attribute{Type: cty.String, Computed: true, Optional: true}
)

func TestTypesWithoutFindings(t *testing.T) {
	for name, attributes := range map[string]map[string]*configschema.Attribute{
		// The state of these was not readable before dynamic values kept their type.
		"dynamic value": {"id": frameworkID, "value": {Type: cty.DynamicPseudoType, Required: true}},
		"old SDK": {"id": legacyID, "name": {Type: cty.String, Required: true}, "size": {Type: cty.Number, Optional: true},
			"tags": {Type: cty.Map(cty.String), Optional: true}, "zones": {Type: cty.Set(cty.String), Optional: true}},
		"computed object": {"name": {Type: cty.String, Required: true},
			"encryption": {Type: cty.Object(map[string]cty.Type{"key": cty.String}), Optional: true, Computed: true}},
	} {
		t.Run(name, func(t *testing.T) {
			result := check(t, fakeType{block: &configschema.Block{Attributes: attributes}})
			if len(result.Findings) != 0 || len(result.Untested) != 0 {
				t.Fatalf("result = %+v", result)
			}
		})
	}
}

func TestRejectedZero(t *testing.T) {
	typ := fakeType{
		block: &configschema.Block{
			Attributes: map[string]*configschema.Attribute{"id": legacyID, "mode": {Type: cty.String, Required: true}},
			BlockTypes: map[string]*configschema.NestedBlock{"rule": {
				Nesting: configschema.NestingList,
				Block:   configschema.Block{Attributes: map[string]*configschema.Attribute{"size": {Type: cty.Number, Optional: true}, "name": {Type: cty.String, Required: true}}},
			}},
		},
		validate: func(config cty.Value) []Problem {
			if mode := config.GetAttr("mode").AsString(); mode != "fast" {
				return []Problem{{Path: []string{"mode"}, Message: `expected mode to be one of ["slow" "fast"], got ` + mode}}
			}
			for _, rule := range config.GetAttr("rule").AsValueSlice() {
				if size := rule.GetAttr("size"); !size.IsNull() && size.RawEquals(cty.Zero) {
					return []Problem{{Path: []string{"rule"}, Message: "expected rule.0.size to be at least (1), got 0"}}
				}
			}
			return nil
		},
	}
	result := check(t, typ)
	if len(result.Findings) != 0 || !slices.Equal(result.Rejected, []string{"rule.size"}) {
		t.Fatalf("result = %+v, want only the rejected zero", result)
	}
}

func TestRejectedFieldOfObject(t *testing.T) {
	typ := fakeType{
		block: &configschema.Block{Attributes: map[string]*configschema.Attribute{
			"id": legacyID, "ingress": {Type: cty.Set(cty.Object(map[string]cty.Type{"cidr": cty.String, "port": cty.Number})), Optional: true, Computed: true},
		}},
		validate: func(config cty.Value) (found []Problem) {
			if rules := config.GetAttr("ingress"); !rules.IsNull() {
				for _, rule := range rules.AsValueSlice() {
					if cidr := rule.GetAttr("cidr"); !cidr.IsNull() && !strings.Contains(cidr.AsString(), "/") {
						found = append(found, Problem{Message: "not a valid CIDR block"})
					}
				}
			}
			return found
		},
	}
	if result := check(t, typ); len(result.Findings) != 0 {
		t.Errorf("findings = %+v", result.Findings)
	}
}

func TestExclusiveArguments(t *testing.T) {
	typ := fakeType{
		block: &configschema.Block{Attributes: map[string]*configschema.Attribute{
			"id": legacyID, "name": {Type: cty.String, Required: true}, "computed_later": {Type: cty.String, Optional: true, Computed: true},
		}},
		validate: func(config cty.Value) []Problem {
			if !config.GetAttr("computed_later").IsNull() {
				return []Problem{{Path: []string{"computed_later"}, Message: "conflicts with name"}}
			}
			return nil
		},
	}
	if result := check(t, typ); !slices.Equal(result.Exclusive, []string{"computed_later (computed): conflicts with name"}) {
		t.Fatalf("exclusive = %q", result.Exclusive)
	}
}

func TestResultsDoNotDependOnTheOrderOfMessages(t *testing.T) {
	diag := func(message string) []byte {
		out := protowire.AppendTag(nil, 1, protowire.VarintType)
		out = protowire.AppendVarint(out, 1)
		out = protowire.AppendTag(out, 2, protowire.BytesType)
		return protowire.AppendString(out, message)
	}
	response := func(messages ...string) (out []byte) {
		for _, message := range messages {
			out = protowire.AppendTag(out, 2, protowire.BytesType)
			out = protowire.AppendBytes(out, diag(message))
		}
		return out
	}
	one, two := problems(response("b", "a", "c"), 2), problems(response("c", "b", "a"), 2)
	if len(one) != 3 || !reflect.DeepEqual(one, two) {
		t.Errorf("problems = %v and %v", one, two)
	}
	if got := messagePath(`"key" is required. "action" is required. "key" is required.`); got != "action,key" {
		t.Errorf("path = %q", got)
	}
}

// withDefault plans like the old plugin SDK: an argument that is not configured
// gets its default, and an empty one stays empty.
func withDefault(name string, value cty.Value) func(prior, proposed map[string]cty.Value) (bool, error) {
	return func(prior, proposed map[string]cty.Value) (bool, error) {
		if proposed["id"].IsNull() {
			proposed["id"] = cty.UnknownVal(cty.String)
		}
		if proposed[name].IsNull() {
			proposed[name] = value
		}
		return prior != nil && !prior[name].RawEquals(proposed[name]), nil
	}
}

func TestPlannedChanges(t *testing.T) {
	block := func(typ cty.Type) *configschema.Block {
		return &configschema.Block{Attributes: map[string]*configschema.Attribute{"id": legacyID, "mode": {Type: typ, Optional: true}}}
	}
	for name, tc := range map[string]struct {
		typ      fakeType
		findings []string
		detail   string
		stages   Stages
	}{
		"empty text instead of a default": {
			typ: fakeType{block: block(cty.String), plan: withDefault("mode", cty.StringVal("fast"))}, findings: []string{"default mode"},
			detail: "replace mode", stages: Stages{},
		},
		"zero instead of a default":  {typ: fakeType{block: block(cty.Number), plan: withDefault("mode", cty.NumberIntVal(5))}, stages: Stages{}},
		"false instead of a default": {typ: fakeType{block: block(cty.Bool), plan: withDefault("mode", cty.True)}, stages: Stages{}},
		"default that never settles": {
			typ: fakeType{block: block(cty.Number), plan: func(prior, proposed map[string]cty.Value) (bool, error) {
				next := cty.NumberIntVal(1)
				if prior != nil {
					next = prior["mode"].Add(next)
				}
				proposed["mode"] = next
				return false, nil
			}},
			stages: Stages{
				stagePlan: "the provider changes the state that it planned itself: update mode", stageStable: "the provider changes the state that it planned itself: update mode",
			},
		},
		"API while planning": {
			typ: fakeType{block: block(cty.Number), plan: func(_, _ map[string]cty.Value) (bool, error) {
				return false, status.Error(codes.Unknown, "Get \"https://example.com\": dial tcp: lookup example.com: connection refused")
			}},
			stages: Stages{stagePlan: "the provider asks its API while it plans", stageStable: "the provider asks its API while it plans"},
		},
		"no valid configuration": {
			typ:    fakeType{block: block(cty.Number), validate: func(cty.Value) []Problem { return []Problem{{Message: "no"}} }},
			stages: Stages{stageValid: noConfiguration, stagePlan: noConfiguration, stageStable: noConfiguration},
		},
	} {
		t.Run(name, func(t *testing.T) {
			result := check(t, tc.typ)
			if got := keys(result.Findings); !slices.Equal(got, tc.findings) || len(got) != 0 && !strings.Contains(result.Findings[0].Detail, tc.detail) {
				t.Errorf("findings = %+v, want %q with %q", result.Findings, tc.findings, tc.detail)
			}
			if !maps.Equal(result.Stages, tc.stages) {
				t.Errorf("stages = %q, want %q", result.Stages, tc.stages)
			}
		})
	}
}

// A provider with settings can send requests, so a route out has to stop the
// check before the plugin gets them.
func TestConfigureNeedsAnIsolatedMachine(t *testing.T) {
	original := interfaces
	t.Cleanup(func() { interfaces = original })
	loopback := net.Interface{Name: "lo", Flags: net.FlagUp | net.FlagLoopback}
	for name, tc := range map[string]struct {
		found   []net.Interface
		err     error
		allowed bool
	}{
		"only loopback": {[]net.Interface{loopback}, nil, true},
		"route out":     {[]net.Interface{loopback, {Name: "eth0", Flags: net.FlagUp}}, nil, false},
		"unknown":       {nil, net.ErrClosed, false},
	} {
		t.Run(name, func(t *testing.T) {
			interfaces = func() ([]net.Interface, error) { return tc.found, tc.err }
			configured := false
			plugin := startFake(t, map[string]fakeType{"": {configure: func() { configured = true }}})
			_, err := plugin.Configure([]byte("{}"))
			if (err == nil) != tc.allowed || configured != tc.allowed {
				t.Errorf("error = %v, plugin configured = %v", err, configured)
			}
		})
	}
}

// The shell of a user can hold real credentials.
func TestPluginDoesNotInheritTheEnvironment(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs a shell script")
	}
	t.Setenv("EXAMPLE_API_KEY", "real")
	script, output := filepath.Join(t.TempDir(), "plugin"), filepath.Join(t.TempDir(), "names")
	// Record only the names, so that a failure never shows a value.
	source := "#!/bin/sh\nenv | sed -n 's/^\\([A-Z_]*\\)=.*/\\1/p' > '" + output + "'\nexit 1\n"
	if err := os.WriteFile(script, []byte(source), 0o700); err != nil { //nolint:gosec // it has to run
		t.Fatal(err)
	}
	if _, err := Start(script); err == nil {
		t.Fatal("the script is not a plugin")
	}
	raw, err := os.ReadFile(output)
	if err != nil {
		t.Fatal(err)
	}
	names := strings.Fields(string(raw))
	if !slices.Contains(names, "CHECKPOINT_DISABLE") || slices.Contains(names, "EXAMPLE_API_KEY") {
		t.Errorf("environment of the plugin: %q", names)
	}
}
