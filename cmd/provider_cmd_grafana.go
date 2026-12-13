//go:build !tfm_select || tfm_grafana

// SPDX-License-Identifier: Apache-2.0
package cmd

import (
	"os"

	"github.com/chenrui333/terraformer/providers/grafana"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/spf13/cobra"
)

func init() {
	registerProvider("grafana", newCmdGrafanaImporter, newGrafanaProvider)
}

func newCmdGrafanaImporter(options ImportOptions) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "grafana",
		Short: "Import current state to Terraform configuration from Grafana",
		Long:  "Import current state to Terraform configuration from Grafana",
		RunE: func(_ *cobra.Command, _ []string) error {
			provider := newGrafanaProvider()
			org := os.Getenv("GRAFANA_ORG_ID")
			if org == "" {
				org = "1"
			}
			return Import(provider, options, []string{os.Getenv("GRAFANA_URL"), org})
		},
	}
	cmd.AddCommand(listCmd(newGrafanaProvider()))
	baseProviderFlags(cmd.PersistentFlags(), &options, "grafana_dashboard", "dashboard=my-uid")
	return cmd
}

func newGrafanaProvider() terraformutils.ProviderGenerator {
	return &grafana.GrafanaProvider{}
}
