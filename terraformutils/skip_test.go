// SPDX-License-Identifier: Apache-2.0

package terraformutils

import (
	"bytes"
	"log"
	"slices"
	"strings"
	"sync"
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
		{[]string{"example_image=other"}, false, false},
		{[]string{"example_image=other:public"}, true, false},
		{[]string{"Type=example_image;Name=id;Value=public"}, true, false},
		{[]string{"volume=public"}, false, true},
		{[]string{"example_volume=public"}, false, true},
		{[]string{"Type=image;Name=label;Value=public"}, false, true},
	} {
		t.Run(strings.Join(tc.filters, " "), func(t *testing.T) {
			s := Service{ProviderName: "example"}
			if err := s.ParseFilters(tc.filters); err != nil {
				t.Fatal(err)
			}
			skips := &importreport.Skips{}
			s.CollectSkips(skips)
			var output bytes.Buffer
			defer log.SetOutput(log.Writer())
			log.SetOutput(&output)
			err := s.SkipResource(importreport.ReasonOwnership, "example_image", "public", "someone else owns it")
			// The command line prints only guidance about a failed discovery.
			if shown := err != nil && strings.Contains(importreport.ProviderFailure("discovery", err).Error(), `cannot import example_image "public"`); shown != tc.refused || err != nil != tc.refused {
				t.Errorf("error = %v, want refusal %t", err, tc.refused)
			}
			if logged := strings.Contains(output.String(), `Skipping example_image "public"`); logged != tc.logged {
				t.Errorf("log = %q, want a message %t", output.String(), tc.logged)
			}
			want := []importreport.Skip{{Reason: importreport.ReasonOwnership, Type: "example_image", Objects: 1}}
			if !tc.logged {
				want = nil
			}
			if got := skips.All(); !slices.Equal(got, want) {
				t.Errorf("counted %v, want %v", got, want)
			}
			if tc.refused && importreport.ReasonFor(importreport.ProviderFailure("discovery", err), importreport.ReasonInternal) != importreport.ReasonOwnership {
				t.Error("the refusal lost its reason")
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
		err := s.SkipRefreshed(importreport.ReasonCredential, "example_stream", "it has a token", func(r *Resource) bool { return r.InstanceState.ID == "arn:secret" })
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

// Generators pass themselves by value, run concurrently and can exist without
// a collector. Reports are public, so a type that is not one is dropped.
func TestCountSkips(t *testing.T) {
	(&Service{}).CountUnread(importreport.ReasonPermission, "example_image")

	skips := &importreport.Skips{}
	s := Service{ProviderName: "example"}
	s.CollectSkips(skips)
	if err := s.ParseFilters([]string{"image=mine"}); err != nil {
		t.Fatal(err)
	}
	var wait sync.WaitGroup
	for range 8 {
		wait.Go(func() {
			byValue := s
			byValue.CountSkipped(importreport.ReasonCredential, "example_volume", "any")
		})
	}
	wait.Wait()
	s.CountSkipped(importreport.ReasonCredential, "example_image", "other")
	s.CountSkipped(importreport.ReasonCredential, "example_image", "mine")
	s.CountUnread(importreport.ReasonPermission, "Canary Name/with.path")
	want := []importreport.Skip{
		{Reason: importreport.ReasonCredential, Type: "example_image", Objects: 1, Requested: true},
		{Reason: importreport.ReasonCredential, Type: "example_volume", Objects: 8},
		{Reason: importreport.ReasonPermission, Lists: 1},
	}
	if got := skips.All(); !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}
