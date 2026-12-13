// SPDX-License-Identifier: Apache-2.0

package grafana

import (
	"net/url"
	"os"
	"strconv"
	"strings"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/pkg/errors"
	"github.com/zclconf/go-cty/cty"
)

type GrafanaProvider struct { //nolint
	terraformutils.Provider
	auth               string
	url                string
	orgID              int
	tlsKey             string
	tlsCert            string
	caCert             string
	insecureSkipVerify bool
}

func (p GrafanaProvider) GetResourceConnections() map[string]map[string][]string {
	return map[string]map[string][]string{
		"grafana_dashboard": {
			"grafana_folder": []string{"folder", "uid"},
		},
	}
}

func (p GrafanaProvider) GetProviderData(_ ...string) map[string]interface{} {
	return map[string]interface{}{
		"provider": map[string]interface{}{
			"grafana": map[string]interface{}{
				// Terraformer reads GRAFANA_AUTH and HTTPS_TLS_KEY for refresh (GetConfig).
				// auth and tls_key are omitted here so credentials never land in
				// provider.tf; the Terraform provider reads GRAFANA_AUTH and
				// GRAFANA_TLS_KEY from the environment instead.
				"org_id":               p.orgID,
				"url":                  p.url,
				"tls_cert":             p.tlsCert,
				"ca_cert":              p.caCert,
				"insecure_skip_verify": p.insecureSkipVerify,
			},
		},
	}
}

func (p *GrafanaProvider) GetConfig() cty.Value {
	return cty.ObjectVal(map[string]cty.Value{
		"org_id":               cty.NumberIntVal(int64(p.orgID)),
		"url":                  cty.StringVal(p.url),
		"auth":                 cty.StringVal(p.auth),
		"tls_key":              cty.StringVal(p.tlsKey),
		"tls_cert":             cty.StringVal(p.tlsCert),
		"ca_cert":              cty.StringVal(p.caCert),
		"insecure_skip_verify": cty.BoolVal(p.insecureSkipVerify),
	})
}

func (p *GrafanaProvider) Init(args []string) error {
	p.auth = ""
	p.url = ""
	p.orgID = 0
	p.tlsKey = ""
	p.tlsCert = ""
	p.caCert = ""
	p.insecureSkipVerify = false

	auth := os.Getenv("GRAFANA_AUTH")
	if auth == "" {
		return errors.New("Grafana API authentication must be set through `GRAFANA_AUTH` env var, either as an API token or as username:password for HTTP basic auth")
	}

	endpoint := os.Getenv("GRAFANA_URL")
	if endpoint == "" {
		return errors.New("Grafana API URL must be set through `GRAFANA_URL` env var")
	}

	u, err := url.Parse(endpoint)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return errors.New("GRAFANA_URL must be an HTTP(S) endpoint without credentials, query or fragment")
	}
	orgID := 1
	if raw := os.Getenv("GRAFANA_ORG_ID"); raw != "" {
		orgID, err = strconv.Atoi(raw)
		if err != nil || orgID <= 0 {
			return errors.New("GRAFANA_ORG_ID must be a positive integer")
		}
	}
	endpoint = strings.TrimRight(endpoint, "/")
	if len(args) != 0 && (len(args) != 2 || args[0] != endpoint || args[1] != strconv.Itoa(orgID)) {
		return errors.New("Grafana endpoint or organization differs from saved plan; restore the original settings or regenerate the plan")
	}
	p.auth = auth
	p.url = endpoint
	p.orgID = orgID
	p.tlsKey = os.Getenv("HTTPS_TLS_KEY")
	p.tlsCert = os.Getenv("HTTPS_TLS_CERT")
	p.caCert = os.Getenv("HTTPS_CA_CERT")
	p.insecureSkipVerify = os.Getenv("HTTPS_INSECURE_SKIP_VERIFY") == "1"

	return nil
}

func (p *GrafanaProvider) GetName() string {
	return "grafana"
}

func (p *GrafanaProvider) InitService(serviceName string, verbose bool) error {
	if !terraformutils.SelectProviderService(&p.Provider, p.GetSupportedService(), serviceName, verbose, p.GetName()) {
		return errors.New(p.GetName() + ": " + serviceName + " not supported service")
	}

	p.Service.SetArgs(map[string]interface{}{
		"org_id":               p.orgID,
		"url":                  p.url,
		"auth":                 p.auth,
		"tls_key":              p.tlsKey,
		"tls_cert":             p.tlsCert,
		"ca_cert":              p.caCert,
		"insecure_skip_verify": p.insecureSkipVerify,
	})
	return nil
}

func (p *GrafanaProvider) GetSupportedService() map[string]terraformutils.ServiceGenerator {
	return map[string]terraformutils.ServiceGenerator{
		"grafana_dashboard": &DashboardGenerator{},
		"grafana_folder":    &FolderGenerator{},
	}
}
