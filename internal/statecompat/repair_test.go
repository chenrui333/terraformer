// SPDX-License-Identifier: Apache-2.0

package statecompat

import (
	"slices"
	"testing"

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
