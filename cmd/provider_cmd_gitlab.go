//go:build !tfm_select || tfm_gitlab

// SPDX-License-Identifier: Apache-2.0
package cmd

import (
	"fmt"
	"log"
	"strconv"
	"strings"

	gitLab_terraforming "github.com/chenrui333/terraformer/providers/gitlab"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/spf13/cobra"
)

func init() {
	registerProvider("gitlab", newCmdGitLabImporter, newGitLabProvider)
}

func newCmdGitLabImporter(options ImportOptions) *cobra.Command {
	token := ""
	baseURL := ""
	groups := []string{}
	subgroups := false
	cmd := &cobra.Command{
		Use:   "gitlab",
		Short: "Import current state to Terraform configuration from GitLab",
		Long:  "Import current state to Terraform configuration from GitLab",
		RunE: func(cmd *cobra.Command, _ []string) error {
			choice := "" // import the named groups only, and report others
			if cmd.Flags().Changed("include-subgroups") {
				choice = strconv.FormatBool(subgroups)
			}
			if subgroups {
				if err := checkGitLabGroups(groups); err != nil {
					return err
				}
			}
			paths, err := scopePaths(options, "gitlab", groups, func(group string) string {
				return strings.ReplaceAll(options.PathPattern, "{provider}", "{provider}/"+group)
			})
			if err != nil {
				return err
			}
			for i, group := range groups {
				provider := newGitLabProvider()
				options := options
				options.PathPattern = paths[i]
				log.Println(provider.GetName() + " importing group " + group)
				err := Import(provider, options, []string{group, token, baseURL, choice})
				if err != nil {
					return err
				}
			}
			return nil
		},
	}
	cmd.AddCommand(listCmd(newGitLabProvider()))
	baseProviderFlags(cmd.PersistentFlags(), &options, "repository", "repository=id1:id2:id4")
	cmd.PersistentFlags().StringVarP(&token, "token", "t", "", "YOUR_GITLAB_TOKEN or env param GITLAB_TOKEN")
	cmd.PersistentFlags().StringSliceVarP(&groups, "group", "", []string{}, "paths to groups")
	cmd.PersistentFlags().StringVarP(&baseURL, "base-url", "", "", "")
	cmd.PersistentFlags().BoolVarP(&subgroups, "include-subgroups", "", false, "also import all subgroups of each group, and their projects")
	return cmd
}

// checkGitLabGroups refuses a group inside another one, because two imports
// would then manage its objects. Only paths show this, not numeric IDs.
func checkGitLabGroups(groups []string) error {
	for _, outer := range groups {
		for _, inner := range groups {
			if strings.HasPrefix(strings.ToLower(inner), strings.ToLower(outer)+"/") {
				return fmt.Errorf("gitlab: --include-subgroups imports %q with %q; name only one of them", inner, outer)
			}
		}
	}
	return nil
}

func newGitLabProvider() terraformutils.ProviderGenerator {
	return &gitLab_terraforming.GitLabProvider{}
}
