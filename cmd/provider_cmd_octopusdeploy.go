//go:build !tfm_select || tfm_octopusdeploy

package cmd

import (
	octopusdeploy_terraforming "github.com/chenrui333/terraformer/providers/octopusdeploy"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/spf13/cobra"
)

func init() {
	registerProvider("octopusdeploy", newCmdOctopusDeployImporter, newOctopusDeployProvider)
}

func newCmdOctopusDeployImporter(options ImportOptions) *cobra.Command {
	var server, apiKey string
	cmd := &cobra.Command{
		Use:   "octopusdeploy",
		Short: "Import current state to Terraform configuration from Octopus Deploy",
		Long:  "Import current state to Terraform configuration from Octopus Deploy",
		RunE: func(_ *cobra.Command, _ []string) error {
			provider := newOctopusDeployProvider()
			options.PathPattern = "{output}/{provider}/"
			err := Import(provider, options, []string{server, apiKey})
			if err != nil {
				return err
			}
			return nil
		},
	}

	cmd.AddCommand(listCmd(newOctopusDeployProvider()))
	baseProviderFlags(cmd.PersistentFlags(), &options, "tagsets", "tag_set=TagSets-1")
	cmd.PersistentFlags().StringVar(&server, "server", "", "Octopus Server's API endpoint or env param OCTOPUS_CLI_SERVER")
	cmd.PersistentFlags().StringVar(&apiKey, "apikey", "", "Octopus API key or env param OCTOPUS_CLI_API_KEY")
	return cmd
}

func newOctopusDeployProvider() terraformutils.ProviderGenerator {
	return &octopusdeploy_terraforming.OctopusDeployProvider{}
}
