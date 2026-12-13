// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/version"
)

func TestAzureRetiredPlanReplacement(t *testing.T) {
	dir := t.TempDir()
	const old = `{"Provider":"azurerm","ImportedResource":{"database":[{"InstanceInfo":{"Type":"azurerm_mysql_server"}}]}}`
	path := filepath.Join(dir, "plan.json")
	if err := os.WriteFile(path, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	server := terraformutils.NewSimpleResource("id", "item", "azurerm_mssql_server", "azurerm", nil)
	server.Item = map[string]any{"name": "item"}
	plan := &ImportPlan{
		Provider:         "azurerm",
		Options:          ImportOptions{Resources: []string{"database"}},
		ImportedResource: map[string][]terraformutils.Resource{"database": {server}},
	}
	if err := ExportPlanFile(plan, dir, "plan.json"); err == nil || !strings.Contains(err.Error(), "--path-output") {
		t.Fatalf("expected guidance to use a fresh destination, got %v", err)
	}
	if err := ExportPlanFile(plan, filepath.Join(dir, "fresh"), "plan.json"); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != old {
		t.Fatalf("old plan was not preserved: %v", err)
	}
}

func TestAzureRetiredPlanFilters(t *testing.T) {
	for _, filter := range []string{"mysql_server=private-id", "Type=azurerm_postgresql_database;Name=id;Value=private-id"} {
		plan := ImportPlan{
			Version: version.Version, Provider: "azurerm",
			Options:          ImportOptions{Resources: []string{"database"}, Filter: []string{filter}},
			ImportedResource: map[string][]terraformutils.Resource{"database": nil},
		}
		_, err := LoadPlanfile(writeReplayPlan(t, plan))
		if err == nil || !strings.Contains(err.Error(), "retired") || strings.Contains(err.Error(), "private-id") {
			t.Fatalf("expected a redacted retirement diagnostic, got %v", err)
		}
	}
}

func TestAzureDatabasePlanReplay(t *testing.T) {
	resource := func(kind string) terraformutils.Resource {
		return terraformutils.NewSimpleResource("private-id", "item", kind, "azurerm", nil)
	}
	plan := ImportPlan{
		Provider: "azurerm", Version: version.Version,
		Options: ImportOptions{Resources: []string{"database", "data_factory"}},
		ImportedResource: map[string][]terraformutils.Resource{
			"database": {
				resource("azurerm_mssql_server"), resource("azurerm_mssql_virtual_network_rule"),
				resource("azurerm_mysql_flexible_server"), resource("azurerm_postgresql_flexible_server_database"),
			},
			"data_factory": {resource("azurerm_data_factory_linked_service_mysql"), resource("azurerm_data_factory_dataset_postgresql")},
		},
	}
	plan.Options.Filter = []string{"database=example", "Type=azurerm_mysql_flexible_server;Name=id;Value=example"}
	if _, err := LoadPlanfile(writeReplayPlan(t, plan)); err != nil {
		t.Fatal(err)
	}

	// A matching build version (e.g. dev) must not bypass retirement checks.
	// Inspect actual rows even in a regrouped plan with an incomplete entry.
	plan.ImportedResource["other"] = []terraformutils.Resource{{}, resource("azurerm_mysql_database")}
	if _, err := LoadPlanfile(writeReplayPlan(t, plan)); err == nil || !strings.Contains(err.Error(), "azurerm_mysql_database") {
		t.Fatalf("expected retired resource diagnostic, got %v", err)
	}
	delete(plan.ImportedResource, "other")

	plan.Version = "old-version"
	for _, engine := range []string{"mariadb", "mysql", "postgresql"} {
		for _, suffix := range []string{"server", "database", "configuration", "firewall_rule", "virtual_network_rule"} {
			kind := "azurerm_" + engine + "_" + suffix
			t.Run(kind, func(t *testing.T) {
				plan.ImportedResource["database"] = []terraformutils.Resource{resource("azurerm_mssql_server"), resource(kind)}
				_, err := LoadPlanfile(writeReplayPlan(t, plan))
				if err == nil || !strings.Contains(err.Error(), kind) || !strings.Contains(err.Error(), "regenerate") || strings.Contains(err.Error(), "private-id") {
					t.Fatalf("expected recovery guidance before the version error, got %v", err)
				}
			})
		}
	}
}
