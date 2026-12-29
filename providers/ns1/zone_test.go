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

func TestZoneFilterKeepsNamedZone(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch strings.TrimPrefix(r.URL.Path, "/v1/") {
		case "zones/example.com":
			fmt.Fprint(w, `{"id":"zone-1","zone":"example.com","records":[{"id":"record-1","domain":"www.example.com","type":"A"}]}`)
		case "zones/example.com/www.example.com/A":
			fmt.Fprint(w, `{"id":"record-1","zone":"example.com","domain":"www.example.com","type":"A"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	for _, filter := range []string{"zone=example.com", "Type=zone;Name=id;Value=example.com"} {
		g := &ZoneGenerator{}
		g.SetProviderName("ns1")
		if err := g.ParseFilters([]string{filter}); err != nil {
			t.Fatal(err)
		}
		client := ns1.NewClient(server.Client(), ns1.SetAPIKey("key"), ns1.SetEndpoint(server.URL+"/v1/"))
		if err := g.loadZones(client); err != nil {
			t.Fatal(err)
		}
		g.InitialCleanup()
		if len(g.Resources) != 2 || g.Resources[0].InstanceState.ID != "zone-1" || g.Resources[1].InstanceState.ID != "record-1" {
			t.Errorf("%s: got %d resources, want the zone and its record", filter, len(g.Resources))
		}
	}
}

// A record can be selected in a zone that is not selected itself.
func TestRecordFilterReadsEveryZone(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch path := strings.TrimPrefix(r.URL.Path, "/v1/"); path {
		case "zones":
			fmt.Fprint(w, `[{"id":"zone-1","zone":"one.example"},{"id":"zone-2","zone":"two.example"}]`)
		case "zones/one.example", "zones/two.example":
			name := strings.TrimPrefix(path, "zones/")
			fmt.Fprintf(w, `{"id":"zone","zone":%q,"records":[{"id":"r","domain":%q,"type":"A"}]}`, name, "www."+name)
		case "zones/one.example/www.one.example/A":
			fmt.Fprint(w, `{"id":"record-1","zone":"one.example","domain":"www.one.example","type":"A"}`)
		case "zones/two.example/www.two.example/A":
			fmt.Fprint(w, `{"id":"record-2","zone":"two.example","domain":"www.two.example","type":"A"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	for want, filters := range map[string][]string{
		"zone-1 record-2": {"zone=one.example", "ns1_record=record-2"},
		"record-2":        {"Name=id;Value=record-2"},
	} {
		g := &ZoneGenerator{}
		g.SetProviderName("ns1")
		if err := g.ParseFilters(filters); err != nil {
			t.Fatal(err)
		}
		if err := g.loadZones(ns1.NewClient(server.Client(), ns1.SetAPIKey("key"), ns1.SetEndpoint(server.URL+"/v1/"))); err != nil {
			t.Errorf("%v: %v", filters, err)
			continue
		}
		g.InitialCleanup()
		var ids []string
		for _, r := range g.Resources {
			ids = append(ids, r.InstanceState.ID)
		}
		if got := strings.Join(ids, " "); got != want {
			t.Errorf("%v: got %q, want %q", filters, got, want)
		}
	}
}
