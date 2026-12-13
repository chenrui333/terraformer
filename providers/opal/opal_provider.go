// SPDX-License-Identifier: Apache-2.0

package opal

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"path"
	"strings"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/providerwrapper"
	"github.com/zclconf/go-cty/cty"
)

const (
	opalDefaultURL = "https://api.opal.dev"
	opalSetup      = `pin opalsecurity/opal to "2.0.2" in required_providers and run terraform init in a clean directory`
)

type OpalProvider struct { //nolint
	terraformutils.Provider
	token       string
	baseURL     string
	legacyPatch uint // Non-zero only for the 0.0.x provider line.
}

func (p OpalProvider) providerURL() string {
	// Prior to 0.0.10 the provider used base_url verbatim. Later SDK
	// releases append /v1 themselves, just like discovery.
	if p.legacyPatch != 0 && p.legacyPatch < 10 {
		return p.baseURL + "/v1"
	}
	return p.baseURL
}

func (p OpalProvider) GetProviderData(_ ...string) map[string]interface{} {
	return map[string]interface{}{
		"provider": map[string]interface{}{
			"opal": map[string]interface{}{
				"base_url": p.providerURL(),
			},
		},
	}
}

func (p *OpalProvider) GetName() string {
	return "opal"
}

func (p *OpalProvider) GetSource() string {
	return "opalsecurity/opal"
}

func (p OpalProvider) GetResourceConnections() map[string]map[string][]string {
	return map[string]map[string][]string{
		"resource": {
			"owner": {
				"admin_owner_id", "id",
				"reviewer_stage.reviewer.id", "id",
			},
			"group": {"visibility_group.id", "id"},
		},
		"group": {
			"owner": {
				"admin_owner_id", "id",
				"reviewer_stage.reviewer.id", "id",
			},
			"group": {"visibility_group.id", "id"},
			"message_channel": {
				"audit_message_channel.id", "id",
			},
			"on_call_schedule": {
				"on_call_schedule.id", "id",
			},
		},
		"owner": {
			"message_channel": {
				"reviewer_message_channel_id", "id",
			},
		},
	}
}

func (p *OpalProvider) Init(_ []string) error {
	*p = OpalProvider{}

	token := os.Getenv("OPAL_AUTH_TOKEN")
	if token == "" {
		return errors.New("the Opal API key must be set via `OPAL_AUTH_TOKEN` env var")
	}
	baseURL := os.Getenv("OPAL_BASE_URL")
	if baseURL == "" {
		baseURL = opalDefaultURL
	}
	u, err := url.Parse(baseURL)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		// Parse errors can contain the original URL, including credentials.
		return errors.New("opal: OPAL_BASE_URL must be an HTTPS URL without user info, query or fragment")
	}
	// Match discovery's url.JoinPath without treating an escaped slash as a
	// separator or a host named "v1" as part of the API path.
	prefix := strings.TrimSuffix(path.Clean("/"+u.EscapedPath()), "/v1")
	origin := url.URL{Scheme: u.Scheme, Host: u.Host}
	baseURL = origin.String() + strings.TrimSuffix(prefix, "/")

	version := strings.TrimPrefix(providerwrapper.GetProviderVersion(p.GetName()), "~> ")
	if version == "" {
		return errors.New("opal: cannot determine installed provider version; " + opalSetup)
	}
	var major, minor, patch uint
	if _, err := fmt.Sscanf(version, "%d.%d.%d", &major, &minor, &patch); err != nil ||
		version != fmt.Sprintf("%d.%d.%d", major, minor, patch) || (major == 0 && (minor != 0 || patch < 2)) {
		return fmt.Errorf("opal: unsupported provider version %q; minimum stable version is 0.0.2; %s", version, opalSetup)
	}
	if major > 2 {
		return fmt.Errorf("opal: unsupported provider version %q; v3 changed token/base_url to bearer_auth/server_url and does not refresh required opal_owner.user_ids; %s", version, opalSetup)
	}
	// From 0.0.10 the plugin joins /v1 to URL.Path (decoded), invalidating
	// RawPath. Never send the token to a different path during refresh.
	if (major != 0 || patch >= 10) && u.RawPath != "" && u.EscapedPath() != (&url.URL{Path: u.Path}).EscapedPath() {
		return fmt.Errorf("opal: opalsecurity/opal %s rewrites the escaped path in OPAL_BASE_URL; use an HTTPS endpoint without noncanonical path escapes", version)
	}
	if major == 0 {
		p.legacyPatch = patch
	}
	p.token = token
	p.baseURL = baseURL

	return nil
}

func (p *OpalProvider) GetConfig() cty.Value {
	return cty.ObjectVal(map[string]cty.Value{
		"token":    cty.StringVal(p.token),
		"base_url": cty.StringVal(p.providerURL()),
	})
}

func (p *OpalProvider) InitService(serviceName string, verbose bool) error {
	if p.legacyPatch != 0 && (serviceName == "on_call_schedule" || (serviceName == "message_channel" && p.legacyPatch < 5)) {
		p.Service = nil
		return fmt.Errorf("opal: opalsecurity/opal 0.0.%d has no managed opal_%s schema; %s", p.legacyPatch, serviceName, opalSetup)
	}
	if !terraformutils.SelectProviderService(&p.Provider, p.GetSupportedService(), serviceName, verbose, p.GetName()) {
		return errors.New("opal: " + serviceName + " is not a supported resource type")
	}
	p.Service.SetArgs(map[string]interface{}{
		"token":    p.token,
		"base_url": p.baseURL,
	})
	return nil
}

func (p *OpalProvider) GetSupportedService() map[string]terraformutils.ServiceGenerator {
	return map[string]terraformutils.ServiceGenerator{
		"owner":            &OwnerGenerator{},
		"resource":         &ResourceGenerator{},
		"group":            &GroupGenerator{},
		"message_channel":  &MessageChannelGenerator{},
		"on_call_schedule": &OnCallScheduleGenerator{},
	}
}
