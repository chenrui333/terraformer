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

type emptyACLs struct{ kafka.ACLGenerator }

func (*emptyACLs) InitResources() error { return nil }

// The ID of an ACL can have a semicolon, which other filters cannot.
func TestKafkaACLFilterReachesDiscovery(t *testing.T) {
	const id = "User:producer|*|Read|Allow|Group|orders;archive|Literal"
	for _, filter := range []string{"acl=" + id, "kafka_acl=" + id, "Type=kafka_acl;Name=id;Value=" + id} {
		if err := validateImportFilters(newKafkaProvider(), []string{filter}, []string{"acls"}, nil); err != nil {
			t.Errorf("%s: %v", filter, err)
		}
		provider := &testProvider{name: "kafka"}
		provider.Service = &emptyACLs{}
		if _, err := initServiceResources("acls", provider, ImportOptions{Filter: []string{filter}}, nil, importreport.New()); err != nil {
			t.Errorf("%s: %v", filter, err)
		}
	}
}
