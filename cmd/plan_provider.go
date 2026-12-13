// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"fmt"
	"slices"
	"strings"

	"github.com/chenrui333/terraformer/terraformutils"
)

func (plan *ImportPlan) initProvider(factories map[string]func() terraformutils.ProviderGenerator) (terraformutils.ProviderGenerator, error) {
	name, args := plan.Provider, plan.Args
	options := plan.Options
	factoryName := name
	// Only Google selects a different plugin by argument. Resolve its exact
	// variant through the build's registry, without linking Google in other builds.
	switch name {
	case "aws":
		if len(args) != 2 || (len(options.Regions) > 0 && !slices.Contains(options.Regions, args[0])) || options.Profile != args[1] {
			return nil, fmt.Errorf("invalid AWS plan: expected the selected region and profile")
		}
	case "google-beta":
		if len(args) != 3 || args[0] == "" || args[1] == "" || args[2] != "beta" {
			return nil, fmt.Errorf(`invalid google-beta plan: expected region, project and provider type "beta"`)
		}
		factoryName = "google"
	case "google":
		if len(args) < 2 || len(args) > 3 || args[0] == "" || args[1] == "" || (len(args) == 3 && args[2] != "") {
			return nil, fmt.Errorf("invalid google plan: expected region, project and no provider type")
		}
	}
	create, ok := factories[factoryName]
	if !ok {
		return nil, fmt.Errorf("unsupported provider: %s", name)
	}
	if factoryName == "google" {
		if (len(options.Regions) > 0 && !slices.Contains(options.Regions, args[0])) ||
			(len(options.Projects) > 0 && !slices.Contains(options.Projects, args[1])) {
			return nil, fmt.Errorf("invalid Google plan: expected the selected region and project")
		}
	}
	if err := options.validateReplay(); err != nil {
		return nil, err
	}
	provider := create()
	// Init may reach a cloud API or change process environment. Reject
	// incomplete inventories and obsolete provider ownership first.
	if err := plan.validateForPublication(provider); err != nil {
		return nil, err
	}
	if validator, ok := provider.(importFilterValidator); ok {
		if err := validator.ValidateFilters(options.Filter, options.Resources); err != nil {
			return nil, err
		}
	}
	if err := initSavedProvider(provider, args); err != nil {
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
