// SPDX-License-Identifier: Apache-2.0

// Package schematest checks output and Go types against the JSON Schemas in
// docs/schemas. Only tests import it.
package schematest

import (
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
)

type object = map[string]any

// Schema checks the JSON Schema keywords that docs/schemas uses. An unknown
// keyword is an error, so that the tests cannot skip a rule silently.
type Schema struct {
	Root object
	// Open lists report properties that the schema does not describe.
	Open bool
	// As names the type whose encoding a type with its own marshaler has.
	As map[reflect.Type]reflect.Type
}

// Read loads a schema file.
func Read(t testing.TB, path string) Schema {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var root object
	if err := json.Unmarshal(data, &root); err != nil {
		t.Fatal(err)
	}
	return Schema{Root: root}
}

func (s Schema) resolve(rule object) object {
	ref, ok := rule["$ref"].(string)
	if !ok {
		return rule
	}
	return s.Root["$defs"].(object)[strings.TrimPrefix(ref, "#/$defs/")].(object)
}

// Validate returns the problems of a JSON document.
func (s Schema) Validate(data string) []string {
	var value any
	if err := json.Unmarshal([]byte(data), &value); err != nil {
		return []string{err.Error()}
	}
	return s.check(s.Root, value, "$")
}

func kindOf(value any) string {
	switch v := value.(type) {
	case nil:
		return "null"
	case string:
		return "string"
	case bool:
		return "boolean"
	case []any:
		return "array"
	case object:
		return "object"
	case float64:
		if v == math.Trunc(v) {
			return "integer"
		}
	}
	return "number"
}

func (s Schema) check(rule object, value any, at string) []string {
	var problems []string
	fail := func(format string, args ...any) { problems = append(problems, at+": "+fmt.Sprintf(format, args...)) }
	matches := func(rule any) bool { return len(Schema{Root: s.Root}.check(rule.(object), value, at)) == 0 }
	list, _ := value.([]any)
	fields, _ := value.(object)
	text, isText := value.(string)
	number, isNumber := value.(float64)
	for _, keyword := range slices.Sorted(maps.Keys(rule)) {
		want := rule[keyword]
		switch keyword {
		case "$schema", "title", "description", "$defs", "then":
		case "$ref":
			problems = append(problems, s.check(s.resolve(rule), value, at)...)
		case "type":
			if kindOf(value) != want {
				fail("is %s, not %v", kindOf(value), want)
			}
		case "const":
			if !reflect.DeepEqual(value, want) {
				fail("%v is not %v", value, want)
			}
		case "enum":
			if !slices.ContainsFunc(want.([]any), func(v any) bool { return reflect.DeepEqual(v, value) }) {
				fail("unexpected %v", value)
			}
		case "pattern":
			if isText && !regexp.MustCompile(want.(string)).MatchString(text) {
				fail("%q does not match %v", text, want)
			}
		case "minLength":
			if isText && float64(len(text)) < want.(float64) {
				fail("too short")
			}
		case "minimum":
			if isNumber && number < want.(float64) {
				fail("too small")
			}
		case "minItems":
			if list != nil && float64(len(list)) < want.(float64) {
				fail("too few entries")
			}
		case "items":
			for i, v := range list {
				problems = append(problems, s.check(want.(object), v, fmt.Sprintf("%s[%d]", at, i))...)
			}
		case "required":
			for _, key := range want.([]any) {
				if _, ok := fields[key.(string)]; fields != nil && !ok {
					fail("no %v", key)
				}
			}
		case "properties":
			for key, v := range fields {
				if sub, ok := want.(object)[key]; ok {
					problems = append(problems, s.check(sub.(object), v, at+"."+key)...)
				} else if s.Open || rule["additionalProperties"] == false {
					fail("undescribed %s", key)
				}
			}
		case "additionalProperties": // with properties
		case "allOf":
			for _, sub := range want.([]any) {
				problems = append(problems, s.check(sub.(object), value, at)...)
			}
		case "anyOf":
			options := want.([]any)
			if i := slices.IndexFunc(options, matches); i < 0 {
				fail("matches no option")
			} else if s.Open {
				problems = append(problems, s.check(options[i].(object), value, at)...)
			}
		case "not":
			if matches(want) {
				fail("matches an excluded form")
			}
		case "if":
			if matches(want) {
				problems = append(problems, s.check(rule["then"].(object), value, at)...)
			}
		default:
			fail("the test does not implement %s", keyword)
		}
	}
	return problems
}

// Describe compares a Go type with the schema of its encoding.
func (s Schema) Describe(t *testing.T, kind reflect.Type, rule object, at string, optional bool) {
	rule = s.resolve(rule)
	if encoded, ok := s.As[kind]; ok {
		kind = encoded
	}
	if kind.Kind() == reflect.Pointer {
		options, _ := rule["anyOf"].([]any)
		if len(options) != 2 || !reflect.DeepEqual(options[1], object{"type": "null"}) {
			t.Errorf("%s: can be null", at)
			return
		}
		kind, rule = kind.Elem(), s.resolve(options[0].(object))
	}
	want := map[reflect.Kind]string{reflect.Struct: "object", reflect.Slice: "array", reflect.Int: "integer", reflect.String: "string", reflect.Bool: "boolean"}[kind.Kind()]
	var allowed []any
	if values, ok := rule["enum"].([]any); ok {
		allowed = values
	} else if value, ok := rule["const"]; ok {
		allowed = []any{value}
	}
	for _, value := range allowed {
		if kindOf(value) != want {
			t.Errorf("%s: %v is not a %s", at, value, want)
		}
	}
	if allowed == nil && rule["type"] != want {
		t.Errorf("%s: is a %s, but the schema says %v", at, want, rule["type"])
		return
	}
	switch kind.Kind() {
	case reflect.Slice:
		s.Describe(t, kind.Elem(), rule["items"].(object), at+"[]", optional)
	case reflect.Struct:
		properties := rule["properties"].(object)
		var names, always []string
		for i := range kind.NumField() {
			tag, options, _ := strings.Cut(kind.Field(i).Tag.Get("json"), ",")
			if !kind.Field(i).IsExported() || tag == "-" {
				continue
			}
			names = append(names, tag)
			sub, ok := properties[tag].(object)
			// Older reports of the same version do not have a later property.
			required, _ := rule["required"].([]any)
			description, _ := sub["description"].(string)
			if options == "" && (slices.Contains(required, any(tag)) || !strings.HasPrefix(description, "Since v")) {
				always = append(always, tag)
			}
			if ok {
				s.Describe(t, kind.Field(i).Type, sub, at+"."+tag, optional)
			} else {
				t.Errorf("%s: the schema lacks %s", at, tag)
			}
		}
		for name := range properties {
			if !slices.Contains(names, name) {
				t.Errorf("%s: the code has no %s", at, name)
			}
		}
		var required []string
		for _, name := range rule["required"].([]any) {
			required = append(required, name.(string))
		}
		slices.Sort(required)
		slices.Sort(always)
		if !optional && !slices.Equal(required, always) {
			t.Errorf("%s: always written %v, but the schema requires %v", at, always, required)
		}
	}
}
