// SPDX-License-Identifier: Apache-2.0

package statefile

import (
	"encoding/json"
	"maps"
	"strings"
	"testing"
)

// Reading outputs one by one must accept what decoding all of them did.
func TestWalkOutputs(t *testing.T) {
	for _, outputs := range []string{
		`null`, `{}`, `{"a":{"value":[1,{"b":null}],"type":"string"},"b":null}`, `{"a":{},"a":{}}`, `{"\ud800":{}}`,
		`{"a":5}`, `{"a":[]}`, `{"a":"b"}`, `[]`, `"a"`, `5`, `true`, ``, `{`, `{"a"`, `{"a":{}`, `{"a":{},}`, `{a:{}}`,
	} {
		for _, index := range []*Index{nil, {}} {
			want := map[string]struct{}(nil)
			var dst any = new(struct{})
			if index != nil {
				dst = &want
			}
			wantErr := json.NewDecoder(strings.NewReader(outputs)).Decode(dst)
			dec := json.NewDecoder(strings.NewReader(`{"outputs":` + outputs))
			for range 2 {
				if _, err := dec.Token(); err != nil {
					t.Fatal(err)
				}
			}
			err := walkOutputs(dec, index)
			if (err == nil) != (wantErr == nil) {
				t.Errorf("%s: %v, decoder: %v", outputs, err, wantErr)
			}
			if err == nil && index != nil && (!maps.Equal(index.Outputs, want) || (index.Outputs == nil) != (want == nil)) {
				t.Errorf("%s: got %v, want %v", outputs, index.Outputs, want)
			}
		}
	}
}
