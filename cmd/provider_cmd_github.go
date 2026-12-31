//go:build !tfm_select || tfm_github

// SPDX-License-Identifier: Apache-2.0
package cmd

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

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
	rateLimitWait := time.Duration(0)
	cmd := &cobra.Command{
		Use:   "github",
		Short: "Import current state to Terraform configuration from GitHub",
		Long:  "Import current state to Terraform configuration from GitHub",
		RunE: func(_ *cobra.Command, _ []string) error {
			if options.Plan && token != "" {
				return fmt.Errorf("github: --token cannot be saved in a plan; use GITHUB_TOKEN instead")
			}
			if rateLimitWait < 0 {
				return fmt.Errorf("github: --rate-limit-wait cannot be negative")
			}
			waits := github_terraforming.NewRateLimitWait(rateLimitWait)
			endpoint := baseURL
			if endpoint == "" {
				endpoint = os.Getenv("GITHUB_BASE_URL")
			}
			scopes, err := githubImportScopes(options, owner)
			if err != nil {
				return err
			}
			for i, organization := range owner {
				provider := &github_terraforming.GithubProvider{RateLimitWait: waits}
				log.Println(provider.GetName() + " importing organization " + organization)
				err := Import(provider, scopes[i], []string{organization, token, endpoint})
				if err != nil {
					return err
				}
			}
			return nil
		},
	}
	cmd.AddCommand(listCmd(newGitHubProvider()))
	baseProviderFlags(cmd.PersistentFlags(), &options, "repositories", "repository=repo-one:repo-two")
	cmd.PersistentFlags().StringVarP(&token, "token", "t", "", "YOUR_GITHUB_TOKEN or env param GITHUB_TOKEN")
	cmd.PersistentFlags().StringSliceVarP(&owner, "owner", "", []string{}, "")
	cmd.PersistentFlags().StringVarP(&baseURL, "base-url", "", "", "")
	cmd.PersistentFlags().DurationVar(&rateLimitWait, "rate-limit-wait", github_terraforming.DefaultRateLimitWait, "longest time in total to wait when GitHub limits the request rate or is not available, such as 1h; 0 never waits")
	return cmd
}

// Validate every owner before starting the first import.
func githubImportScopes(options ImportOptions, owners []string) ([]ImportOptions, error) {
	if len(owners) == 0 {
		return nil, fmt.Errorf("github: --owner is required")
	}
	// Wildcard expansion replaces the explicit selectors.
	selection := ImportPlan{Provider: "github", Options: options}
	if err := selection.checkSelectors(); err != nil {
		return nil, err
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
	if slices.Contains(options.Resources, "*") {
		// Expand even when organization is explicit: delegating to the
		// generic wildcard would also read plain-text environment values.
		aggregate := slices.Contains(options.Resources, "organization")
		options.Resources = slices.DeleteFunc(providerServices(newGitHubProvider()), func(name string) bool {
			return name == "environment_variables" || (name == "organization" && !aggregate)
		})
	}
	return options
}

func newGitHubProvider() terraformutils.ProviderGenerator {
	return &github_terraforming.GithubProvider{}
}
