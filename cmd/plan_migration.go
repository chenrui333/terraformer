// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	azuremigration "github.com/chenrui333/terraformer/providers/azure/migration"
	"github.com/chenrui333/terraformer/providers/datadog/migration"
	gcpmigration "github.com/chenrui333/terraformer/providers/gcp/migration"
	ionosmigration "github.com/chenrui333/terraformer/providers/ionoscloud/migration"
	"github.com/chenrui333/terraformer/terraformutils"
)

// Check the saved selections, not just the service keys: plans are editable,
// and a renamed group can still contain obsolete types or typed filters.
func (plan *ImportPlan) checkSelectors() error {
	var service, resource func(string) error
	var filterAlias string
	switch plan.Provider {
	case "panos":
		// The v2 adapter only accepts fresh imports. Never interpret a saved
		// v2 location as a v1 vsys, even after a service was renamed.
		fresh := errors.New("panos: v2 objects require a fresh import with --panos-v2; saved plans require v1")
		if plan.isReplay() {
			if len(plan.Args) == 0 || strings.Contains(plan.Args[0], ":") {
				return fresh
			}
			// The same vsys name exists on other devices. A v2 location also
			// has two arguments, but never a hash in the second.
			if endpoint, err := hex.DecodeString(plan.Args[len(plan.Args)-1]); err != nil || len(plan.Args) != 2 || len(endpoint) != 32 {
				return errors.New("panos: plan has no device endpoint; it needs a fresh import (v1 or --panos-v2) in a separate destination")
			}
		}
		service = func(name string) error {
			// V1 groups are named for the device type that provides them.
			if !strings.HasPrefix(name, "firewall_") && !strings.HasPrefix(name, "panorama_") && name != "*" {
				return fresh
			}
			return nil
		}
		resource = func(name string) error {
			switch strings.TrimPrefix(name, "panos_") {
			case "address", "application", "external_dynamic_list", "nat_policy_rules", "schedule", "security_policy_rules", "service",
				"virtual_router_static_route_ipv4", "virtual_router_static_route_ipv6":
				return fresh
			}
			return nil
		}
	case "aws":
		service, resource = checkAWSPlanService, checkAWSPlanResource
	case "azurerm":
		resource = azuremigration.CheckResource
	case "google", "google-beta":
		service, resource = gcpmigration.CheckSelector, gcpmigration.CheckSelector
	case "cloudflare", "github", "gitlab", "keycloak", "ibm", "vault", "okta", "rabbitmq", "tencentcloud":
		service, resource = plan.checkRetiredName, plan.checkRetiredName
	case "datadog":
		service, resource = migration.CheckService, migration.CheckService
	case "octopusdeploy":
		service, resource = checkOctopusService, checkOctopusService
	case "ionoscloud":
		service, resource = ionosmigration.CheckService, ionosmigration.CheckService
	case "honeycombio", "logzio":
		// Legacy names still select the new resources in discovery filters.
		// Only a stored resource of the retired type needs migration.
		filterAlias = "honeycombio_board"
		replacement := "honeycombio_flexible_board"
		if plan.Provider == "logzio" {
			filterAlias, replacement = "logzio_alert", "logzio_alert_v2"
		}
		resource = func(name string) error {
			if name == filterAlias {
				return fmt.Errorf("%s was retired; regenerate the plan in a new directory for %s and reconcile state instead of renaming the old type", name, replacement)
			}
			return nil
		}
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
				if err := checkSavedRow(&rows[i]); err != nil {
					return err
				}
			}
		}
	}
	for i, raw := range plan.Options.Filter {
		filters, err := terraformutils.ParseFilter(raw)
		if err != nil {
			// Even a redacted filter can include user-supplied keys.
			if cause, ok := errors.AsType[*terraformutils.FilterParseError](err); ok {
				return fmt.Errorf("invalid %s plan filter at index %d: %w; regenerate the plan", plan.Provider, i, cause)
			}
			return fmt.Errorf("invalid %s plan filter at index %d; regenerate the plan", plan.Provider, i)
		}
		// FastlyService expands the service_v1=ID shorthand to both VCL
		// and Compute. Type= selectors still name actual Terraform types.
		if plan.Provider == "fastly" && strings.HasPrefix(strings.TrimPrefix(raw, "fastly_"), "service_v1=") {
			continue
		}
		for _, filter := range filters {
			if filterAlias != "" && filter.ServiceName == filterAlias {
				continue
			}
			if err := resource(filter.ServiceName); err != nil {
				return err
			}
			if plan.Provider == "panos" && filter.FieldPath == "id" {
				// Even a shared resource type (or an untyped filter) can
				// identify the v2 adapter by its encoded location.
				for _, id := range filter.AcceptableValues {
					var object struct {
						Location map[string]any `json:"location"`
						Name     string         `json:"name"`
						Names    []string       `json:"names"`
					}
					if data, err := base64.StdEncoding.DecodeString(id); err == nil &&
						json.Unmarshal(data, &object) == nil && object.Location != nil && (object.Name != "" || len(object.Names) != 0) {
						return errors.New("panos: v2 object IDs require a fresh import with --panos-v2")
					}
				}
			}
		}
	}
	return nil
}

func checkOctopusService(name string) error {
	switch strings.TrimPrefix(name, "octopusdeploy_") {
	case "accounts", "certificates", "feeds", "account", "certificate", "feed":
		return fmt.Errorf("the Octopus Deploy provider no longer supports %q; regenerate the plan without it", name)
	}
	return nil
}

func checkAWSPlanResource(name string) error {
	name = strings.TrimPrefix(name, "aws_")
	family, _, _ := strings.Cut(name, "_")
	switch {
	case name == "chimesdkvoice_voice_profile_domain", name == "sagemaker_device_fleet":
		return checkAWSPlanService(name)
	case name == "connect_bot_association":
		return errors.New("aws_connect_bot_association used retired Lex V1 bots; regenerate the Connect plan without that association in a new output directory")
	case name == "main_route_table_association":
		return errors.New("aws_main_route_table_association cannot recover the original main route table; back up state, stop managing the association without destroying it, then regenerate the plan in a new output directory")
	case name == "appsync_api_key":
		return errors.New("the ID of aws_appsync_api_key is the key itself; secure old files, rotate the key and regenerate the plan in a new output directory")
	case strings.HasPrefix(name, "media_store_"):
		family = "media_store"
	case family == "wafregional":
		family = "waf_regional"
	}
	return checkAWSPlanService(family)
}

func checkAWSPlanService(service string) error {
	switch service {
	case "aws_chimesdkvoice_voice_profile_domain", "chimesdkvoice_voice_profile_domain":
		return errors.New("AWS shut down Chime SDK Voice Analytics; regenerate the plan without aws_chimesdkvoice_voice_profile_domain in a new output directory")
	case "aws_sagemaker_device_fleet", "sagemaker_device_fleet":
		return errors.New("AWS shut down SageMaker Edge Manager; regenerate the plan without aws_sagemaker_device_fleet in a new output directory")
	case "appmesh", "lex", "media_store", "opsworks", "pinpoint", "qldb", "waf", "waf_regional":
		return fmt.Errorf("AWS shut down %q; regenerate the plan without that service in a new output directory or use the original Terraformer build for offline recovery", service)
	}
	return nil
}
