// SPDX-License-Identifier: Apache-2.0

package adoption

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"math/rand/v2"
	"reflect"
	"strings"
	"testing"

	strict "sigs.k8s.io/json"
)

// The decoder must accept and read the same states as the strict one of
// Kubernetes. It also rejects names that are repeated in values it skips.
func TestDecodeStrictMatchesKubernetes(t *testing.T) {
	const state = `{"version":4,"terraform_version":"1.10.5","serial":18446744073709551615,"lineage":"a","outputs":{"o":{"value":[1,null]}},"check_results":null,"resources":[
		{"module":"module.a","mode":"managed","type":"aws_vpc","name":"main","provider":"provider[\"registry.terraform.io/hashicorp/aws\"]","instances":[{"index_key":0,"attributes":{"id":"vpc-1"}}]}]}`
	const row = `{"index_key":12,"provider":"p","deposed":"0123abcd","status":"tainted","private":"x","schema_version":1,"identity":{"account_id":"1","id":"\u00e9"},"attributes":{"id":"vpc-1","arn":null,"tags":{"a":"b"},"cidr":["x",1.5e3],"region":"us-east-1"}}`
	pieces := []string{`null`, `true`, `-1`, `9223372036854775808`, `1e2`, `1.0`, `"id":"x",`, `"ID":"x",`, `"extra":{},`, `"a":"b","a":"c",`, `{}`, `[]`, `"text"`, `,`, `"\ud800"`, "\"\xff\"", `"version":4,`, `"mode":"data",`, `}`, ` `}
	random := rand.New(rand.NewPCG(1, 2)) //nolint:gosec // Reproducible input.
	accepted := 0
	for i := range 40000 {
		text, target := state, func() any { return new(rawState) }
		var options []json.Options
		known := []strict.StrictOption(nil)
		if i%2 == 0 {
			text, target, known = row, func() any { return new(instance) }, []strict.StrictOption{strict.DisallowDuplicateFields}
		} else {
			options = append(options, json.RejectUnknownMembers(true))
		}
		for range random.IntN(3) {
			from := random.IntN(len(text))
			to := from
			if next := strings.IndexAny(text[from:], `,:{}[]`); next >= 0 && random.IntN(2) == 0 {
				from, to = from+next+1, from+next+1
				if end := strings.IndexAny(text[to:], `,}]`); end >= 0 && random.IntN(2) == 0 {
					to += end
				}
			}
			text = text[:from] + pieces[random.IntN(len(pieces))] + text[to:]
		}
		got, want := target(), target()
		err := decodeStrict([]byte(text), got, options...)
		problems, wantErr := strict.UnmarshalStrict([]byte(text), want, known...)
		ok := wantErr == nil && len(problems) == 0
		if err == nil {
			accepted++
			if !ok || !reflect.DeepEqual(got, want) {
				t.Fatalf("%s: got %+v, want %+v, %v %v", text, got, want, problems, wantErr)
			}
		} else if ok && decodeStrict([]byte(text), target(), append(options, jsontext.AllowDuplicateNames(true))...) != nil {
			t.Fatalf("%s: rejected with %v", text, err)
		}
	}
	if accepted < 5000 {
		t.Errorf("only %d inputs were valid", accepted)
	}
}
