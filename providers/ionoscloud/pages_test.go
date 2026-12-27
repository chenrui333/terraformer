// SPDX-License-Identifier: Apache-2.0

package ionoscloud

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path"
	"strconv"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

// Every paged collection holds two items on two pages. Reading one page of any
// level loses a parent and everything below it.
func TestEveryPageIsImported(t *testing.T) {
	const item = `{"id":"%[1]s","properties":{"name":"%[1]s","displayName":"%[1]s","username":"%[1]s","zoneName":"%[1]s",` +
		`"type":"%[2]s","ipFailover":[{"ip":"%[1]s","nicUuid":"nic"}],"bootVolume":{"id":"volumes-0"}},` +
		`"entities":{"nics":{"items":[{"id":"nic"}]},"volumes":{"items":[{"id":"volume"}]}}}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		collection := path.Base(r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		if collection == "managedexternally" {
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"httpStatus":404,"messages":[]}`)
			return
		}
		n, kind := 0, ""
		switch collection {
		case "servers":
			kind = "ENTERPRISE"
		case "records":
			kind = "A"
		}
		if r.URL.Query().Get("offset") == "1" || r.URL.Query().Get("pagination.token") == "second" {
			n = 1
		}
		more := ""
		if n == 0 {
			// Only the offset counts. Another origin must not get the token.
			link := `{"next":"https://elsewhere.invalid/?offset=1&limit=1"}`
			more = `,"_links":` + link + `,"links":` + link + `,"pagination":{"token":"second"}`
		}
		_, _ = fmt.Fprintf(w, `{"items":[`+item+`]%[3]s}`, fmt.Sprintf("%s-%d", collection, n), kind, more) // #nosec G705 -- a test server that answers JSON.
	}))
	defer server.Close()
	for service, want := range map[string]int{
		"datacenter": 2, "server": 4, "lan": 4, "ipfailover": 4, "ipblock": 2, "target_group": 2, "user": 2,
		"loadbalancer": 4, "application_loadbalancer": 4, "application_loadbalancer_forwardingrule": 4,
		"networkloadbalancer": 4, "networkloadbalancer_forwardingrule": 4,
		// The server resource contains the last NIC, its last rule and the boot volume.
		"nic": 4, "firewall": 12, "volume": 4,
		"pg_cluster": 2, "pg_database": 4, "pg_user": 4, "certificate": 2, "logging_pipeline": 2,
		"container_registry": 2, "container_registry_token": 4, "dns_zone": 2, "dns_record": 4,
		// These lists have no pages, but their parents do. So do both rules above.
		"natgateway": 2, "s3_key": 2,
	} {
		t.Run(service, func(t *testing.T) {
			p := &IonosCloudProvider{url: server.URL, token: "test"}
			if err := p.InitService(service, false); err != nil {
				t.Fatal(err)
			}
			if err := p.GetService().InitResources(); err != nil {
				t.Fatal(err)
			}
			if got := len(p.GetService().GetResources()); got != want {
				t.Errorf("imported %d objects, want %d", got, want)
			}
		})
	}
}

func listIonos(t *testing.T, service string, body func(offset int) string) (int, error) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, body(offset))
	}))
	defer server.Close()
	p := &IonosCloudProvider{url: server.URL, token: "test"}
	if err := p.InitService(service, false); err != nil {
		t.Fatal(err)
	}
	err := p.GetService().InitResources()
	return len(p.GetService().GetResources()), err
}

// A response without items is not an empty list.
func TestMissingListsReachTheReport(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if path.Base(r.URL.Path) == "users" {
			_, _ = io.WriteString(w, `{"items":[{"id":"a"}]}`)
			return
		}
		_, _ = io.WriteString(w, `{}`)
	}))
	defer server.Close()
	p := &IonosCloudProvider{url: server.URL, token: "test"}
	for service := range p.GetSupportedService() {
		if service == "user" || service == "mongo_cluster" { // the parent, and a service that fails
			continue
		}
		if err := p.InitService(service, false); err != nil {
			t.Fatal(err)
		}
		skips := &importreport.Skips{}
		p.GetService().CollectSkips(skips)
		if err := p.GetService().InitResources(); err != nil {
			t.Errorf("%s: %v", service, err)
		} else if rows := skips.All(); len(rows) == 0 || rows[0].Reason != importreport.ReasonIncompleteDiscovery {
			t.Errorf("%s: counted %v", service, rows)
		}
	}
}

func TestRepeatedPageFails(t *testing.T) {
	full := `{"items":[` + strings.Repeat(`{"id":"a"},`, 99) + `{"id":"a"}]}`
	for name, tt := range map[string]struct{ service, body string }{
		"link":      {"datacenter", `{"items":[{"id":"a"}],"_links":{"next":"/?offset=1"}}`},
		"full page": {"datacenter", full},
		"empty":     {"datacenter", `{"items":[],"_links":{"next":"/?offset=%d"}}`},
		"token":     {"container_registry", `{"items":[{"id":"a"}],"pagination":{"token":"again"}}`},
	} {
		if _, err := listIonos(t, tt.service, func(offset int) string {
			return strings.ReplaceAll(tt.body, "%d", strconv.Itoa(offset+100))
		}); err == nil || !strings.Contains(err.Error(), "pagination") {
			t.Errorf("%s: a repeated page returned %v", name, err)
		}
	}
}

func TestFullPageWithoutLinkContinues(t *testing.T) {
	page := func(first, last int) string {
		var items []string
		for i := first; i < last; i++ {
			items = append(items, fmt.Sprintf(`{"id":"%[1]d","properties":{"name":"%[1]d"}}`, i))
		}
		return `{"items":[` + strings.Join(items, ",") + `]}`
	}
	for name, body := range map[string]func(int) string{
		"paged":                   func(offset int) string { return page(offset, min(offset+100, 150)) },
		"limit and offset unused": func(int) string { return page(0, 150) },
	} {
		if got, err := listIonos(t, "datacenter", body); err != nil || got != 150 {
			t.Errorf("%s: imported %d of 150 data centers: %v", name, got, err)
		}
	}
}
