//go:build !tfm_select || tfm_kafka

// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/providers/kafka"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
	"github.com/chenrui333/terraformer/version"
)

func TestKafkaProviderCommandRegistration(t *testing.T) {
	provider := newKafkaProvider()
	if provider.GetName() != "kafka" {
		t.Fatalf("provider name = %q, want kafka", provider.GetName())
	}
	if _, ok := provider.GetSupportedService()["topics"]; !ok {
		t.Fatal("kafka topics service is not registered")
	}
	if _, ok := provider.GetSupportedService()["acls"]; !ok {
		t.Fatal("kafka ACL service is not registered")
	}

	importers := providerImporterSubcommands()
	foundImporter := false
	for _, importer := range importers {
		cmd := importer(ImportOptions{})
		if cmd.Use == "kafka" {
			foundImporter = true
			if cmd.PersistentFlags().Lookup("bootstrap-servers") == nil {
				t.Fatal("kafka command missing bootstrap-servers flag")
			}
			break
		}
	}
	if !foundImporter {
		t.Fatal("kafka import subcommand is not registered")
	}

	generators := providerGenerators()
	if _, ok := generators["kafka"]; !ok {
		t.Fatal("kafka provider generator is not registered")
	}
}

// offlineKafka is the real provider with a broker that has no ACLs.
type offlineKafka struct{ kafka.Provider }

type emptyACLs struct{ kafka.ACLGenerator }

func (*emptyACLs) InitResources() error { return nil }

func (p *offlineKafka) InitService(string, bool) error {
	p.Service = &emptyACLs{}
	return nil
}

// Someone can edit the filters of a saved plan. A credential in the ID of an ACL
// must not hide behind a character that separates the parts of other filters.
func TestKafkaPlanChecksACLFilters(t *testing.T) {
	const (
		id         = "User:producer|*|Read|Allow|Group|%s|Literal"
		credential = "a filter value has a credential"
		invalid    = "invalid kafka plan filter at index 0"
		secret     = "https://user:canary-password@example.test"
	)
	for _, name := range []string{"acl=", "acls=", "kafka_acl=", "Type=kafka_acl;Name=id;Value=", "Name=id;Value="} {
		for value, want := range map[string]string{
			fmt.Sprintf(id, "orders"):                                "",
			fmt.Sprintf(id, "orders;archive"):                        "",
			fmt.Sprintf(id, secret):                                  credential,
			fmt.Sprintf(id, secret+";archive"):                       credential,
			"'" + fmt.Sprintf(id, secret) + "'":                      credential,
			"'User:producer|" + secret + "'":                         invalid, // too few parts
			"'User:producer|" + secret:                               invalid, // no closing quote
			fmt.Sprintf(id, secret) + "|Unknown":                     invalid,
			"User:producer|*|Fly|Allow|Group|" + secret + "|Literal": invalid,
		} {
			_, plan, dir := replayFixture(t)
			plan.Version, plan.Provider, plan.Args = version.Version, "kafka", []string{`{"BootstrapServers":["broker:9092"]}`}
			plan.Options.Resources, plan.Options.Filter = []string{"acls"}, []string{name + value}
			plan.ImportedResource = map[string][]terraformutils.Resource{"acls": nil}
			_, loaded := LoadPlanfile(writeReplayPlan(t, *plan))
			replayed := ExportPlanFile(plan, dir, "plan.json")
			plan.Version = "" // as in an import that is not saved yet
			for step, err := range map[string]error{"load": loaded, "export again": replayed, "export": ExportPlanFile(plan, dir, "plan.json")} {
				if (err == nil) != (want == "") || err != nil && (!strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "canary")) {
					t.Errorf("%s %s%s: %v, want %q", step, name, value, err, want)
				}
			}
			if _, err := os.Stat(dir); want != "" && !os.IsNotExist(err) {
				t.Errorf("%s%s: saved a refused plan: %v", name, value, err)
			}
		}
	}
}

// The ID of an ACL can have a semicolon and a colon, which separate the parts
// and the values of other filters. It still names one object.
func TestKafkaACLFilterReachesDiscovery(t *testing.T) {
	for _, id := range []string{"User:producer|*|Read|Allow|Group|orders;archive|Literal", "User:producer|*|Read|Allow|Group|orders|Literal"} {
		for _, name := range []string{"acl=", "acls=", "kafka_acl=", "Type=kafka_acl;Name=id;Value=", "Name=id;Value="} {
			provider, options, report := &offlineKafka{}, ImportOptions{Filter: []string{name + id}}, importreport.New()
			if err := validateImportFilters(provider, options.Filter, []string{"acls"}, nil); err != nil {
				t.Errorf("%s%s: %v", name, id, err)
			}
			options.beginScope(report, provider)
			if _, err := initServiceResources("acls", provider, options, nil, report); err != nil {
				t.Errorf("%s%s: %v", name, id, err)
			}
			scope := report.Outcome(importreport.Options{}).Scopes[0]
			if scope.Counts.Requested != 1 || len(scope.Services) != 1 || scope.Services[0].Counts.Requested != 1 {
				t.Errorf("%s%s names one ACL, but the outcome counts %+v", name, id, scope)
			}
		}
	}
}
