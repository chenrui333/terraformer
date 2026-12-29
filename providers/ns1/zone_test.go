// SPDX-License-Identifier: Apache-2.0

package ns1

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	ns1 "gopkg.in/ns1/ns1-go.v2/rest"
)

// A zone has a name and an ID, and a filter can use both. A record can be
// selected in a zone that is not selected itself.
func TestZoneFilters(t *testing.T) {
	responses := map[string]string{
		"zones":                               `[{"id":"zone-1","zone":"one.example"},{"id":"zone-2","zone":"two.example"}]`,
		"zones/one.example":                   `{"id":"zone-1","zone":"one.example","records":[{"id":"record-1","domain":"www.one.example","type":"A"}]}`,
		"zones/two.example":                   `{"id":"zone-2","zone":"two.example","records":[{"id":"record-2","domain":"www.two.example","type":"A"}]}`,
		"zones/one.example/www.one.example/A": `{"id":"record-1","zone":"one.example","domain":"www.one.example","type":"A"}`,
		"zones/two.example/www.two.example/A": `{"id":"record-2","zone":"two.example","domain":"www.two.example","type":"A"}`,
	}
	const everyRecord = "zones zones/one.example zones/one.example/www.one.example/A zones/two.example zones/two.example/www.two.example/A"
	const one = "zones zones/one.example zones/one.example/www.one.example/A"
	const two = "zones zones/one.example zones/two.example zones/two.example/www.two.example/A"
	for _, tc := range []struct {
		filters      []string
		found, reads string
	}{
		{nil, "zone-1 record-1 zone-2 record-2", everyRecord},
		{[]string{"zone=one.example"}, "zone-1 record-1", one},
		{[]string{"ns1_zone=zone-1"}, "zone-1 record-1", one},
		{[]string{"Type=zone;Name=id;Value=one.example"}, "zone-1 record-1", one},
		{[]string{"zone=one.example:two.example", "zone=zone-1"}, "zone-1 record-1", one},
		{[]string{"zone=one.example", "zone=two.example"}, "", "zones"},
		{[]string{"zone=one.example", "ns1_record=record-2"}, "zone-1 record-2", two},
		{[]string{"Name=id;Value=record-2"}, "record-2", two},
		{[]string{"Name=id;Value=one.example", "ns1_record=record-2"}, "zone-1", "zones"},
	} {
		var reads []string
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			path := strings.TrimPrefix(r.URL.Path, "/v1/")
			reads = append(reads, path)
			if body, ok := responses[path]; ok {
				fmt.Fprint(w, body)
			} else {
				http.NotFound(w, r)
			}
		}))
		g := &ZoneGenerator{}
		g.SetProviderName("ns1")
		if err := g.ParseFilters(tc.filters); err != nil {
			t.Fatal(err)
		}
		err := g.loadZones(ns1.NewClient(server.Client(), ns1.SetAPIKey("key"), ns1.SetEndpoint(server.URL+"/v1/")))
		server.Close()
		if err != nil {
			t.Errorf("%v: %v", tc.filters, err)
			continue
		}
		g.InitialCleanup()
		var ids []string
		for _, r := range g.Resources {
			ids = append(ids, r.InstanceState.ID)
		}
		if got := strings.Join(ids, " "); got != tc.found {
			t.Errorf("%v: found %q, want %q", tc.filters, got, tc.found)
		}
		if got := strings.Join(reads, " "); got != tc.reads {
			t.Errorf("%v: read %q, want %q", tc.filters, got, tc.reads)
		}
	}
}
