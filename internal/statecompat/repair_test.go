// SPDX-License-Identifier: Apache-2.0

package statecompat

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat/configschema"
	"github.com/zclconf/go-cty/cty"
	"google.golang.org/protobuf/encoding/protowire"
)

func TestCandidatesFromMessages(t *testing.T) {
	for message, want := range map[string]string{
		`"id" ("example") should match regexp ^[a-fA-F0-9]{8}-4[a-f]{2}-[89abAB][0-9]{3}$`:             "aaaaaaaa-4aa-a111",
		`"id" ("example") should match regexp ^crn:.+:a\/[0-9a-f]{4}\:\:$`:                             "crn:a:a/aaaa::",
		`Param value must start with "loopback."`:                                                      "loopback.1",
		`invalid value for storage_location.0.file_path (must end with extension name '.cap')`:         "example.cap",
		`example is not one of the valid domain record types: A, AAAA, CNAME`:                          "AAAA",
		`"example" not a valid value for "type", valid options are: googlecloudfunction, http, lambda`: "http",
		`value must match regular expression '^sg-[0-9a-z]*$', got: example`:                           "sg-",
		`must begin with "arn:aws:"`:                                                                   "arn:aws:example",
		`expected length of name to be in the range (32 - 64), got example`:                            strings.Repeat("a", 32),
		`expected kind to be one of red, green or blue`:                                                "blue",
		`is not a valid format. Expected format: 2006-01-02T15:04:05Z07:00 (RFC3339)`:                  "2030-01-02T03:04:05Z",
		`"asn" must be in the range 64512 to 65534`:                                                    "64512",
	} {
		if got := candidates(cty.String, message, 1); !slices.ContainsFunc(got, func(v cty.Value) bool { return v.RawEquals(cty.StringVal(want)) }) {
			t.Errorf("%s: no %q in %#v", message, want, got)
		}
	}
}

func TestDeadEndOfFirstAlternative(t *testing.T) {
	typ := fakeType{
		block: &configschema.Block{Attributes: map[string]*configschema.Attribute{
			"id": legacyID, "policy": {Type: cty.String, Optional: true}, "records": {Type: cty.String, Optional: true},
		}},
		validate: func(config cty.Value) []Problem {
			switch {
			case !config.GetAttr("policy").IsNull(): // No sample is a policy.
				return []Problem{{Path: []string{"policy", "kind"}, Message: "invalid policy"}}
			case config.GetAttr("records").IsNull():
				message := "one of `policy,records` must be specified"
				return []Problem{{Path: []string{"policy"}, Message: message}, {Path: []string{"records"}, Message: message}}
			}
			return nil
		},
	}
	if result := check(t, typ); len(result.Untested) != 0 {
		t.Errorf("untested = %+v", result.Untested)
	}
}

