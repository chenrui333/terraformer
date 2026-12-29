// SPDX-License-Identifier: Apache-2.0

package digitalocean

import (
	"io"
	"log"
	"slices"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils/importreport"
	"github.com/digitalocean/godo"
)

// The provider finds a certificate by its name and takes the first match.
func TestCertificateIDIsItsName(t *testing.T) {
	defer log.SetOutput(log.Writer())
	log.SetOutput(io.Discard)
	certificates := []godo.Certificate{
		{ID: "892071a0-bb95-49bc-8021-3afd67a210bf", Name: "web-cert-01"},
		{ID: "5d1b1a57-6b1f-4a0e-9b0f-0b0f3a5f3d11", Name: "shared"},
		{ID: "0c8a5a0e-7f7a-4b7e-8f0c-2f1c1f0b7a22", Name: "shared"},
	}
	for _, tc := range []struct {
		filter  string
		skipped int
		refused bool
	}{
		{"", 2, false},
		{"certificate=web-cert-01", 0, false},
		{"digitalocean_certificate=web-cert-01", 0, false},
		{"certificate=shared", 0, true},
		{"digitalocean_certificate=shared", 0, true},
	} {
		t.Run(tc.filter, func(t *testing.T) {
			g := &CertificateGenerator{}
			g.SetProviderName("digitalocean")
			skips := &importreport.Skips{}
			g.CollectSkips(skips)
			if tc.filter != "" {
				if err := g.ParseFilters([]string{tc.filter}); err != nil {
					t.Fatal(err)
				}
			}
			err := g.createResources(certificates)
			if tc.refused {
				if err == nil || !strings.Contains(err.Error(), "several have this one") {
					t.Errorf("error = %v", err)
				}
				return
			}
			if err != nil || len(g.Resources) != 1 {
				t.Fatalf("got %d resources, error = %v", len(g.Resources), err)
			}
			if r := g.Resources[0]; r.InstanceState.ID != "web-cert-01" || r.InstanceInfo.Id != "digitalocean_certificate.tfer--web-cert-01" {
				t.Errorf("ID = %q, address = %q", r.InstanceState.ID, r.InstanceInfo.Id)
			}
			var want []importreport.Skip
			if tc.skipped != 0 {
				want = []importreport.Skip{{Reason: importreport.ReasonUnsupported, Type: "digitalocean_certificate", Objects: tc.skipped}}
			}
			if got := skips.All(); !slices.Equal(got, want) {
				t.Errorf("counted %v, want %v", got, want)
			}
		})
	}
}
