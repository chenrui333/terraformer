//go:build !tfm_select || tfm_google

// SPDX-License-Identifier: Apache-2.0
package cmd

import (
	"fmt"
	"log"
	"path/filepath"
	"strings"

	gcp_terraforming "github.com/chenrui333/terraformer/providers/gcp"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/spf13/cobra"
)

func init() {
	registerProvider("google", newCmdGoogleImporter, newGoogleProvider)
}

func newCmdGoogleImporter(options ImportOptions) *cobra.Command {
	providerType := ""
	cmd := &cobra.Command{
		Use:   "google",
		Short: "Import current state to Terraform configuration from Google Cloud",
		Long:  "Import current state to Terraform configuration from Google Cloud",
		RunE: func(_ *cobra.Command, _ []string) error {
			scopes, err := planGoogleImports(options)
			if err != nil {
				return err
			}
			retries := new(gcp_terraforming.RetryBudget)
			for _, scope := range scopes {
				scoped := options
				scoped.PathPattern = scope.pattern
				log.Printf("google importing project %s region %s", scope.project, scope.region)
				if err := Import(&gcp_terraforming.GCPProvider{Regions: options.Regions, Retries: retries}, scoped, []string{scope.region, scope.project, providerType}); err != nil {
					return err
				}
			}
			return nil
		},
	}
	cmd.AddCommand(listCmd(newGoogleProvider()))
	baseProviderFlags(cmd.PersistentFlags(), &options, "firewall,networks", "compute_firewall=id1:id2:id4")
	cmd.PersistentFlags().StringSliceVarP(&options.Regions, "regions", "z", []string{"global"}, "europe-west1,")
	cmd.PersistentFlags().StringSliceVarP(&options.Projects, "projects", "", []string{}, "")
	cmd.PersistentFlags().StringVarP(&providerType, "provider-type", "", "", "beta")
	_ = cmd.MarkPersistentFlagRequired("projects")
	return cmd
}

type googleImportScope struct {
	project, region, pattern string
}

func planGoogleImports(options ImportOptions) ([]googleImportScope, error) {
	validSegment := func(s string) bool {
		return s != "" && s != "." && s != ".." && !strings.ContainsAny(s, `/\{}`) && s == strings.TrimSpace(s)
	}
	if len(options.Projects) == 0 || len(options.Regions) == 0 {
		return nil, fmt.Errorf("google: a project and region are required")
	}
	scopes := make([]googleImportScope, 0, len(options.Projects)*len(options.Regions))
	destinations := make(map[string]bool)
	for _, project := range options.Projects {
		if !validSegment(project) {
			return nil, fmt.Errorf("google: invalid project in --projects")
		}
		for _, region := range options.Regions {
			if !validSegment(region) {
				return nil, fmt.Errorf("google: invalid region in --regions")
			}
			pattern := strings.ReplaceAll(options.PathPattern, "{provider}/{service}", "{provider}/"+project+"/{service}/"+region)
			// The plan and each service substitute the same name across all
			// scopes. A pattern that drops a project or region aliases them.
			path := filepath.Clean(Path(pattern, "google", "terraformer", options.PathOutput))
			if destinations[path] {
				return nil, fmt.Errorf("google: output collision across project/region selections; use distinct scopes and keep {provider}/{service} in --path-pattern")
			}
			destinations[path] = true
			scopes = append(scopes, googleImportScope{project, region, pattern})
		}
	}
	return scopes, nil
}

func newGoogleProvider() terraformutils.ProviderGenerator {
	return &gcp_terraforming.GCPProvider{}
}
