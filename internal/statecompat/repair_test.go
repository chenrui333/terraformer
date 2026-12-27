// SPDX-License-Identifier: Apache-2.0

package statecompat

import (
	"slices"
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
