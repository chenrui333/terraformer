// SPDX-License-Identifier: Apache-2.0

package cmd

import "github.com/chenrui333/terraformer/providers/datadog/migration"

func validateDatadogPlan(plan *ImportPlan) error {
	if plan.Provider != "datadog" {
		return nil
	}
	for _, service := range plan.Options.Resources {
		if err := migration.CheckService(service); err != nil {
			return err
		}
	}
	// Wildcard plans and edited selections may only expose retired types in the inventory.
	for service, resources := range plan.ImportedResource {
		if err := migration.CheckService(service); err != nil {
			return err
		}
		for i := range resources {
			if info := resources[i].InstanceInfo; info != nil {
				if err := migration.CheckService(info.Type); err != nil {
					return err
				}
			}
		}
	}
	return nil
}
