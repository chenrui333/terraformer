// SPDX-License-Identifier: Apache-2.0

package terraformutils

import (
	"bytes"
	"log"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

func TestSkipResource(t *testing.T) {
	for _, tc := range []struct {
		filters         []string
		refused, logged bool
	}{
		{nil, false, true},
		{[]string{"image=other"}, false, false},
		{[]string{"image=other:public"}, true, false},
		{[]string{"Name=id;Value=public"}, true, false},
		{[]string{"image=public", "image=other"}, false, false},
		{[]string{"volume=public"}, false, true},
		{[]string{"Type=image;Name=label;Value=public"}, false, true},
	} {
		t.Run(strings.Join(tc.filters, " "), func(t *testing.T) {
			s := Service{ProviderName: "example"}
			if err := s.ParseFilters(tc.filters); err != nil {
				t.Fatal(err)
			}
			var output bytes.Buffer
			defer log.SetOutput(log.Writer())
			log.SetOutput(&output)
			err := s.SkipResource("example_image", "public", "someone else owns it")
			// The command line prints only guidance about a failed discovery.
			if shown := err != nil && strings.Contains(importreport.ProviderFailure("discovery", err).Error(), `cannot import example_image "public"`); shown != tc.refused || err != nil != tc.refused {
				t.Errorf("error = %v, want refusal %t", err, tc.refused)
			}
			if logged := strings.Contains(output.String(), `Skipping example_image "public"`); logged != tc.logged {
				t.Errorf("log = %q, want a message %t", output.String(), tc.logged)
			}
		})
	}
}

// An exact request must also be refused if the provider replaced the ID.
func TestSkipRefreshed(t *testing.T) {
	for _, tc := range []struct {
		filter  string
		refused bool
	}{{"", false}, {"stream=logs", true}, {"bucket=logs", false}, {"Type=stream;Name=region;Value=a", false}} {
		s := Service{ProviderName: "example"}
		if tc.filter != "" {
			if err := s.ParseFilters([]string{tc.filter}); err != nil {
				t.Fatal(err)
			}
		}
		for id, item := range map[string]map[string]any{
			"arn:secret": {"output": []any{map[string]any{"token": "${canary}"}}},
			"arn:empty":  {"output": []any{map[string]any{"token": ""}}},
			"arn:other":  {"name": "a"},
		} {
			r := NewSimpleResource(id, id, "example_stream", "example", nil)
			r.Item = item
			s.Resources = append(s.Resources, r)
		}
		other := NewSimpleResource("b", "b", "example_bucket", "example", nil)
		other.Item = map[string]any{"output": []any{map[string]any{"token": "canary"}}}
		s.Resources = append(s.Resources, other)
		err := s.SkipRefreshed("example_stream", "it has a token", HoldsAny("output.token"))
		if (err != nil) != tc.refused {
			t.Errorf("filter %q: error = %v, want refusal %t", tc.filter, err, tc.refused)
		}
		if tc.refused {
			continue
		}
		if len(s.Resources) != 3 {
			t.Errorf("filter %q: kept %d resources, want 3", tc.filter, len(s.Resources))
		}
		for _, r := range s.Resources {
			if r.InstanceState.ID == "arn:secret" {
				t.Errorf("filter %q: kept the resource with a token", tc.filter)
			}
		}
	}
}