// Each case needed one rule of the builder: without it the check found no valid
// configuration.
func TestBuilderFindsConfiguration(t *testing.T) {
	text := func(name string) *configschema.Attribute {
		return &configschema.Attribute{Type: cty.String, Required: name != "", Optional: name == ""}
	}
	role := configschema.Block{Attributes: map[string]*configschema.Attribute{"kind": text("kind"), "name": text("name"), "group": text("")}}
	rows := func(config cty.Value, name string) []cty.Value { return config.GetAttr(name).AsValueSlice() }
	for name, tc := range map[string]struct {
		block    *configschema.Block
		validate func(cty.Value) []Problem
	}{
		// Removing the block looked like progress, because it has two problems.
		"required block with its own problems": {
			&configschema.Block{Attributes: map[string]*configschema.Attribute{"id": legacyID}, BlockTypes: map[string]*configschema.NestedBlock{"role": {Nesting: configschema.NestingList, Block: role}}},
			func(config cty.Value) (out []Problem) {
				if len(rows(config, "role")) == 0 {
					return []Problem{{Path: []string{"role"}, Message: "Block role must have a configuration value as the provider has marked it as required"}}
				}
				for _, field := range []string{"kind", "name"} {
					if value := rows(config, "role")[0].GetAttr(field).AsString(); value != "Red" && value != "Blue" {
						out = append(out, Problem{Path: []string{"role", "0", field}, Message: "expected one of: Red, Blue"})
					}
				}
				return out
			},
		},
		"message that names only the value": {
			&configschema.Block{Attributes: map[string]*configschema.Attribute{"id": legacyID, "size": text("size"), "name": text("name")}},
			func(config cty.Value) []Problem {
				if size := config.GetAttr("size").AsString(); size != "0.5" {
					return []Problem{{Message: "value must be float: was " + size}}
				}
				return nil
			},
		},
		"second message with the accepted values": {
			&configschema.Block{Attributes: map[string]*configschema.Attribute{"id": legacyID, "size": text("size")}},
			func(config cty.Value) []Problem {
				switch size := config.GetAttr("size").AsString(); size {
				case "example", "a":
					return []Problem{{Path: []string{"size"}, Message: "not a number"}}
				case "64512":
					return nil
				default:
					return []Problem{{Path: []string{"size"}, Message: "not in the range 64512 to 65534"}}
				}
			},
		},
		"different items of a set": {
			&configschema.Block{Attributes: map[string]*configschema.Attribute{"id": legacyID}, BlockTypes: map[string]*configschema.NestedBlock{"address": {Nesting: configschema.NestingSet,
				Block: configschema.Block{Attributes: map[string]*configschema.Attribute{"subnet": text("subnet")}}}}},
			func(config cty.Value) []Problem {
				if len(rows(config, "address")) < 2 {
					return []Problem{{Path: []string{"address"}, Message: "Attribute address requires 2 item minimum, but config has only 1 declared"}}
				}
				return nil
			},
		},
		// The accepted kind has more problems than the refused one.
		"kind that asks for its settings": {
			&configschema.Block{Attributes: map[string]*configschema.Attribute{"id": legacyID, "kind": text("kind"), "store": text(""), "model": text("")}},
			func(config cty.Value) (out []Problem) {
				if config.GetAttr("kind").AsString() != "VECTOR" {
					return []Problem{{Path: []string{"kind"}, Message: "Given Value: example Valid Values: [VECTOR ]"}}
				}
				for _, name := range []string{"store", "model"} {
					if config.GetAttr(name).IsNull() {
						out = append(out, Problem{Path: []string{name}, Message: name + " is required for this kind"})
					}
				}
				return out
			},
		},
		"problems of a neighbor": {
			&configschema.Block{Attributes: map[string]*configschema.Attribute{"id": legacyID, "target": text("target"), "port": text(""), "protocol": text("")}},
			func(config cty.Value) []Problem {
				for _, name := range []string{"port", "protocol"} {
					if config.GetAttr(name).IsNull() {
						return []Problem{{Path: []string{"target"}, Message: `Attribute "` + name + `" must be specified when "target" is "instance"`}}
					}
				}
				return nil
			},
		},
		"message without a name": {
			&configschema.Block{Attributes: map[string]*configschema.Attribute{"id": legacyID, "label": text("label")}},
			func(config cty.Value) []Problem {
				if !strings.HasPrefix(config.GetAttr("label").AsString(), "tunnel.") {
					return []Problem{{Message: `Param value must start with "tunnel."`}}
				}
				return nil
			},
		},
		// The message about the next argument lists the new value, too.
		"same values for two arguments": {
			&configschema.Block{Attributes: map[string]*configschema.Attribute{"id": legacyID, "start_day": text("start_day"), "end_day": text("end_day")}},
			func(config cty.Value) []Problem {
				for _, name := range []string{"end_day", "start_day"} {
					if config.GetAttr(name).AsString() != "monday" {
						return []Problem{{Message: `invalid value for "` + name + `". valid values are [monday tuesday]`}}
					}
				}
				return nil
			},
		},
		// The wrong argument of this name must not hide the right one.
		"another argument with the same name": {
			&configschema.Block{Attributes: map[string]*configschema.Attribute{"id": legacyID, "kind": text("kind")},
				BlockTypes: map[string]*configschema.NestedBlock{"action": {Nesting: configschema.NestingList, MinItems: 1, Block: role}}},
			func(config cty.Value) []Problem {
				if rows(config, "action")[0].GetAttr("kind").AsString() != "block_ip" {
					return []Problem{{Message: "invalid value for the kind of an action. valid values are [block_ip block_user]"}}
				}
				return nil
			},
		},
		"two arguments that are needed together": {
			&configschema.Block{Attributes: map[string]*configschema.Attribute{"id": legacyID, "kind": text("kind"), "handler": text(""), "runtime": text("")}},
			func(config cty.Value) []Problem {
				if config.GetAttr("handler").IsNull() || config.GetAttr("runtime").IsNull() {
					return []Problem{{Message: "handler and runtime must be set when PackageType is Zip"}}
				}
				return nil
			},
		},
		// The provider asks for the password first, then for a disk instead of it.
		"needed arguments that exclude each other": {
			&configschema.Block{Attributes: map[string]*configschema.Attribute{"id": legacyID, "password": text(""), "disk": text("")}},
			func(config cty.Value) []Problem {
				switch password, disk := !config.GetAttr("password").IsNull(), !config.GetAttr("disk").IsNull(); {
				case !password && !disk:
					return []Problem{{Path: []string{"password"}, Message: `"password" is required`}}
				case !disk:
					return []Problem{{Path: []string{"disk"}, Message: `"disk" is required`}}
				case password:
					return []Problem{{Path: []string{"password"}, Message: `"password": conflicts with disk`}}
				}
				return nil
			},
		},
		"several items with a pattern": {
			&configschema.Block{Attributes: map[string]*configschema.Attribute{"id": legacyID, "subnets": {Type: cty.Set(cty.String), Required: true}}},
			func(config cty.Value) []Problem {
				items := config.GetAttr("subnets").AsValueSlice()
				if len(items) < 2 {
					return []Problem{{Path: []string{"subnets"}, Message: "Attribute subnets set must contain at least 2 elements, got: 1"}}
				}
				for _, item := range items {
					if !strings.HasPrefix(item.AsString(), "subnet-") {
						return []Problem{{Path: []string{"subnets"}, Message: `value must match "^subnet-[0-9a-z]*$"`}}
					}
				}
				return nil
			},
		},
		"key of a map": {
			&configschema.Block{Attributes: map[string]*configschema.Attribute{"id": legacyID, "title": {Type: cty.Map(cty.String), Required: true}}},
			func(config cty.Value) []Problem {
				if config.GetAttr("title").AsValueMap()["en"] == cty.NilVal {
					return []Problem{{Path: []string{"title", "example"}, Message: "Bad language tag"}}
				}
				return nil
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			s := shapeOf(tc.block)
			b := &builder{shape: s, validate: func(config cty.Value) ([]Problem, error) { return tc.validate(config), nil }, learned: newLearned()}
			got, found, err := b.repair(s.minimal())
			if err != nil || len(found) != 0 {
				t.Errorf("%v: %v (%v)", got, found, err)
			}
		})
	}
}

