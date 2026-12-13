// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"fmt"

	"github.com/chenrui333/terraformer/terraformutils"
)

func initPlanProvider(name string, args []string, factories map[string]func() terraformutils.ProviderGenerator) (terraformutils.ProviderGenerator, error) {
	factoryName := name
	// Only Google selects a different plugin by argument. Resolve its exact
	// variant through the build's registry, without linking Google in other builds.
	if name == "google" || name == "google-beta" {
		factoryName = "google"
		if len(args) < 2 || len(args) > 3 || args[0] == "" || args[1] == "" {
			return nil, fmt.Errorf("invalid %s plan: expected region, project and optional provider type", name)
		}
		variant := ""
		if len(args) == 3 {
			variant = args[2]
		}
		if (name == "google-beta" && variant != "beta") || (name == "google" && variant != "") {
			return nil, fmt.Errorf("invalid %s plan: provider type does not match provider name", name)
		}
	}
	create, ok := factories[factoryName]
	if !ok {
		return nil, fmt.Errorf("unsupported provider: %s", name)
	}
	provider := create()
	if err := provider.Init(args); err != nil {
		return nil, err
	}
	return provider, nil
}
