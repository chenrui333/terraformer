//go:build !tfm_select || tfm_github

// SPDX-License-Identifier: Apache-2.0
package cmd

import (
	"log"
	"slices"
	"strings"

	github_terraforming "github.com/chenrui333/terraformer/providers/github"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/spf13/cobra"
)

func init() {
	registerProvider("github", newCmdGithubImporter, newGitHubProvider)
}

func newCmdGithubImporter(options ImportOptions) *cobra.Command {
	token := ""
	baseURL := ""
	owner := []string{}
	cmd := &cobra.Command{
		Use:   "github",
		Short: "Import current state to Terraform configuration from GitHub",
		Long:  "Import current state to Terraform configuration from GitHub",
		RunE: func(_ *cobra.Command, _ []string) error {
			for _, organization := range owner {
				provider := newGitHubProvider()
				log.Println(provider.GetName() + " importing organization " + organization)
				err := Import(provider, githubImportOptions(options, organization), []string{organization, token, baseURL})
				if err != nil {
					return err
				}
			}
			return nil
		},
	}
	cmd.AddCommand(listCmd(newGitHubProvider()))
	baseProviderFlags(cmd.PersistentFlags(), &options, "repository", "repository=id1:id2:id4")
	cmd.PersistentFlags().StringVarP(&token, "token", "t", "", "YOUR_GITHUB_TOKEN or env param GITHUB_TOKEN")
	cmd.PersistentFlags().StringSliceVarP(&owner, "owner", "", []string{}, "")
	cmd.PersistentFlags().StringVarP(&baseURL, "base-url", "", "", "")
	return cmd
}

func githubImportOptions(options ImportOptions, organization string) ImportOptions {
	options.PathPattern = strings.ReplaceAll(options.PathPattern, "{provider}", "{provider}/"+organization)
	// When organization is explicit, let normal wildcard expansion include it
	// so ValidateImport can check for overlap after exclusions.
	if slices.Contains(options.Resources, "*") && !slices.Contains(options.Resources, "organization") {
		options.Resources = slices.DeleteFunc(providerServices(newGitHubProvider()), func(name string) bool {
			return name == "organization"
		})
	}
	return options
}

func newGitHubProvider() terraformutils.ProviderGenerator {
	return &github_terraforming.GithubProvider{}
}