// The provider checks the block only while it plans.
func TestFunctionThatNeedsTwoArguments(t *testing.T) {
	text := &configschema.Attribute{Type: cty.String, Optional: true}
	typ := fakeType{block: &configschema.Block{Attributes: map[string]*configschema.Attribute{"id": legacyID, "handler": text, "runtime": text, "filename": text, "image_uri": text}}}
	typ.validate = func(config cty.Value) (out []Problem) {
		if config.GetAttr("filename").IsNull() == config.GetAttr("image_uri").IsNull() {
			out = append(out, Problem{Path: []string{"filename"}, Message: `Invalid combination of arguments: "filename": one of ` + "`filename,image_uri`" + ` must be specified`})
		}
		if runtime := config.GetAttr("runtime"); !runtime.IsNull() && !strings.HasPrefix(runtime.AsString(), "nodejs") {
			out = append(out, Problem{Path: []string{"runtime"}, Message: `expected runtime to be one of ["nodejs" "nodejs4.3" "java8"], got ` + runtime.AsString()})
		}
		// The provider does not plan this value, so the other error is only hidden.
		if handler := config.GetAttr("handler"); !handler.IsNull() && len(handler.AsString()) > 128 {
			out = append(out, Problem{Path: []string{"handler"}, Message: "expected length of handler to be in the range (1 - 128), got " + handler.AsString()})
		}
		return out
	}
	typ.plan = func(prior, proposed map[string]cty.Value) (bool, error) {
		if prior == nil {
			proposed["id"] = cty.UnknownVal(cty.String)
		}
		if proposed["handler"].IsNull() || proposed["runtime"].IsNull() {
			return false, refusal{{Message: "handler and runtime must be set when PackageType is Zip"}}
		}
		return false, nil
	}
	if result := check(t, typ); result.Stages[stageValid] != "" || slices.ContainsFunc(result.Variants, func(f Finding) bool { return f.Path == "" }) {
		t.Errorf("result = %#v", result)
	}
}

