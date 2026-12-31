// SPDX-License-Identifier: Apache-2.0

package statecompat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat/configschema"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat/providerproto"
	hcplugin "github.com/hashicorp/go-plugin"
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
	plan func(prior, proposed map[string]cty.Value) (replace bool, err error)
	// reasons are arguments that each change of an object names as a reason to
	// replace it, even if they stay the same. New plugin SDKs do that.
	reasons   []string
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
			replace, err = kind.plan(before, after)
			var refused refusal
			if errors.As(err, &refused) {
				diag := protowire.AppendVarint(protowire.AppendTag(nil, 1, protowire.VarintType), 1)
				return appendBytes(nil, 4, appendBytes(diag, 2, []byte(refused[0].Message))), nil
			}
			if err != nil {
				return nil, err
			}
		} else if before != nil && withoutEmpty(prior).RawEquals(withoutEmpty(proposed)) {
			after = before // The old plugin SDK ignores such a difference.
		}
		raw, err := encodeValue(cty.ObjectVal(after), blockType(kind.block))
		out = appendBytes(nil, 1, raw)
		name := func(argument string) {
			out = appendBytes(out, 2, appendBytes(nil, 1, appendBytes(nil, 1, []byte(argument))))
		}
		changed := false
		for argument, value := range before {
			if !value.RawEquals(after[argument]) {
				if changed = true; replace {
					name(argument)
				}
			}
		}
		if changed {
			for _, argument := range kind.reasons {
				name(argument)
			}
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
		}, []string{"plan size"}, nil},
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
			if _, planned := result.Stages[stagePlan]; planned != (name != "nothing to do" && name != "value that a hook leaves out") {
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
			detail: "replace mode", stages: Stages{stageStable: "with an empty mode: replace mode"},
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
				stagePlan: untested + "the provider changes the state that it planned itself: update mode", stageStable: untested + "the provider changes the state that it planned itself: update mode",
			},
		},
		"API while planning": {
			typ: fakeType{block: block(cty.Number), plan: func(_, _ map[string]cty.Value) (bool, error) {
				return false, refusal{{Message: "Get \"https://example.com\": dial tcp: lookup example.com: connection refused"}}
			}},
			stages: Stages{stagePlan: untested + "the provider asks its API while it plans", stageStable: untested + "the provider asks its API while it plans"},
		},
		"no valid configuration": {
			typ:    fakeType{block: block(cty.Number), validate: func(cty.Value) []Problem { return []Problem{{Message: "no"}} }},
			stages: Stages{stageValid: untested + noConfiguration, stagePlan: untested + noConfiguration, stageStable: untested + noConfiguration},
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

// A plugin can send requests as soon as it runs. This variable makes the machine
// unsafe, wherever the test runs.
func TestStartNeedsIsolation(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs a shell script")
	}
	t.Setenv("DD_API_KEY", "sentinel")
	started := filepath.Join(t.TempDir(), "started")
	script := filepath.Join(t.TempDir(), "plugin")
	if err := os.WriteFile(script, []byte("#!/bin/sh\ntouch '"+started+"'\nexit 1\n"), 0o700); err != nil { //nolint:gosec // it has to run
		t.Fatal(err)
	}
	if _, err := Start(script, "1.0.0"); err == nil || !strings.Contains(err.Error(), "not isolated") {
		t.Errorf("error = %v", err)
	}
	if _, err := os.Stat(started); !os.IsNotExist(err) {
		t.Error("the plugin was started")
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
	if err := (&Plugin{path: script}).start(); err == nil {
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

// The provider itself says what replaces an object. Only a change that does so
// with other values and in both directions counts.
// The search for another configuration has the same limits as the other probes.
func TestReplacementsAfterCrashes(t *testing.T) {
	text := &configschema.Attribute{Type: cty.String, Optional: true}
	attributes := map[string]*configschema.Attribute{"id": legacyID, "area": text}
	for _, name := range []string{"b", "c", "d", "e", "f", "g"} {
		attributes[name] = text
	}
	crashes := 0
	typ := fakeType{block: &configschema.Block{Attributes: attributes}, validate: func(config cty.Value) []Problem {
		for name := range attributes {
			if name != "id" && name != "area" && !config.GetAttr(name).IsNull() && config.GetAttr("area").IsNull() {
				return []Problem{{Message: name + " and area must be set together"}}
			}
		}
		return nil
	}, plan: func(_, next map[string]cty.Value) (bool, error) {
		for name := range attributes {
			if name != "id" && name != "area" && !next[name].IsNull() {
				crashes++
				return false, status.Error(codes.Unavailable, "error reading from server: EOF")
			}
		}
		return false, nil
	}}
	check(t, typ)
	if crashes > maxCrashes {
		t.Errorf("%d crashes", crashes)
	}
}

func TestReplacements(t *testing.T) {
	text := func() *configschema.Attribute { return &configschema.Attribute{Type: cty.String, Optional: true} }
	block := func(names ...string) *configschema.Block {
		b := &configschema.Block{Attributes: map[string]*configschema.Attribute{"id": legacyID}}
		for _, name := range names {
			b.Attributes[name] = text()
		}
		return b
	}
	differ := func(name string, prior, next map[string]cty.Value) bool { return !prior[name].RawEquals(next[name]) }
	flag := block("name")
	flag.Attributes["name"] = &configschema.Attribute{Type: cty.Bool, Optional: true}
	oneOf := func(values ...string) func(cty.Value) []Problem {
		return func(config cty.Value) []Problem {
			if v := config.GetAttr("name"); !v.IsNull() && !slices.Contains(values, v.AsString()) {
				return []Problem{{Path: []string{"name"}, Message: fmt.Sprintf("expected name to be one of %q", values)}}
			}
			return nil
		}
	}
	soft := cty.StringVal("soft")
	hard := func(prior, next map[string]cty.Value) (bool, error) {
		return prior != nil && differ("name", prior, next) && !prior["name"].RawEquals(soft) && !next["name"].RawEquals(soft), nil
	}
	disk := block("name", "zone")
	disk.Attributes["zone"].Required, disk.Attributes["zone"].Optional = true, false
	disk.Attributes["size"] = &configschema.Attribute{Type: cty.Number, Optional: true}
	disk.BlockTypes = map[string]*configschema.NestedBlock{"key": {Nesting: configschema.NestingList, Block: *block("kind")}}
	delete(disk.BlockTypes["key"].Attributes, "id")
	for name, tc := range map[string]struct {
		typ  fakeType
		want Replaces
	}{
		"some arguments": {
			typ: fakeType{block: disk, plan: func(prior, next map[string]cty.Value) (bool, error) {
				if prior == nil {
					return false, nil
				}
				size := func(v cty.Value) cty.Value {
					if v.IsNull() {
						return cty.Zero
					}
					return v
				}
				smaller := size(next["size"]).LessThan(size(prior["size"])).True() && !next["size"].IsNull()
				return smaller || differ("zone", prior, next) || differ("key", prior, next) && next["key"].LengthInt() != 0, nil
			}},
			want: Replaces{Changed: []string{"key.kind", "zone"}, Removed: []string{"key.kind"}},
		},
		"always": {typ: fakeType{block: block("name"), reasons: []string{"id"}, plan: func(prior, next map[string]cty.Value) (bool, error) {
			if prior != nil {
				next["id"] = cty.UnknownVal(cty.String)
			}
			return false, nil
		}}},
		"never": {typ: fakeType{block: block("name"), plan: func(_, _ map[string]cty.Value) (bool, error) { return false, nil }}},
		"only one valid value": {
			typ: fakeType{block: block("name"), validate: func(config cty.Value) []Problem {
				if v := config.GetAttr("name"); !v.IsNull() && v.AsString() != "fixed" {
					return []Problem{{Path: []string{"name"}, Message: `expected name to be "fixed"`}}
				}
				return nil
			}, plan: func(prior, next map[string]cty.Value) (bool, error) {
				return prior != nil && differ("name", prior, next), nil
			}},
			want: Replaces{Removed: []string{"name"}},
		},
		// Terraform and OpenTofu drop a reason that did not change.
		"a reason that stays the same": {typ: fakeType{block: block("name", "zone"), reasons: []string{"zone"},
			plan: func(_, _ map[string]cty.Value) (bool, error) { return false, nil }}, want: Replaces{Changed: []string{"zone"}, Removed: []string{"zone"}}},
		// A provider that waits for its API to choose the ID says nothing about the
		// name. A real state can have more values than the one here.
		"another argument is the reason": {typ: fakeType{block: block("name"), reasons: []string{"id"}, plan: func(prior, next map[string]cty.Value) (bool, error) {
			if prior != nil && differ("name", prior, next) {
				next["id"] = cty.UnknownVal(cty.String)
			}
			return false, nil
		}}},
		"a reason that does not exist": {typ: fakeType{block: block("name"), reasons: []string{"canary"}, plan: func(_, _ map[string]cty.Value) (bool, error) { return false, nil }}},
		// Without the argument, the object keeps its value if it had the default.
		"default": {typ: fakeType{block: block("name"), plan: func(prior, next map[string]cty.Value) (bool, error) {
			if next["name"].IsNull() {
				next["name"] = cty.StringVal("standard")
			}
			return prior != nil && differ("name", prior, next), nil
		}}, want: Replaces{Changed: []string{"name"}}},
		"no default, but false is like nothing": {typ: fakeType{block: flag, plan: func(prior, next map[string]cty.Value) (bool, error) {
			on := func(v cty.Value) bool { return v.RawEquals(cty.True) }
			return prior != nil && on(prior["name"]) != on(next["name"]), nil
		}}, want: Replaces{Changed: []string{"name"}}},
		// An empty text in the list must not hide the values after it.
		"values after an empty one": {typ: fakeType{block: block("name"), validate: func(config cty.Value) []Problem {
			if v := config.GetAttr("name"); !v.IsNull() && !slices.Contains([]string{"", "hard a", "hard b"}, v.AsString()) {
				return []Problem{{Path: []string{"name"}, Message: fmt.Sprintf("%q not in %#v", v.AsString(), []string{"", "hard b", "hard a"})}}
			}
			return nil
		}, plan: hard}, want: Replaces{Changed: []string{"name"}, Removed: []string{"name"}}},
		// Some providers list the accepted values in a random order.
		"values in one order":     {typ: fakeType{block: block("name"), validate: oneOf("soft", "hard-b", "hard-a"), plan: hard}, want: Replaces{Changed: []string{"name"}, Removed: []string{"name"}}},
		"values in another order": {typ: fakeType{block: block("name"), validate: oneOf("hard-a", "soft", "hard-b"), plan: hard}, want: Replaces{Changed: []string{"name"}, Removed: []string{"name"}}},
		"arguments that exclude each other": {typ: fakeType{block: block("group", "key", "user"), validate: func(config cty.Value) []Problem {
			set := 0
			for _, name := range []string{"group", "key", "user"} {
				if !config.GetAttr(name).IsNull() {
					set++
				}
			}
			if set == 1 {
				return nil
			}
			return []Problem{{Message: fmt.Sprintf("Invalid Attribute Combination: %d attributes specified when one (and only one) of [group,key,user] is required", set)}}
		}, plan: func(prior, next map[string]cty.Value) (bool, error) {
			return prior != nil && (differ("group", prior, next) || differ("key", prior, next) || differ("user", prior, next)), nil
		}}, want: Replaces{Changed: []string{"group", "key", "user"}}},
		// Only the probe uses this value.
		"crash with another value": {typ: fakeType{block: block("name"), plan: func(prior, next map[string]cty.Value) (bool, error) {
			if next["name"].RawEquals(cty.StringVal("example-2")) {
				return true, status.Error(codes.Unavailable, "error reading from server: EOF")
			}
			return prior != nil && differ("name", prior, next), nil
		}}, want: Replaces{Removed: []string{"name"}}},
	} {
		t.Run(name, func(t *testing.T) {
			result := check(t, tc.typ)
			if !reflect.DeepEqual(result.Replaces, tc.want) {
				t.Errorf("got %+v, want %+v", result.Replaces, tc.want)
			}
			if len(result.Crashes) != 0 {
				t.Errorf("the probe changed the result: %v", result.Crashes)
			}
		})
	}
}

func attributesOf(t *testing.T, value cty.Value) map[string]cty.Value {
	t.Helper()
	if value.IsNull() || !value.IsKnown() {
		return map[string]cty.Value{}
	}
	return value.AsValueMap()
}

// Stages prove what an import writes. Everything that the check leaves out has
// to show up there.
func TestUnprovenStages(t *testing.T) {
	name := &configschema.Attribute{Type: cty.String, Required: true}
	size := &configschema.Attribute{Type: cty.Number, Required: true}
	plain := &configschema.Block{Attributes: map[string]*configschema.Attribute{"id": legacyID, "name": name}}
	nested := &configschema.Block{Attributes: map[string]*configschema.Attribute{"id": legacyID, "name": name},
		BlockTypes: map[string]*configschema.NestedBlock{"rule": {Nesting: configschema.NestingList, Block: configschema.Block{Attributes: map[string]*configschema.Attribute{"size": size}}}}}
	hasRule := func(object map[string]cty.Value) bool {
		return object["rule"] != cty.NilVal && !object["rule"].IsNull() && object["rule"].LengthInt() != 0
	}
	set := func(field string, value any) func(*fakeService) error {
		return func(s *fakeService) error { s.Resources[0].Item[field] = value; return nil }
	}
	for title, tc := range map[string]struct {
		typ      fakeType
		hook     func(*fakeService) error
		seeded   bool
		stage    string // the first one that does not pass
		reason   string
		cause    string
		findings []string
	}{
		"hook that imports nothing": {
			typ: fakeType{block: plain}, hook: func(s *fakeService) error { s.Resources = nil; return nil },
			stage: stageBuilt, reason: "untested: the service does not import the generated object", cause: causeUnknown,
		},
		"hook that refuses invented values": {
			typ:  fakeType{block: plain, validate: func(cty.Value) []Problem { return []Problem{{Path: []string{"name"}, Message: "not a color"}} }},
			hook: func(s *fakeService) error { s.Resources = nil; return nil },
			// The hook does not say why, but the provider names its argument.
			stage: stageBuilt, reason: "untested: the service does not import the generated object", cause: causeUnknown + " " + causeValue,
		},
		"hook that leaves out a credential": {
			typ: fakeType{block: plain}, hook: func(s *fakeService) error {
				s.CountObjects(importreport.ReasonCredential, "example_thing", 1)
				s.Resources = nil
				return nil
			},
			stage: stageBuilt, reason: "untested: the service does not import the generated object", cause: causeExcluded,
		},
		"credential in an object that needs the API": {
			typ: fakeType{block: plain, plan: func(_, _ map[string]cty.Value) (bool, error) {
				return false, refusal{{Message: "dial tcp: connection refused"}}
			}},
			hook: func(s *fakeService) error {
				s.CountObjects(importreport.ReasonCredential, "example_thing", 1)
				s.Resources = nil
				return nil
			},
			stage: stageBuilt, reason: "untested: the service does not import the generated object", cause: causeExcluded + " " + causeAPI,
		},
		"arguments from discovery": {
			typ: fakeType{block: plain}, seeded: true, stage: stageBuilt, reason: "untested: discovery decides about some arguments, and it does not run here", cause: causeDiscovery,
		},
		"reference to itself": {
			typ: fakeType{block: plain}, hook: set("name", "${example_thing.tfer--example.name}"), stage: stageValid, reason: "the configuration is not valid", cause: causeReference, findings: []string{"config", "invalid"},
		},
		"replacement next to an update": {
			typ: fakeType{block: nested, plan: func(prior, proposed map[string]cty.Value) (bool, error) {
				if prior == nil {
					proposed["id"] = cty.UnknownVal(cty.String)
					return false, nil
				}
				return !prior["rule"].RawEquals(proposed["rule"]), nil
			}},
			hook: func(s *fakeService) error {
				s.Resources[0].Item["name"] = "changed"
				if rules, _ := s.Resources[0].Item["rule"].([]any); len(rules) != 0 {
					rules[0].(map[string]any)["size"] = "7"
				}
				return nil
			},
			stage: stageStable, reason: "with rule: replace name, rule.size", findings: []string{"plan", "plan rule"},
		},
		"crash with an optional block": {
			typ: fakeType{block: nested, plan: func(_, proposed map[string]cty.Value) (bool, error) {
				if hasRule(proposed) {
					return false, status.Error(codes.Unavailable, "error reading from server: EOF")
				}
				return false, nil
			}},
			stage: stagePlan, reason: "untested: with rule: the provider crashes while it plans", cause: causeCrash,
		},
		"block without a valid configuration": {
			typ: fakeType{block: nested, validate: func(config cty.Value) []Problem {
				if hasRule(attributesOf(t, config)) {
					return []Problem{{Path: []string{"rule"}, Message: "not today"}}
				}
				return nil
			}},
			stage: stageValid, reason: "untested: with rule: " + noConfiguration, cause: causeUnknown,
		},
	} {
		t.Run(title, func(t *testing.T) {
			if tc.typ.validate == nil {
				tc.typ.validate = func(cty.Value) []Problem { return nil }
			}
			if tc.hook == nil {
				tc.hook = func(*fakeService) error { return nil }
			}
			var discovery Discovery
			if tc.seeded {
				discovery.Unclear = map[string]string{"example_thing": "too many conditions"}
			}
			checker := &Checker{
				Plugin: startFake(t, map[string]fakeType{"example_thing": tc.typ}), Provider: "example", Discovery: discovery,
				Owners: map[string][]string{"example_thing": {"things"}},
				Services: func() map[string]terraformutils.ServiceGenerator {
					return map[string]terraformutils.ServiceGenerator{"things": &fakeService{hook: tc.hook}}
				},
			}
			result := checker.Check("example_thing")
			want := make(Stages)
			if tc.stage != "" {
				want.stop(tc.stage, tc.reason)
			}
			if !maps.Equal(result.Stages, want) {
				t.Errorf("stages = %q, want %q", result.Stages, want)
			}
			if got := strings.Join(result.Causes, " "); got != tc.cause {
				t.Errorf("causes = %q, want %q", got, tc.cause)
			}
			if got := keys(result.Findings); !slices.Equal(got, tc.findings) {
				t.Errorf("findings = %+v, want %q", result.Findings, tc.findings)
			}
		})
	}
}

// Restarting configures the plugin again, which must not restart it once more.
func TestRestartIsNotRepeated(t *testing.T) {
	conn, err := grpc.NewClient("unix:"+filepath.Join(t.TempDir(), "gone"), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	launched := 0
	p := &Plugin{service: "/tfplugin6.Provider/", conn: conn, config: []byte{}, client: hcplugin.NewClient(&hcplugin.ClientConfig{Cmd: exec.Command("unused")})}
	p.launch = func() error {
		if launched++; launched > 3 {
			return errors.New("too many restarts")
		}
		return nil
	}
	if _, err := p.call("ValidateResourceConfig", nil); err == nil || launched != 1 {
		t.Errorf("error = %v after %d restarts", err, launched)
	}
}

// A value that no configuration keeps excuses only the change in the plan.
func TestEmptyValueWithoutConfiguration(t *testing.T) {
	note := &configschema.Attribute{Type: cty.String, Optional: true}
	block := &configschema.Block{Attributes: map[string]*configschema.Attribute{"id": legacyID, "name": {Type: cty.String, Required: true}, "note": note}}
	isEmpty := func(value cty.Value) bool { return value != cty.NilVal && !value.IsNull() && value.AsString() == "" }
	typ := fakeType{block: block, validate: func(cty.Value) []Problem { return nil }, plan: func(prior, proposed map[string]cty.Value) (bool, error) {
		if prior == nil {
			proposed["id"] = cty.UnknownVal(cty.String)
		} else if isEmpty(prior["note"]) {
			proposed["note"] = cty.StringVal("default")
		}
		return false, nil
	}}
	for title, tc := range map[string]struct {
		hook   func(*fakeService)
		stage  string
		reason string
	}{
		"change": {hook: func(*fakeService) {}},
		"configuration that cannot be read": {
			hook: func(s *fakeService) {
				if note, set := s.Resources[0].InstanceState.Attributes["note"]; set && note == "" {
					s.Resources[0].Item["missing"] = "x"
				}
			}, stage: stageValid, reason: "with an empty note: the configuration is not valid",
		},
	} {
		t.Run(title, func(t *testing.T) {
			result := checkService(t, typ, &fakeService{hook: func(s *fakeService) error { tc.hook(s); return nil }})
			want := make(Stages)
			if tc.stage != "" {
				want.stop(tc.stage, tc.reason)
			}
			if !maps.Equal(result.Stages, want) || tc.stage == "" && !slices.Equal(result.Unkept, []string{"note"}) {
				t.Errorf("stages = %q, unkept = %q, want %q", result.Stages, result.Unkept, want)
			}
		})
	}
}

// Another untested variant must not hide a crash.
func TestCrashesAreListed(t *testing.T) {
	size := configschema.Block{Attributes: map[string]*configschema.Attribute{"size": {Type: cty.Number, Required: true}}}
	block := &configschema.Block{Attributes: map[string]*configschema.Attribute{"id": legacyID, "name": {Type: cty.String, Required: true}},
		BlockTypes: map[string]*configschema.NestedBlock{"api": {Nesting: configschema.NestingList, Block: size}, "broken": {Nesting: configschema.NestingList, Block: size}}}
	has := func(object map[string]cty.Value, name string) bool {
		return object[name] != cty.NilVal && !object[name].IsNull() && object[name].LengthInt() != 0
	}
	result := checkService(t, fakeType{block: block, validate: func(cty.Value) []Problem { return nil }, plan: func(_, proposed map[string]cty.Value) (bool, error) {
		switch {
		case has(proposed, "broken"):
			return false, status.Error(codes.Unavailable, "dial unix /tmp/plugin1: connect: connection refused")
		case has(proposed, "api"):
			return false, refusal{{Message: "dial tcp: connection refused"}}
		}
		return false, nil
	}}, &fakeService{hook: func(*fakeService) error { return nil }})
	if want := []string{"plan with broken"}; !slices.Equal(result.Crashes, want) {
		t.Errorf("crashes = %q, want %q; stages = %q", result.Crashes, want, result.Stages)
	}
}

// Discovery decides which empty values an import writes.
func TestEmptyValueRulesOfDiscovery(t *testing.T) {
	block := &configschema.Block{Attributes: map[string]*configschema.Attribute{"id": legacyID, "name": {Type: cty.String, Required: true}, "note": {Type: cty.String, Optional: true}}}
	typ := fakeType{block: block, validate: func(cty.Value) []Problem { return nil }, plan: func(prior, proposed map[string]cty.Value) (bool, error) {
		switch {
		case prior == nil:
			proposed["id"] = cty.UnknownVal(cty.String)
		case proposed["note"].IsNull():
			proposed["note"] = prior["note"]
		case proposed["note"].AsString() == "":
			proposed["note"] = cty.StringVal("default")
		}
		return false, nil
	}}
	for _, rules := range [][]string{nil, {"^note$"}} {
		checker := &Checker{Plugin: startFake(t, map[string]fakeType{"example_thing": typ}), Provider: "example", Discovery: Discovery{Rules: map[string][]Rules{"example_thing": {{Empty: rules}}}}}
		result := checker.Check("example_thing")
		if _, changes := result.Stages[stageStable]; changes != (rules != nil) {
			t.Errorf("rules %q: stages = %q", rules, result.Stages)
		}
	}
}

// Discovery can give one of several sets of rules to an object.
func TestAlternativeRulesOfDiscovery(t *testing.T) {
	text := &configschema.Attribute{Type: cty.String, Optional: true}
	typ := fakeType{
		block: &configschema.Block{Attributes: map[string]*configschema.Attribute{"id": legacyID, "name": text}},
		validate: func(config cty.Value) []Problem {
			if config.GetAttr("name").IsNull() {
				return []Problem{{Path: []string{"name"}, Message: "name is needed"}}
			}
			return nil
		},
		plan: func(prior, proposed map[string]cty.Value) (bool, error) {
			if prior == nil {
				proposed["id"] = cty.UnknownVal(cty.String)
				return false, nil
			}
			return !proposed["name"].RawEquals(prior["name"]), nil
		},
	}
	ignored, null := Rules{Ignore: []string{"^name$"}}, json.RawMessage("null")
	for name, tc := range map[string]struct {
		rules         []Rules
		stage, reason string // the first one that does not pass
		assumed       []string
	}{
		"no effect":        {rules: []Rules{{Ignore: []string{"^note$"}}, {}}},
		"one breaks it":    {rules: []Rules{ignored, {}}, stage: stageValid, reason: "untested: discovery decides about some arguments, and it does not run here"},
		"all break it":     {rules: []Rules{ignored, {Ignore: []string{"^name$", "^note$"}}}, stage: stageValid, reason: "the provider does not accept the configuration: name is needed"},
		"restored":         {rules: []Rules{{Ignore: ignored.Ignore, Fields: map[string]json.RawMessage{"name": null}}}, assumed: []string{"name"}},
		"constant":         {rules: []Rules{{Fields: map[string]json.RawMessage{"name": json.RawMessage(`"other"`)}}}, stage: stageStable, reason: "replace name"},
		"irrelevant rules": {rules: []Rules{{Empty: []string{"^missing$"}}, {}}},
	} {
		t.Run(name, func(t *testing.T) {
			checker := &Checker{
				Plugin: startFake(t, map[string]fakeType{"example_thing": typ}), Provider: "example", Discovery: Discovery{Rules: map[string][]Rules{"example_thing": tc.rules}},
				Owners: map[string][]string{"example_thing": {"things"}},
				Services: func() map[string]terraformutils.ServiceGenerator {
					return map[string]terraformutils.ServiceGenerator{"things": &fakeService{hook: func(*fakeService) error { return nil }}}
				},
			}
			result, want := checker.Check("example_thing"), make(Stages)
			if tc.stage != "" {
				want.stop(tc.stage, tc.reason)
			}
			if !maps.Equal(result.Stages, want) {
				t.Errorf("stages = %q, want %q", result.Stages, want)
			}
			if faulty := tc.stage != "" && !strings.HasPrefix(tc.reason, untested); faulty != (len(result.Findings) != 0) {
				t.Errorf("findings = %+v", result.Findings)
			}
			if !slices.Equal(result.Assumed, tc.assumed) {
				t.Errorf("assumed = %q, want %q", result.Assumed, tc.assumed)
			}
		})
	}
}

// The provider names each reason with a path into lists, maps and sets.
func TestReasonsToReplace(t *testing.T) {
	step := func(number protowire.Number, value string) []byte {
		return appendBytes(nil, 1, appendBytes(nil, number, []byte(value)))
	}
	index := func(n uint64) []byte {
		return appendBytes(nil, 1, protowire.AppendVarint(protowire.AppendTag(nil, 3, protowire.VarintType), n))
	}
	disk := func(name string) cty.Value { return cty.ObjectVal(map[string]cty.Value{"name": cty.StringVal(name)}) }
	object := func(label string, size cty.Value, disks ...cty.Value) cty.Value {
		return cty.ObjectVal(map[string]cty.Value{
			"tags": cty.MapVal(map[string]cty.Value{"team": cty.StringVal(label), "env": cty.StringVal("test")}), "disk": cty.ListVal(disks), "size": size, "secret": cty.NullVal(cty.String),
		})
	}
	before, after := object("a", cty.Zero, disk("x"), disk("y")), object("b", cty.UnknownVal(cty.Number), disk("x"))
	block := &configschema.Block{
		Attributes: map[string]*configschema.Attribute{"tags": {Type: cty.Map(cty.String)}, "secret": {Type: cty.String, WriteOnly: true}},
		BlockTypes: map[string]*configschema.NestedBlock{"disk": {Block: configschema.Block{Attributes: map[string]*configschema.Attribute{"name": {Type: cty.String}, "key": {Type: cty.String, WriteOnly: true}}}}},
	}
	for name, tc := range map[string]struct {
		path                   []byte
		counts, hidden, absent bool
	}{
		"changed entry":    {path: slices.Concat(step(1, "tags"), step(2, "team")), counts: true},
		"same entry":       {path: slices.Concat(step(1, "tags"), step(2, "env"))},
		"whole map":        {path: step(1, "tags"), counts: true},
		"same block":       {path: slices.Concat(step(1, "disk"), index(0), step(1, "name"))},
		"removed block":    {path: slices.Concat(step(1, "disk"), index(1), step(1, "name")), counts: true},
		"no such block":    {path: slices.Concat(step(1, "disk"), index(7)), absent: true},
		"unknown":          {path: step(1, "size"), counts: true},
		"write-only":       {path: step(1, "secret"), hidden: true},
		"write-only block": {path: slices.Concat(step(1, "disk"), index(0), step(1, "key")), hidden: true, absent: true},
	} {
		path := attributePath(tc.path)
		if counts, err := replaces(before, after, path); counts != tc.counts || (err != nil) != tc.absent {
			t.Errorf("%s: %t, %v", name, counts, err)
		}
		if got := writeOnly(block, path); got != tc.hidden {
			t.Errorf("%s: write-only %t", name, got)
		}
	}
}
