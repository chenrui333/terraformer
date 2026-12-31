//go:build !tfm_select || tfm_kafka

// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"testing"

	"github.com/chenrui333/terraformer/providers/kafka"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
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
