// SPDX-License-Identifier: Apache-2.0

package statecompat

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestReadDiscovery(t *testing.T) {
	const header = `package a
const vpc = "x_vpc"
var rules = []string{"tags."}
`
	for name, tc := range map[string]struct{ source, rules, unclear string }{
		"constructors": {
			source: `func a() { NewSimpleResource("a", "a", vpc, "x", rules) }
func b() { NewResource("a", "a", "x_one", "x", nil, append(slices.Clone(rules), "^b$"), nil) }`,
			rules: `{"x_one":[{"empty":["tags.","^b$"]}],"x_vpc":[{"empty":["tags."]}]}`,
		},
		"two sets of rules": {
			source: `func a() { NewSimpleResource("a", "a", vpc, "x", rules); NewSimpleResource("a", "a", vpc, "x", nil) }`,
			rules:  `{"x_vpc":[{"empty":["tags."]},{}]}`,
		},
		"ignored keys": {
			source: `func a() R { r := NewSimpleResource("a", "a", vpc, "x", nil); r.IgnoreKeys = append(r.IgnoreKeys, "^b$", "^c$"); return r }`,
			rules:  `{"x_vpc":[{"ignore":["^b$","^c$"]}]}`,
		},
		"condition": {
			source: `func a() { r := NewSimpleResource("a", "a", vpc, "x", nil); if b { r.IgnoreKeys = append(r.IgnoreKeys, "^b$") }; use(r) }`,
			rules:  `{"x_vpc":[{"ignore":["^b$"]},{}]}`,
		},
		"early return": {
			source: `func a() R { r := NewSimpleResource("a", "a", vpc, "x", nil); if b { return r }; r.IgnoreKeys = []string{"^b$"}; return r }`,
			rules:  `{"x_vpc":[{"ignore":["^b$"]},{}]}`,
		},
		"change by the caller": {
			source: `func build(id string) (terraformutils.Resource, bool) { return NewSimpleResource(id, id, vpc, "x", nil), true }
func a() { if r, ok := build("a"); ok { r.IgnoreKeys = append(r.IgnoreKeys, "^b$"); use(r) } }`,
			rules: `{"x_vpc":[{"ignore":["^b$"]}]}`,
		},
		"change after a check": {
			source: `func build(id string) (terraformutils.Resource, bool) { return NewSimpleResource(id, id, vpc, "x", nil), true }
func a() { r, ok := build("a"); if ok { r.IgnoreKeys = append(r.IgnoreKeys, "^b$"); use(r) } }`,
			rules: `{"x_vpc":[{"ignore":["^b$"]}]}`,
		},
		"change by a function": {
			source: `func a() { r := NewSimpleResource("a", "a", vpc, "x", nil); mark(&r, "^b$") }
func mark(r *R, key string) { r.IgnoreKeys = append(r.IgnoreKeys, key) }`,
			rules: `{"x_vpc":[{"ignore":["^b$"]}]}`,
		},
		"parameters": {
			source: `func (g *G) add(kind string, ignore ...string) { r := NewSimpleResource("a", "a", kind, "x", nil); r.IgnoreKeys = ignore }
func (g *G) a() { g.add(vpc); g.add("x_one", "^b$") }
func (h *H) add(kind string, other bool) {}
func (h *H) b() { h.add("x_two", true) }`,
			rules: `{"x_one":[{"ignore":["^b$"]}],"x_vpc":[{}]}`,
		},
		"same name in another branch": {
			source: `func a() { if b { r := NewSimpleResource("a", "a", vpc, "x", nil); use(r) } else { r := NewSimpleResource("a", "a", "x_one", "x", nil); r.IgnoreKeys = []string{"^b$"} } }`,
			rules:  `{"x_one":[{"ignore":["^b$"]}],"x_vpc":[{}]}`,
		},
		"loop over types": {
			source: `func a() { for _, kind := range []string{"x_one", "x_two"} { NewSimpleResource("a", "a", kind, "x", rules) } }`,
			rules:  `{"x_one":[{"empty":["tags."]}],"x_two":[{"empty":["tags."]}],"x_vpc":[{"empty":["tags."]}]}`,
		},
		"fields": {
			source: `func a() { NewResource("a", "a", vpc, "x", nil, nil, map[string]any{"b": false, "c": "${x_one.a.id}", "d": id, "e": "text"}) }`,
			rules:  `{"x_vpc":[{"fields":{"b":false,"c":null,"d":null,"e":"text"}}]}`,
		},
		"fields of a variable": {
			source: `func a() { more := map[string]any{"b": id}; if c != "" { more["c"] = c }; NewResource("a", "a", vpc, "x", nil, nil, more) }`,
			rules:  `{"x_vpc":[{"fields":{"b":null,"c":null}},{"fields":{"b":null}}]}`,
		},
		"fields of a function": {
			source: `func a() { NewResource("a", "a", vpc, "x", nil, nil, more(b)) }
func more(b bool) map[string]any { if b { return map[string]any{"b": 1, "c": 2} }; return map[string]any{"b": 1} }`,
			rules: `{"x_vpc":[{"fields":{"b":1,"c":2}},{"fields":{"b":1}}]}`,
		},
		"later field": {
			source: `func a() { r := NewSimpleResource("a", "a", vpc, "x", nil); r.AdditionalFields["b"] = "${x_one." + name + ".id}" }`,
			rules:  `{"x_vpc":[{"fields":{"b":null}}]}`,
		},
		"loop over all resources": {
			source: `func a(g *G) { g.Resources = append(g.Resources, NewSimpleResource("a", "a", vpc, "x", nil)); for i := range g.Resources { r := &g.Resources[i]; if r.Type == vpc { r.IgnoreKeys = append(r.IgnoreKeys, "^b$") } } }`,
			rules:  `{"x_vpc":[{"ignore":["^b$"]},{}]}`,
		},
		"hook": {
			source: `func (g *G) InitResources() { NewSimpleResource("a", "a", vpc, "x", nil) }
func (g *G) PostConvertHook() { change(g) }
func change(g *G) { g.Resources[0].IgnoreKeys = nil; _ = vpc }`,
			rules: `{"x_vpc":[{}]}`,
		},
		"values of a condition": {
			source: `func (g *G) add(kind string) { allow := rules; if kind == vpc { allow = append([]string{"^b$"}, allow...) }; NewSimpleResource("a", "a", kind, "x", allow) }
func (g *G) a() { g.add(vpc) }`,
			rules: `{"x_vpc":[{"empty":["^b$","tags."]},{"empty":["tags."]}]}`,
		},
		"values of a struct": {
			source: `func add(c config) { NewSimpleResource("a", "a", c.kind, "x", c.allow) }
func a() { add(config{kind: vpc, allow: rules}); add(config{kind: "x_one"}) }
func (k *K) b() { kind := k.kind; if kind == "" { kind = "x_two" }; NewSimpleResource("a", "a", kind, "x", k.allow) }
func c() any { return &K{allow: rules} }`,
			rules: `{"x_one":[{}],"x_two":[{"empty":["tags."]}],"x_vpc":[{"empty":["tags."]}]}`,
		},
		"default of a parameter": {
			source: `func add(kind string, more map[string]any) { if more == nil { more = map[string]any{} }; seed("b", more); NewResource("a", "a", kind, "x", nil, nil, more) }
func seed(key string, more map[string]any) {}
func a() { add(vpc, nil); add("x_one", map[string]any{"c": 1}) }`,
			rules: `{"x_one":[{"fields":{"c":1}},{}],"x_vpc":[{}]}`,
		},
		"field from a function": {
			source: `func a() { more := map[string]any{}; seed("b", more); NewResource("a", "a", vpc, "x", nil, nil, more) }
func seed(key string, more map[string]any) { more[key] = 1 }`,
			rules: `{"x_vpc":[{"fields":{"b":null}},{}]}`,
		},
		"formatted type": {
			source: `func a() { add("vpc"); add("one") }
func add(name string) { NewSimpleResource("a", "a", fmt.Sprintf("x_%s", name), "x", rules) }`,
			rules: `{"x_one":[{"empty":["tags."]}],"x_vpc":[{"empty":["tags."]}]}`,
		},
		"copy of a map": {
			source: `func a() { seeds := map[string]string{"b": id, "c": "d"}; more := map[string]any{}; for key, value := range seeds { more[key] = value }; NewResource("a", "a", vpc, "x", seeds, nil, more) }`,
			rules:  `{"x_vpc":[{"fields":{"b":null,"c":null}},{"fields":{"b":null}},{"fields":{"c":null}},{}]}`,
		},
		"type that the source does not name": {
			source: `func add(typ string) { NewSimpleResource("a", "a", typ, "x", rules) }
func a() { NewSimpleResource("a", "a", vpc, "x", nil); add("x_" + load()) }`,
			rules: `{"x_one":[{"empty":["tags."]}],"x_two":[{"empty":["tags."]}],"x_vpc":[{"empty":["tags."]},{}]}`,
		},
		"independent fields": {
			source: `func a() { more := map[string]any{}; if c { more["b"] = 1 }; if d { more["c"] = 2 }; NewResource("a", "a", vpc, "x", nil, nil, more) }`,
			rules:  `{"x_vpc":[{"fields":{"b":1,"c":2}},{"fields":{"b":1}},{"fields":{"c":2}},{}]}`,
		},
		"too many fields": {
			source: `func a() { more := map[string]any{}; if c { more["a"], more["b"], more["c"], more["d"], more["e"] = 1, 1, 1, 1, 1 }; NewResource("a", "a", vpc, "x", nil, nil, more) }`,
			rules:  `{}`, unclear: `{"x_vpc":"too many conditions"}`,
		},
		"unknown values": {
			source: `func a() { NewSimpleResource("a", "a", vpc, "x", load()); r := NewSimpleResource("a", "a", "x_one", "x", nil); r.IgnoreKeys = names }
func b() { more := map[string]any{}; more[key] = 1; NewResource("a", "a", "x_two", "x", nil, nil, more) }`,
			rules: `{}`, unclear: `{"x_one":"the source does not show the value","x_two":"the source does not show the value","x_vpc":"the source does not show the value"}`,
		},
		"too many conditions": {
			source: `func a() { r := NewSimpleResource("a", "a", vpc, "x", nil); if b { r.IgnoreKeys = nil }; if c { r.IgnoreKeys = nil }; if d { r.IgnoreKeys = nil }; if e { r.IgnoreKeys = nil } }`,
			rules:  `{}`, unclear: `{"x_vpc":"too many conditions"}`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			directory := t.TempDir()
			if err := os.WriteFile(filepath.Join(directory, "a.go"), []byte(header+tc.source), 0o600); err != nil {
				t.Fatal(err)
			}
			found, err := ReadDiscovery(directory, []string{"x_vpc", "x_one", "x_two"})
			if err != nil {
				t.Fatal(err)
			}
			if tc.unclear == "" {
				tc.unclear = "{}"
			}
			for want, got := range map[string]any{tc.rules: found.Rules, tc.unclear: found.Unclear} {
				if text, err := json.Marshal(got); err != nil || string(text) != want {
					t.Errorf("got  %s (%v)\nwant %s", text, err, want)
				}
			}
		})
	}
}
