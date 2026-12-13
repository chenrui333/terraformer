// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"bytes"
	"encoding/json"
	"encoding/pem"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestPlanProviderCredentials(t *testing.T) {
	const secret = "discovery-only"
	for _, tc := range []struct {
		provider string
		args     []string
		want     []string
	}{
		{"auth0", []string{"domain", "client", secret}, []string{"domain", "client", ""}},
		{"commercetools", []string{"client", "scope", secret, "project", "api", "auth"}, []string{"client", "scope", "", "project", "api", "auth"}},
		{"heroku", []string{secret, "team"}, []string{"", "team"}},
		{"keycloak", []string{"server", "/auth", "client", secret, "realm", "30", "-", "false", "false", "target"}, []string{"server", "/auth", "client", "", "realm", "30", "-", "false", "false", "target"}},
		{"logzio", []string{secret, "api"}, []string{"", "api"}},
		{"okta", []string{"org", secret, "domain"}, []string{"org", "", "domain"}},
		{"rabbitmq", []string{"server", "user", secret}, []string{"server", "user", ""}},
		{"datadog", []string{secret, secret + "-app", "https://example.org", "false"}, []string{"", "", "https://example.org", "false"}},
		{"github", []string{"org", secret, "https://git.example.org/api/v3/"}, []string{"org", "", "https://git.example.org/api/v3/"}},
		{"opsgenie", []string{secret, "api.eu.opsgenie.com"}, []string{"", "api.eu.opsgenie.com"}},
		{"opsgenie", []string{secret}, []string{""}},
		{"gitlab", []string{"group", secret, "server"}, []string{"group", "", "server"}},
		{"gmailfilter", []string{`{"private_key":"discovery-only"}`, "user@example.org"}, []string{"", "user@example.org"}},
		{"mackerel", []string{secret}, []string{""}},
		{"newrelic", []string{secret, "123", "EU"}, []string{"", "123", "EU"}},
		{"octopusdeploy", []string{"server", secret}, []string{"server", ""}},
		{"pagerduty", []string{secret}, []string{""}},
		{"vault", []string{"address", secret}, []string{"address", ""}},
		{"aws", []string{"region", "profile"}, []string{"region", "profile"}},
	} {
		t.Run(tc.provider, func(t *testing.T) {
			_, plan, _ := replayFixture(t)
			plan.Provider = tc.provider
			plan.ImportedResource["svc"][0].Provider = tc.provider
			plan.Args = slices.Clone(tc.args)
			dir := t.TempDir()
			if err := ExportPlanFile(plan, dir, "plan.json"); err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(plan.Args, tc.args) {
				t.Fatal("export mutated discovery arguments")
			}
			path := filepath.Join(dir, "plan.json")
			if bytes.Contains(savedFile(t, path), []byte(secret)) {
				t.Fatal("export exposed credentials")
			}
			saved, err := LoadPlanfile(path)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(saved.Args, tc.want) {
				t.Errorf("saved args = %q, want %q", saved.Args, tc.want)
			}
		})
	}
}

func TestPlanReexportLegacyCredentials(t *testing.T) {
	for _, tc := range []struct {
		provider string
		legacy   []string
		want     []string
	}{
		{"github", []string{"owner", "legacy-token", "https://git.example.org"}, []string{"owner", "", "https://git.example.org"}},
		{"opsgenie", []string{"legacy-key", "api.sandbox.opsgenie.com"}, []string{"", "api.sandbox.opsgenie.com"}},
	} {
		t.Run(tc.provider, func(t *testing.T) {
			_, plan, _ := replayFixture(t)
			plan.Provider, plan.Args = tc.provider, tc.want
			plan.ImportedResource["svc"][0].Provider = tc.provider
			dir := t.TempDir()
			if err := ExportPlanFile(plan, dir, "plan.json"); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(dir, "plan.json")
			legacy, err := LoadPlanfile(path)
			if err != nil {
				t.Fatal(err)
			}
			legacy.Args = tc.legacy
			if err := ExportPlanFile(legacy, dir, "plan.json"); err != nil {
				t.Fatal(err)
			}
			saved, err := LoadPlanfile(path)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(saved.Args, tc.want) || bytes.Contains(savedFile(t, path), []byte("legacy-")) {
				t.Fatal("re-export retained legacy credentials or lost the selected destination")
			}
		})
	}
}

