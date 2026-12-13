// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"fmt"
	"strings"

	"github.com/chenrui333/terraformer/providers/datadog/migration"
	"github.com/chenrui333/terraformer/terraformutils"
)

// Check the saved selections, not just the service keys: plans are editable,
// and a renamed group can still contain obsolete types or typed filters.
func (plan *ImportPlan) checkSelectors() error {
	var service, resource func(string) error
	switch plan.Provider {
	case "aws":
		service, resource = checkAWSPlanService, checkAWSPlanResource
	case "datadog":
		service, resource = migration.CheckService, migration.CheckService
	case "octopusdeploy":
		service, resource = checkOctopusService, checkOctopusService
	case "fastly":
		// service_v1 is still a valid CLI group, but not a resource type.
		resource = func(name string) error {
			if strings.HasSuffix(name, "_v1") {
				return fmt.Errorf("obsolete Fastly resource %q; regenerate the plan with the current Fastly provider", name)
			}
			return nil
		}
	default:
		return nil
	}
	if service != nil {
		for _, name := range plan.Options.Resources {
			if err := service(name); err != nil {
				return err
			}
		}
	}
	for name, rows := range plan.ImportedResource {
		if service != nil {
			if err := service(name); err != nil {
				return err
			}
		}
		for i := range rows {
			if info := rows[i].InstanceInfo; info != nil {
				if err := resource(info.Type); err != nil {
					return err
				}
			}
		}
	}
	filters, err := terraformutils.ParseFilters(plan.Options.Filter)
	if err != nil {
		return fmt.Errorf("invalid %s plan filter; regenerate the plan", plan.Provider)
	}
	for _, filter := range filters {
		if err := resource(filter.ServiceName); err != nil {
			return err
		}
	}
	return nil
}

func checkOctopusService(name string) error {
	switch strings.TrimPrefix(name, "octopusdeploy_") {
	case "accounts", "certificates", "feeds", "account", "certificate", "feed":
		return fmt.Errorf("the Octopus Deploy service %q was removed; regenerate the plan without it", name)
	}
	return nil
}

func checkAWSPlanResource(name string) error {
	name = strings.TrimPrefix(name, "aws_")
	family, _, _ := strings.Cut(name, "_")
	switch {
	case strings.HasPrefix(name, "media_store_"):
		family = "media_store"
	case family == "wafregional":
		family = "waf_regional"
	}
	return checkAWSPlanService(family)
}

func checkAWSPlanService(service string) error {
	switch service {
	case "appmesh", "media_store", "opsworks", "pinpoint", "qldb", "waf", "waf_regional":
		return fmt.Errorf("AWS shut down %q; regenerate the plan without that service or use the original Terraformer build for offline recovery", service)
	}
	return nil
}
