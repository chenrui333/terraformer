// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"fmt"
	"slices"
	"strings"

	"github.com/chenrui333/terraformer/terraformutils"
)

// checkSettings checks the target and the options of a saved plan.
func (plan *ImportPlan) checkSettings() error {
	args, options := plan.Args, plan.Options
	switch plan.Provider {
	case "aws":
		if len(args) != 2 || (len(options.Regions) > 0 && !slices.Contains(options.Regions, args[0])) || options.Profile != args[1] {
			return fmt.Errorf("invalid AWS plan: expected the selected region and profile")
		}
	case "google-beta":
		if len(args) != 3 || args[0] == "" || args[1] == "" || args[2] != "beta" {
			return fmt.Errorf(`invalid google-beta plan: expected region, project and provider type "beta"`)
		}
	case "google":
		if len(args) < 2 || len(args) > 3 || args[0] == "" || args[1] == "" || (len(args) == 3 && args[2] != "") {
			return fmt.Errorf("invalid google plan: expected region, project and no provider type")
		}
	}
	if plan.Provider == "google" || plan.Provider == "google-beta" {
		if (len(options.Regions) > 0 && !slices.Contains(options.Regions, args[0])) ||
			(len(options.Projects) > 0 && !slices.Contains(options.Projects, args[1])) {
			return fmt.Errorf("invalid Google plan: expected the selected region and project")
		}
	}
	return options.validateReplay()
}

// selectProvider returns the provider of a valid plan before its Init, which may
// reach a cloud API or change the process environment.
func (plan *ImportPlan) selectProvider(factories map[string]func() terraformutils.ProviderGenerator) (terraformutils.ProviderGenerator, error) {
	name := plan.Provider
	if name == "google-beta" {
		// Only Google selects a different plugin by argument. Resolve its exact
		// variant through the build's registry, without linking Google in other builds.
		name = "google"
	}
	create, ok := factories[name]
	if !ok {
		return nil, fmt.Errorf("unsupported provider: %s", plan.Provider)
	}
	if err := plan.checkSettings(); err != nil {
		return nil, err
	}
	provider := create()
	if err := plan.validateForPublication(provider); err != nil {
		return nil, err
	}
	if err := plan.checkScope(); err != nil {
		return nil, err
	}
	return provider, nil
}

func (options ImportOptions) validateReplay() error {
	if len(options.Resources) == 0 {
		return fmt.Errorf("missing service selection; regenerate the plan")
	}
	if options.PathPattern == "" || (strings.Contains(options.PathPattern, "{output}") && options.PathOutput == "") {
		return fmt.Errorf("missing output path; regenerate the plan")
	}
	if options.Output != "hcl" && options.Output != "json" {
		return fmt.Errorf("invalid output format; regenerate the plan with hcl or json output")
	}
	return nil
}

func (plan *ImportPlan) matchesProvider(r *terraformutils.Resource) bool {
	if plan.Provider == "" {
		return true // In-memory inventories can omit the enclosing provider.
	}
	if r.Provider != plan.Provider && !strings.EqualFold(terraformutils.ProviderSource(r.Provider), terraformutils.ProviderSource(plan.Provider)) {
		return false
	}
	// Both variants use google_* resource types. Without the explicit beta
	// meta-argument, Terraform selects google even when state uses google-beta.
	switch plan.Provider {
	case "google", "google-beta":
		override, ok := r.Item["provider"]
		return (!ok && plan.Provider == "google") || override == plan.Provider
	}
	return true
}
