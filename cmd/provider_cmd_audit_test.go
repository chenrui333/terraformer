//go:build !tfm_select || tfm_launchdarkly || tfm_cloudflare || tfm_kubernetes || tfm_mikrotik

// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"testing"

	"github.com/spf13/cobra"
)

func importerSubcommand(t *testing.T, use string) *cobra.Command {
	t.Helper()
	for _, importer := range providerImporterSubcommands() {
		cmd := importer(ImportOptions{})
		if cmd.Use == use {
			return cmd
		}
	}
	t.Fatalf("%s import subcommand is not registered", use)
	return nil
}