func TestValuesFromTheValidationOfANewArgument(t *testing.T) {
	text := &configschema.Attribute{Type: cty.String, Optional: true}
	s := shapeOf(&configschema.Block{Attributes: map[string]*configschema.Attribute{"id": legacyID, "list_id": text, "threat": text}})
	b := &builder{shape: s, learned: newLearned(), needed: make(map[string]bool), validate: func(config cty.Value) ([]Problem, error) {
		threat := config.GetAttr("threat")
		switch {
		case !threat.IsNull() && threat.AsString() != "TUNNEL":
			return []Problem{{Path: []string{"threat"}, Message: `expected threat to be one of ["TUNNEL"], got ` + threat.AsString()}}, nil
		case threat.IsNull():
			return []Problem{{Message: "threat must be specified", planned: true}}, nil
		}
		return nil, nil
	}}
	next, _, err := b.set(s.minimal(), []Problem{{Message: "threat must be specified", planned: true}}, Problem{Message: "threat must be specified", planned: true}, location{shape: s, name: "threat"})
	if value, _ := next["threat"].(cty.Value); err != nil || value == cty.NilVal || value.AsString() != "TUNNEL" {
		t.Errorf("got %v, %v", next, err)
	}
}

func TestBlockThatNeedsAnArgumentInThePlan(t *testing.T) {
	typ := fakeType{block: &configschema.Block{
		Attributes: map[string]*configschema.Attribute{"id": legacyID, "enabled": {Type: cty.Bool, Optional: true}},
		BlockTypes: map[string]*configschema.NestedBlock{"rules": {Nesting: configschema.NestingList, Block: configschema.Block{
			Attributes: map[string]*configschema.Attribute{"days": {Type: cty.String, Optional: true}}}}},
	}}
	typ.plan = func(_, proposed map[string]cty.Value) (bool, error) {
		if enabled := proposed["enabled"]; proposed["rules"].LengthInt() != 0 && (enabled.IsNull() || !enabled.IsKnown() || enabled.False()) {
			return false, refusal{{Message: "`rules` cannot be set when `enabled` is `false`"}}
		}
		return false, nil
	}
	if result := check(t, typ); len(result.Untested) != 0 || result.Stages["planned"] != "" {
		t.Errorf("result = %#v", result)
	}
}

// The service writes nothing for an object with a credential, so there is
// nothing to plan. All other objects of the type count.
func TestBlockThatTheServiceLeavesOut(t *testing.T) {
	typ := fakeType{block: &configschema.Block{
		Attributes: map[string]*configschema.Attribute{"id": legacyID},
		BlockTypes: map[string]*configschema.NestedBlock{"login": {Nesting: configschema.NestingList, Block: configschema.Block{
			Attributes: map[string]*configschema.Attribute{"user": {Type: cty.String, Required: true}}}}},
	}}
	service := &fakeService{hook: func(s *fakeService) error {
		s.Resources = slices.DeleteFunc(s.Resources, func(r terraformutils.Resource) bool {
			skip := r.InstanceState.Attributes["login.#"] == "1"
			if skip {
				s.CountObjects(importreport.ReasonCredential, "example_thing", 1)
			}
			return skip
		})
		return nil
	}}
	result := checkService(t, typ, service)
	if !slices.Equal(result.Excluded, []string{"login"}) || len(result.Untested) != 0 || result.Stages["planned"] != "" {
		t.Errorf("result = %#v", result)
	}
}

