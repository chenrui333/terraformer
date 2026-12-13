//go:build !tfm_select || tfm_opsgenie

package cmd

import (
	"errors"
	"os"

	"github.com/spf13/cobra"

	opsgenie_terraforming "github.com/chenrui333/terraformer/providers/opsgenie"
	"github.com/chenrui333/terraformer/terraformutils"
)

func init() {
	registerProvider("opsgenie", newCmdOpsgenieImporter, newOpsgenieProvider)
}

func newCmdOpsgenieImporter(options ImportOptions) *cobra.Command {
	var apiKey string
	cmd := &cobra.Command{
		Use:   "opsgenie",
		Short: "Import current state to Terraform configuration from Opsgenie",
		Long:  "Import current state to Terraform configuration from Opsgenie",
		RunE: func(_ *cobra.Command, _ []string) error {
			// Plan files persist the provider arguments verbatim.
			if options.Plan && apiKey != "" {
				return errors.New("use OPSGENIE_API_KEY instead of --api-key when saving an Opsgenie plan")
			}
			return Import(newOpsgenieProvider(), options, []string{apiKey, os.Getenv("OPSGENIE_API_URL")})
		},
	}
	cmd.AddCommand(listCmd(newOpsgenieProvider()))
	baseProviderFlags(cmd.PersistentFlags(), &options, "user,team", "")
	cmd.PersistentFlags().StringVarP(&apiKey, "api-key", "", "", "YOUR_OPSGENIE_API_KEY or env param OPSGENIE_API_KEY")
	return cmd
}

func newOpsgenieProvider() terraformutils.ProviderGenerator {
	return &opsgenie_terraforming.OpsgenieProvider{}
}
