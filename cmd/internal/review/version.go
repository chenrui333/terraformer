package review

import (
	"fmt"

	terraformerVersion "github.com/chenrui333/terraformer/version"
	"github.com/spf13/cobra"
)

func newVersionCmd() *cobra.Command {
	var commit bool
	cmd := &cobra.Command{
		Use:   "version",
		Short: "Print the version number of Terraformer",
		RunE: func(cmd *cobra.Command, _ []string) error {
			value := "Terraformer " + terraformerVersion.Version
			if commit {
				value = terraformerVersion.GitCommit
			}
			_, err := fmt.Fprintln(cmd.OutOrStdout(), value)
			return err
		},
	}
	cmd.Flags().BoolVar(&commit, "commit", false, "Print the source commit instead of the version (unknown if not supplied at build time)")
	return cmd
}