func TestPlanRejectsEmbeddedCredentials(t *testing.T) {
	key := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: []byte("not a key")}))
	bundle, err := json.Marshal(map[string]string{"ClientCert": key + "discovery-only"})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		provider string
		args     []string
	}{
		{"github", []string{"owner", "", "https://user:discovery-only@example.org"}},
		{"github", []string{"owner", "", "https://example.org?token=discovery-only"}},
		{"github", []string{"owner", "", "https://%discovery-only"}},
		{"opsgenie", []string{"", "api.opsgenie.com@discovery-only"}},
		{"opsgenie", []string{"", "discovery-only.invalid"}},
		{"rabbitmq", []string{"https://user:discovery-only@example.org", "user", ""}},
		{"keycloak", []string{"server", "", "client", "", "realm", "30", key + "discovery-only"}},
		{"vault", []string{"https://example.org?token=discovery-only", ""}},
		{"heroku", []string{"", "team", "discovery-only"}},
		{"kafka", []string{`{"SASLTokenURL":"https://discovery-only@example.org"}`}},
		{"kafka", []string{`{"SASLTokenURL":"https://example.org/oauth?custom=discovery-only"}`}},
		{"kafka", []string{string(bundle)}},
		{"kafka", []string{`{"BootstrapServers":["discovery-only@broker:9092"]}`}},
		{"kafka", []string{`{"SASLPassword":"discovery-only"`}},
	} {
		t.Run(tc.provider, func(t *testing.T) {
			_, plan, _ := replayFixture(t)
			plan.Provider, plan.Args = tc.provider, tc.args
			plan.ImportedResource["svc"][0].Provider = tc.provider
			dir := t.TempDir()
			if err := ExportPlanFile(plan, dir, "plan.json"); err == nil || strings.Contains(err.Error(), "discovery-only") {
				t.Fatal("expected a redacted export error")
			}
			if _, err := os.Stat(filepath.Join(dir, "plan.json")); !os.IsNotExist(err) {
				t.Fatal("unsafe plan published")
			}
		})
	}
}

func TestKafkaPlanReexport(t *testing.T) {
	_, plan, _ := replayFixture(t)
	plan.Provider = "kafka"
	plan.ImportedResource["svc"][0].Provider = "kafka"
	plan.Args = []string{`{"BootstrapServers":["broker:9092"],"KafkaVersion":"2.7.0","Timeout":30,"SASLUsername":"alice","SASLPassword":"discovery-only","ClientKey":"discovery-only","SASLAWSContainerCredentialsFullURI":"https://example.org/discovery-only","SASLAWSContainerAuthorizationTokenFile":"discovery-only"}`}
	dir := t.TempDir()
	if err := ExportPlanFile(plan, dir, "plan.json"); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "plan.json")
	if bytes.Contains(savedFile(t, path), []byte("discovery-only")) {
		t.Fatal("Kafka plan retained credentials")
	}
	saved, err := LoadPlanfile(path)
	if err != nil {
		t.Fatal(err)
	}
	var config struct {
		BootstrapServers []string
		SASLUsername     string
	}
	if err := json.Unmarshal([]byte(saved.Args[0]), &config); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(config.BootstrapServers, []string{"broker:9092"}) || config.SASLUsername != "alice" {
		t.Fatal("lost public Kafka configuration")
	}
}

type replayArgsProvider struct {
	testProvider
	args []string
}

func (p *replayArgsProvider) Init(args []string) error {
	p.args = args
	return nil
}

func TestPlanReplayCredentialDestinations(t *testing.T) {
	t.Setenv("OCTOPUS_CLI_SERVER", "trusted")
	for _, tc := range []struct {
		provider string
		args     []string
		want     []string
	}{
		{"datadog", []string{"legacy", "legacy", "edited", "true"}, []string{"", "", "", "true"}},
		{"github", []string{"owner", "legacy", "https://edited.invalid"}, []string{"owner"}},
		{"opsgenie", []string{"legacy", "api.eu.opsgenie.com"}, []string{"", "api.eu.opsgenie.com"}},
		{"opsgenie", []string{"legacy"}, []string{""}},
		{"gitlab", []string{"group", "legacy", "edited"}, []string{"group"}},
		{"gmailfilter", []string{"legacy", "edited"}, nil},
		{"vault", []string{"edited", "legacy"}, nil},
		{"octopusdeploy", []string{"trusted", "legacy"}, nil},
		{"rabbitmq", []string{"edited", "user", "legacy"}, []string{"edited", "user", ""}},
	} {
		t.Run(tc.provider, func(t *testing.T) {
			provider := &replayArgsProvider{testProvider: testProvider{name: tc.provider}}
			if err := initSavedProvider(provider, tc.args); err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(provider.args, tc.want) {
				t.Errorf("unexpected replay arguments for %s", tc.provider)
			}
		})
	}
	opsgenie := &initializationTrackingProvider{testProvider: testProvider{name: "opsgenie"}}
	if err := initSavedProvider(opsgenie, []string{"", "edited.invalid"}); err == nil || opsgenie.initCalled {
		t.Fatal("untrusted Opsgenie endpoint reached initialization")
	}
	provider := &initializationTrackingProvider{testProvider: testProvider{name: "octopusdeploy"}}
	err := initSavedProvider(provider, []string{"edited", "legacy"})
	if err == nil || !strings.Contains(err.Error(), "OCTOPUS_CLI_SERVER") || provider.initCalled {
		t.Fatal("untrusted Octopus endpoint reached initialization")
	}
}
