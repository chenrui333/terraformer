//go:build !tfm_select || tfm_ibm

// SPDX-License-Identifier: Apache-2.0
package cmd

import (
	ibm_terraforming "github.com/chenrui333/terraformer/providers/ibm"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/spf13/cobra"
)

func init() {
	registerProvider("ibm", newCmdIbmImporter, newIbmProvider)
}

func newCmdIbmImporter(options ImportOptions) *cobra.Command {
	var resourceGroup string
	var region string
	var vpc string
	cmd := &cobra.Command{
		Use:   "ibm",
		Short: "Import current state to Terraform configuration from ibm",
		Long:  "Import current state to Terraform configuration from ibm",
		RunE: func(_ *cobra.Command, _ []string) error {
			provider := newIbmProvider()
			err := Import(provider, options, []string{resourceGroup, region, vpc})
			if err != nil {
				return err
			}
			return nil
		},
	}

	cmd.AddCommand(listCmd(newIbmProvider()))
	baseProviderFlags(cmd.PersistentFlags(), &options, "ibm_is_vpc", "ibm_is_vpc=id1:id2")
	cmd.PersistentFlags().StringVarP(&resourceGroup, "resource_group", "", "", "resource_group=default")
	cmd.PersistentFlags().StringVarP(&region, "region", "R", "", "region=us-south")
	cmd.PersistentFlags().StringVarP(&vpc, "vpc", "", "", "vpc=vpc01")
	return cmd
}

func newIbmProvider() terraformutils.ProviderGenerator {
	return &ibm_terraforming.IBMProvider{}
}
