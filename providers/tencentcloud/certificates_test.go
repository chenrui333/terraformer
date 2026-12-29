// SPDX-License-Identifier: Apache-2.0

package tencentcloud

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/internal/credentialtest"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
	"github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/common"
	gaap "github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/gaap/v20180529"
)

// answers stands for the API, so no request leaves the process.
type answers map[string]string

func (a answers) RoundTrip(r *http.Request) (*http.Response, error) {
	action := r.Header.Get("X-TC-Action")
	body, ok := a[action]
	if !ok {
		return nil, fmt.Errorf("unexpected request %q", action)
	}
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
}

// The provider requires the content of a GAAP certificate, but never reads it.
// Another value than the one in state replaces the certificate, so an import
// must not write one.
func TestGAAPCertificatesAreNotImported(t *testing.T) {
	const kind = "tencentcloud_gaap_certificate"
	defer log.SetOutput(log.Writer())
	log.SetOutput(io.Discard)
	for _, tc := range []struct {
		filter  string
		refused bool
		counted int
	}{
		{"", false, 2},
		{"gaap_certificate=cert-a", true, 0},
		{"tencentcloud_gaap_certificate=cert-a", true, 0},
		{"gaap_certificate=cert-c", false, 0},
		{"tencentcloud_gaap_certificate=cert-c", false, 0},
	} {
		t.Run(tc.filter, func(t *testing.T) {
			g := &GaapGenerator{}
			g.SetProviderName("tencentcloud")
			skips := &importreport.Skips{}
			g.CollectSkips(skips)
			if tc.filter != "" {
				if err := g.ParseFilters([]string{tc.filter}); err != nil {
					t.Fatal(err)
				}
			}
			client, err := gaap.NewClient(common.NewCredential("id", "key"), "ap-guangzhou", NewTencentCloudClientProfile())
			if err != nil {
				t.Fatal(err)
			}
			client.WithHttpTransport(answers{"DescribeCertificates": `{"Response": {"RequestId": "1", "TotalCount": 2, "CertificateSet": [
				{"CertificateId": "cert-a", "CertificateAlias": "a", "CertificateType": 2}, {"CertificateId": "cert-b", "CertificateAlias": "b", "CertificateType": 1}]}}`})
			err = g.loadCertificate(client)
			if tc.refused != (err != nil) || err != nil && !strings.Contains(err.Error(), `cannot import `+kind+` "cert-a"`) {
				t.Fatalf("error = %v, want a refusal %t", err, tc.refused)
			}
			if len(g.Resources) != 0 {
				t.Errorf("imported %d certificates", len(g.Resources))
			}
			want := []importreport.Skip(nil)
			if tc.counted != 0 {
				want = []importreport.Skip{{Reason: importreport.ReasonUnsupported, Type: kind, Objects: tc.counted}}
			}
			if got := skips.All(); !slices.Equal(got, want) {
				t.Errorf("counted %v, want %v", got, want)
			}
		})
	}
}

// An import, a saved plan and a filter must treat a domain in the same way,
// whichever part of a saved plan has the certificate.
func TestCDNCertificates(t *testing.T) {
	const kind, domain = "tencentcloud_cdn_domain", "cdn.example.com"
	defer log.SetOutput(log.Writer())
	log.SetOutput(io.Discard)
	type block = map[string]any
	for _, tc := range []struct {
		name  string
		https map[string]any
		kept  bool
	}{
		{"off", map[string]any{"https_switch": "off", "verify_client": "off"}, true},
		{"server certificate", map[string]any{"https_switch": "on", "verify_client": "off", "server_certificate_config": []any{block{"certificate_id": "cert-a", "message": "shop"}}}, true},
		{"server certificate without an ID", map[string]any{"https_switch": "on", "server_certificate_config": []any{block{"certificate_name": "shop"}}}, false},
		{"server certificate with its key", map[string]any{"https_switch": "on", "server_certificate_config": []any{block{"certificate_id": "cert-a", "private_key": "hunter2"}}}, false},
		{"unknown server certificate", map[string]any{"https_switch": "on"}, false},
		{"client certificate", map[string]any{"https_switch": "off", "client_certificate_config": []any{block{"certificate_name": "ca", "certificate_content": ""}}}, false},
		// The provider reads the block only if the certificate has a name.
		{"verification with an unknown certificate", map[string]any{"https_switch": "on", "verify_client": "on", "server_certificate_config": []any{block{"certificate_id": "cert-a"}}}, false},
		{"output of 0.22.0", map[string]any{"https_switch": "on", "server_certificate_config": []any{block{"certificate_content": "", "private_key": ""}}}, false},
		{"output of 0.22.0 with a client certificate", map[string]any{"https_switch": "on", "verify_client": "on", "client_certificate_config": []any{block{"certificate_content": ""}}}, false},
	} {
		item := map[string]any{"domain": domain, "https_config": []any{tc.https}}
		typed, err := json.Marshal(item)
		if err != nil {
			t.Fatal(err)
		}
		flat := map[string]string{"domain": domain, "https_config.#": "1"}
		for name, value := range tc.https {
			if text, ok := value.(string); ok {
				flat["https_config.0."+name] = text
				continue
			}
			flat["https_config.0."+name+".#"] = "1"
			for field, text := range value.([]any)[0].(map[string]any) {
				flat["https_config.0."+name+".0."+field] = text.(string)
			}
		}
		for form, fill := range map[string]func(*terraformutils.Resource){
			"configuration": func(r *terraformutils.Resource) { r.Item = item },
			"typed state":   func(r *terraformutils.Resource) { r.InstanceState.TypedAttributes = typed },
			"flat state":    func(r *terraformutils.Resource) { r.InstanceState.Attributes = flat },
		} {
			t.Run(tc.name+" in "+form, func(t *testing.T) {
				r := terraformutils.NewSimpleResource(domain, domain, kind, "tencentcloud", nil)
				fill(&r)
				want := fmt.Sprint(r.Item)
				if err := terraformutils.CheckCredentials(map[string][]terraformutils.Resource{"cdn": {r}}, nil); (err == nil) != tc.kept {
					t.Errorf("saved plan: %v, want kept = %t", err, tc.kept)
				}
				for _, filter := range []string{"", "cdn_domain=" + domain, kind + "=" + domain} {
					g := &CdnGenerator{}
					g.SetProviderName("tencentcloud")
					if filter != "" {
						if err := g.ParseFilters([]string{filter}); err != nil {
							t.Fatal(err)
						}
					}
					g.SetResources([]terraformutils.Resource{r})
					err := credentialtest.Convert(g)
					if refused := !tc.kept && filter != ""; (err != nil) != refused {
						t.Fatalf("filter %q: error = %v, want a refusal %t", filter, err, refused)
					}
					if err == nil && (len(g.Resources) == 1) != tc.kept {
						t.Errorf("filter %q: kept %d domains, want kept = %t", filter, len(g.Resources), tc.kept)
					}
					if tc.kept && fmt.Sprint(g.Resources[0].Item) != want {
						t.Errorf("configuration = %v, want %s", g.Resources[0].Item, want)
					}
				}
			})
		}
	}
}
