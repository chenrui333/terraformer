// SPDX-License-Identifier: Apache-2.0

package statecompat

import (
	"slices"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils/tfcompat/configschema"
	"github.com/zclconf/go-cty/cty"
)

func TestCandidatesFromMessages(t *testing.T) {
	for message, want := range map[string]string{
		`"id" ("example") should match regexp ^[a-fA-F0-9]{8}-4[a-f]{2}-[89abAB][0-9]{3}$`:             "00000000-4aa-8000",
		`"id" ("example") should match regexp ^crn:.+:a\/[0-9a-f]{4}\:\:$`:                             "crn:a:a/0000::",
		`Param value must start with "loopback."`:                                                      "loopback.1",
		`invalid value for storage_location.0.file_path (must end with extension name '.cap')`:         "example.cap",
		`example is not one of the valid domain record types: A, AAAA, CNAME`:                          "AAAA",
		`"example" not a valid value for "type", valid options are: googlecloudfunction, http, lambda`: "http",
	} {
		if got := candidates(cty.String, message); !slices.ContainsFunc(got, func(v cty.Value) bool { return v.RawEquals(cty.StringVal(want)) }) {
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

func TestPathOfNeighbor(t *testing.T) {
	text := &configschema.Attribute{Type: cty.String, Optional: true}
	s := shape{blocks: map[string]*configschema.NestedBlock{"rule": {Nesting: configschema.NestingList, Block: configschema.Block{
		Attributes: map[string]*configschema.Attribute{"model": text, "source": text}}}}}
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
	leaf := shape{attributes: map[string]*configschema.Attribute{"sse_kms": {}, "sse_s3": {}, "size": {}}}
	in := func(name string, s shape) shape {
		return shape{blocks: map[string]*configschema.NestedBlock{name: {Nesting: configschema.NestingList, Block: configschema.Block{Attributes: s.attributes, BlockTypes: s.blocks}}}}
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