// Only an explicit skip leaves an object out. After an error of a hook, an import
// reports the object as failed.
func TestBlockThatAHookRefuses(t *testing.T) {
	typ := fakeType{block: &configschema.Block{
		Attributes: map[string]*configschema.Attribute{"id": legacyID},
		BlockTypes: map[string]*configschema.NestedBlock{"login": {Nesting: configschema.NestingList, Block: configschema.Block{
			Attributes: map[string]*configschema.Attribute{"user": {Type: cty.String, Required: true}}}}},
	}}
	result := checkService(t, typ, &fakeService{hook: func(s *fakeService) error {
		if s.Resources[0].InstanceState.Attributes["login.#"] == "1" {
			return errors.New("unsupported login with an unsafe credential")
		}
		return nil
	}})
	if len(result.Excluded) != 0 || len(result.Variants) != 1 || result.Variants[0].Cause != causeRefusal || !strings.HasPrefix(result.Stages[stageBuilt], untested) {
		t.Errorf("result = %#v", result)
	}
}

// The provider plans neither configuration for an empty value. That does not say
// that the value is the reason.
func TestEmptyValueThatEachConfigurationRefuses(t *testing.T) {
	typ := fakeType{block: &configschema.Block{Attributes: map[string]*configschema.Attribute{"id": legacyID, "wait": {Type: cty.String, Optional: true}}}}
	typ.plan = func(prior, _ map[string]cty.Value) (bool, error) {
		if prior != nil && !prior["wait"].IsNull() {
			return false, refusal{{Message: "not now"}}
		}
		return false, nil
	}
	result := check(t, typ)
	if len(result.Unkept) != 0 || len(result.Variants) != 1 || result.Variants[0].Path != "wait" || result.Variants[0].Detail != refusesBoth || !strings.HasPrefix(result.Stages[stagePlan], untested) {
		t.Errorf("result = %#v", result)
	}
}

// A value that only a hook reads has no place in the state, so nothing can stand
// for it.
func TestValueOfDiscoveryForAHook(t *testing.T) {
	typ := fakeType{block: &configschema.Block{Attributes: map[string]*configschema.Attribute{"id": legacyID}}, validate: func(cty.Value) []Problem { return nil }}
	for field, want := range map[string]string{"__hidden": untested + "a hook reads what only discovery knows: __hidden", "depends_on": ""} {
		checker := &Checker{
			Plugin: startFake(t, map[string]fakeType{"example_thing": typ}), Provider: "example", Owners: map[string][]string{"example_thing": {"things"}},
			Discovery: Discovery{Rules: map[string][]Rules{"example_thing": {{Fields: map[string]json.RawMessage{field: json.RawMessage("null")}}}}},
			Services: func() map[string]terraformutils.ServiceGenerator {
				return map[string]terraformutils.ServiceGenerator{"things": &fakeService{hook: func(*fakeService) error { return nil }}}
			},
		}
		if got := checker.Check("example_thing").Stages[stagePlan]; got != want {
			t.Errorf("%s: got %q, want %q", field, got, want)
		}
	}
}

// A hook that does not answer still uses its service.
func TestNoOtherRulesAfterATimeout(t *testing.T) {
	old := hookTimeout
	hookTimeout = 50 * time.Millisecond
	release := make(chan struct{})
	defer func() { hookTimeout = old; close(release) }()
	var hooks atomic.Int32
	typ := fakeType{block: &configschema.Block{Attributes: map[string]*configschema.Attribute{"id": legacyID, "name": {Type: cty.String, Optional: true}}}, validate: func(cty.Value) []Problem { return nil }}
	checker := &Checker{
		Plugin: startFake(t, map[string]fakeType{"example_thing": typ}), Provider: "example", Owners: map[string][]string{"example_thing": {"things"}},
		Discovery: Discovery{Rules: map[string][]Rules{"example_thing": {{}, {Ignore: []string{"^name$"}}}}},
		Services: func() map[string]terraformutils.ServiceGenerator {
			return map[string]terraformutils.ServiceGenerator{"things": &fakeService{hook: func(*fakeService) error { hooks.Add(1); <-release; return nil }}}
		},
	}
	result := checker.Check("example_thing")
	if hooks.Load() != 1 || !slices.Equal(result.Causes, []string{causeTimeout}) {
		t.Errorf("%d hooks, causes %v", hooks.Load(), result.Causes)
	}
}

