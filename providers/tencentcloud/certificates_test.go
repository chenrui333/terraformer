// SPDX-License-Identifier: Apache-2.0

package tencentcloud

import (
	"fmt"
	"io"
	"log"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"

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
		{"gaap_certificate=cert-c", false, 0},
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

func TestCDNCertificates(t *testing.T) {
	const kind = "tencentcloud_cdn_domain"
	defer log.SetOutput(log.Writer())
	log.SetOutput(io.Discard)
	server := map[string]any{"certificate_id": "cert-a", "message": "shop"}
	for _, tc := range []struct {
		name  string
		https map[string]any
		state map[string]string
		kept  bool
	}{
		// The ID links the domain to its certificate. An empty content links nothing.
		{"server certificate", map[string]any{"https_switch": "on", "server_certificate_config": []any{server}},
			map[string]string{"https_config.0.server_certificate_config.#": "1", "https_config.0.client_certificate_config.#": "0"}, true},
		{"verification without a certificate", map[string]any{"https_switch": "on", "verify_client": "on"},
			map[string]string{"https_config.0.client_certificate_config.#": "0"}, true},
		{"client certificate", map[string]any{"https_switch": "on", "verify_client": "on", "client_certificate_config": []any{map[string]any{"certificate_content": ""}}},
			map[string]string{"https_config.0.client_certificate_config.#": "1"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := &CdnGenerator{}
			g.SetProviderName("tencentcloud")
			r := terraformutils.NewResource("cdn.example.com", "cdn.example.com", kind, "tencentcloud", tc.state, nil, nil)
			want := fmt.Sprint(tc.https)
			r.Item = map[string]any{"domain": "cdn.example.com", "https_config": []any{tc.https}}
			g.SetResources([]terraformutils.Resource{r})
			if err := g.PostConvertHook(); err != nil {
				t.Fatal(err)
			}
			if kept := len(g.Resources) == 1; kept != tc.kept {
				t.Fatalf("kept = %t, want %t", kept, tc.kept)
			}
			if tc.kept {
				if got := fmt.Sprint(g.Resources[0].Item["https_config"].([]any)[0]); got != want {
					t.Errorf("https_config = %s, want %s", got, want)
				}
			}
		})
	}
	// A domain without HTTPS settings stays without them.
	g := &CdnGenerator{}
	r := terraformutils.NewSimpleResource("cdn.example.com", "cdn.example.com", kind, "tencentcloud", nil)
	r.Item = map[string]any{"domain": "cdn.example.com"}
	g.SetResources([]terraformutils.Resource{r})
	if err := g.PostConvertHook(); err != nil {
		t.Fatal(err)
	}
	if got, want := g.Resources[0].Item, (map[string]any{"domain": "cdn.example.com"}); !reflect.DeepEqual(got, want) {
		t.Errorf("configuration = %v, want %v", got, want)
	}
}
