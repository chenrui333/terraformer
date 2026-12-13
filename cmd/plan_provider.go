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
	switch name {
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
	provider := create()
	if err := provider.Init(args); err != nil {
		return nil, err
	}
	return provider, nil
}
