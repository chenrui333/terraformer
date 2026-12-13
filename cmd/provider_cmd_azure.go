//go:build !tfm_select || tfm_azure

// SPDX-License-Identifier: Apache-2.0
package cmd

import (
	"log"
	"slices"

	azure_terraforming "github.com/chenrui333/terraformer/providers/azure"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/spf13/cobra"
)

func init() {
	registerProvider("azure", newCmdAzureImporter, newAzureProvider)
}

func newCmdAzureImporter(options ImportOptions) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "azure",
		Short: "Import current state to Terraform configuration from Azure",
		Long:  "Import current state to Terraform configuration from Azure",
		RunE: func(_ *cobra.Command, _ []string) error {
			provider := newAzureProvider()
			err := Import(provider, azureImportOptions(options), []string{options.ResourceGroup})
			if err != nil {
				return err
			}
			return nil
		},
	}

	cmd.AddCommand(listCmd(newAzureProvider()))
	baseProviderFlags(cmd.PersistentFlags(), &options, "resource_group", "resource_group=name1:name2:name3")
	cmd.PersistentFlags().StringVarP(&options.ResourceGroup, "resource-group", "R", "", "")
	return cmd
}

// Blob inventory is a data-plane scan, not an ARM configuration listing.
func azureImportOptions(options ImportOptions) ImportOptions {
	if slices.Contains(options.Resources, "*") && !slices.Contains(options.Resources, "storage_blob") && !slices.Contains(options.Excludes, "storage_blob") {
		log.Println("Azure wildcard excludes blob contents inventory; set ARM_STORAGE_USE_AZUREAD=true and request -r storage_blob explicitly to list blob metadata")
		options.Excludes = append(options.Excludes, "storage_blob")
	}
	return options
}

func newAzureProvider() terraformutils.ProviderGenerator {
	return &azure_terraforming.AzureProvider{}
}
