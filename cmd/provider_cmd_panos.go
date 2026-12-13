//go:build !tfm_select || tfm_panos

// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"log"
	"strings"

	panos_terraforming "github.com/chenrui333/terraformer/providers/panos"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/spf13/cobra"
)

func init() {
	registerProvider("panos", newCmdPanosImporter, newPanosProvider)
}

func newCmdPanosImporter(options ImportOptions) *cobra.Command {
	vsys := []string{}
	cmd := &cobra.Command{
		Use:   "panos",
		Short: "Import current state to Terraform configuration from a PAN-OS",
		Long:  "Import current state to Terraform configuration from a PAN-OS",
		RunE: func(_ *cobra.Command, _ []string) error {
			var client interface{}
			var err error
			if len(vsys) == 0 {
				vsys, client, err = panos_terraforming.GetVsysList()
			} else {
				client, err = panos_terraforming.Initialize()
			}
			if err != nil {
				return err
			}

			options.Resources = panos_terraforming.FilterCallableResources(client, options.Resources)

			paths, err := scopePaths(options, "panos", vsys, func(v string) string {
				return strings.ReplaceAll(options.PathPattern, "{provider}", "{provider}/"+v)
			})
			if err != nil {
				return err
			}
			for i, v := range vsys {
				provider := newPanosProvider()
				log.Println(provider.GetName() + " importing VSYS " + v)
				options := options
				options.PathPattern = paths[i]

				err := Import(provider, options, []string{v})
				if err != nil {
					return err
				}
			}

			return nil
		},
	}

	cmd.AddCommand(listCmd(newPanosProvider()))
	baseProviderFlags(cmd.PersistentFlags(), &options, "firewall_device_config,firewall_networking,firewall_objects,firewall_policy", "")
	cmd.PersistentFlags().StringSliceVarP(&vsys, "vsys", "", []string{}, "")

	return cmd
}

func newPanosProvider() terraformutils.ProviderGenerator {
	return &panos_terraforming.PanosProvider{}
}