func TestPathOfNeighbor(t *testing.T) {
	text := &configschema.Attribute{Type: cty.String, Optional: true}
	s := shapeOf(&configschema.Block{BlockTypes: map[string]*configschema.NestedBlock{"rule": {Nesting: configschema.NestingList, Block: configschema.Block{
		Attributes: map[string]*configschema.Attribute{"model": text, "source": text}}}}})
	for message, want := range map[string]string{
		"expected model to be one of [A B], got example": "model",
		"expected source to be one of [A B], got model":  "source",
		"not a valid CIDR block":                         "source",
	} {
		if got := s.named(Problem{Path: []string{"rule", "0", "source"}, Message: message}, true); !slices.Equal(got, []string{"rule", "0", want}) {
			t.Errorf("%s: path = %q", message, got)
		}
	}
}

// The old plugin SDK validates neighbors in random order. In deep blocks they
// overwrite the path of each other, so the last name is a random one.
func TestDeepPathsDoNotDependOnTheOrder(t *testing.T) {
	text := &configschema.Attribute{Type: cty.String, Optional: true}
	leaf := shapeOf(&configschema.Block{Attributes: map[string]*configschema.Attribute{"sse_kms": text, "sse_s3": text, "size": text}})
	in := func(name string, s shape) shape {
		return shapeOf(&configschema.Block{BlockTypes: map[string]*configschema.NestedBlock{name: {Nesting: configschema.NestingList, Block: configschema.Block{Attributes: s.attributes, BlockTypes: s.blocks}}}})
	}
	s := in("a", in("b", in("c", leaf)))
	for message, want := range map[string]string{
		`Conflict: "a.0.b.0.c.0.sse_kms": conflicts with a.0.b.0.c.0.sse_s3`: "a.0.b.0.c.0.sse_kms",
		"expected size to be positive":                                       "a.0.b.0.c.0.size",
		"only one of sse_kms and sse_s3":                                     "a.0.b.0.c",
		"not today":                                                          "a.0.b.0.c",
	} {
		for _, last := range []string{"sse_kms", "sse_s3", "size"} {
			got := s.named(Problem{Path: []string{"a", "0", "b", "0", "c", "0", last}, Message: message}, true)
			if strings.Join(got, ".") != want {
				t.Errorf("%s: %s: got %q, want %q", message, last, got, want)
			}
		}
	}
	// The answer of a set has no index.
	if got := s.named(Problem{Path: []string{"a", "0", "b", "c", "0", "sse_s3"}, Message: "expected size"}, true); strings.Join(got, ".") != "a.0.b.c.0.size" {
		t.Errorf("set: got %q", got)
	}
	path := []string{"a", "0", "b", "0", "size"} // The SDK copies this one.
	if got := s.named(Problem{Path: path, Message: "not today"}, true); !slices.Equal(got, path) {
		t.Errorf("got %q", got)
	}
}

func TestPathInMessage(t *testing.T) {
	for message, want := range map[string]string{
		`invalid value for "case[0].action[1].type". valid values are [a b]`: "case.0.action.1.type",
		"cluster[1]: one of a, b must be set":                                "cluster.1",
		"valid values are [a b]":                                             "",
	} {
		diag := appendBytes(protowire.AppendVarint(protowire.AppendTag(nil, 1, protowire.VarintType), 1), 2, []byte(message))
		if got := strings.Join(problems(appendBytes(nil, 1, diag), 1)[0].Path, "."); got != want {
			t.Errorf("%s: got %q", message, got)
		}
	}
}

func TestMessageWithoutItems(t *testing.T) {
	for message, want := range map[string]string{
		`items[Value({"id":"a(b)"})].type: valid: [x y]`: `items[Value()].type: valid: [x y]`,
		`a[Value(1)] and b[Value(2)]`:                    `a[Value()] and b[Value()]`,
		`cut items[Value({"id":`:                         `cut items[Value(`,
		`Value(1)`:                                       `Value(1)`,
	} {
		if got := withoutItems(message); got != want {
			t.Errorf("%s: got %s", message, got)
		}
	}
}
