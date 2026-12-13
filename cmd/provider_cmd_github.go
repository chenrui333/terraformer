//go:build !tfm_select || tfm_github

// SPDX-License-Identifier: Apache-2.0
package cmd

import (
	"fmt"
	"log"
	"path/filepath"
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
			// Import arguments are serialized verbatim into plan.json.
			if options.Plan && token != "" {
				return fmt.Errorf("github: --token cannot be saved in a plan; use GITHUB_TOKEN instead")
			}
			scopes, err := githubImportScopes(options, owner)
			if err != nil {
				return err
			}
			for i, organization := range owner {
				provider := newGitHubProvider()
				log.Println(provider.GetName() + " importing organization " + organization)
				err := Import(provider, scopes[i], []string{organization, token, baseURL})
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

// Validate every owner before starting the first import. The output owner
// fingerprint deliberately excludes provider arguments, including the org.
func githubImportScopes(options ImportOptions, owners []string) ([]ImportOptions, error) {
	if len(owners) == 0 {
		return nil, fmt.Errorf("github: --owner is required")
	}
	scopes := make([]ImportOptions, len(owners))
	seen := make(map[string]bool, len(owners))
	destinations := make(map[string]bool, len(owners))
	for i, owner := range owners {
		if owner == "" || owner == "." || owner == ".." || strings.ContainsAny(owner, `/\{}`) || owner != strings.TrimSpace(owner) {
			return nil, fmt.Errorf("github: --owner must be an organization name")
		}
		key := strings.ToLower(owner)
		if seen[key] {
			return nil, fmt.Errorf("github: duplicate --owner %q", owner)
		}
		seen[key] = true
		scopes[i] = githubImportOptions(options, owner)
		// GitHub service names each occupy one path segment, as does the
		// plan service. Cleaning detects patterns that remove the owner.
		path := filepath.Clean(Path(scopes[i].PathPattern, "github", "terraformer", options.PathOutput))
		if destinations[path] {
			return nil, fmt.Errorf("github: output collision across owners; keep {provider} in --path-pattern")
		}
		destinations[path] = true
	}
	return scopes, nil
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
