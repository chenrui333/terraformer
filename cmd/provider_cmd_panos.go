//go:build !tfm_select || tfm_panos

// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"

	panos_terraforming "github.com/chenrui333/terraformer/providers/panos"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/spf13/cobra"
)

func init() {
	registerProvider("panos", newCmdPanosImporter, newPanosProvider)
}

func newCmdPanosImporter(options ImportOptions) *cobra.Command {
	vsys := []string{}
	var deviceGroup, template, templateStack string
	var ngfw bool
	catalog := &panos_terraforming.PanosProvider{}
	cmd := &cobra.Command{
		Use:   "panos",
		Short: "Import current state to Terraform configuration from a PAN-OS",
		Long:  "Import current state to Terraform configuration from a PAN-OS",
		RunE: func(_ *cobra.Command, _ []string) error {
			if catalog.V2 {
				if options.Plan {
					return errors.New("panos v2: use a fresh import, not a saved plan")
				}
				var kinds, targets []string
				add := func(kind, name string) {
					if name != "" {
						kinds, targets = append(kinds, kind), append(targets, name)
					}
				}
				for _, name := range vsys {
					add("vsys", name)
				}
				add("device_group", deviceGroup)
				add("template", template)
				add("template_stack", templateStack)
				if ngfw {
					add("ngfw", "localhost.localdomain")
				}
				if kinds = slices.Compact(kinds); len(kinds) > 1 {
					return errors.New("panos v2: select either --vsys, --device-group, --ngfw, --template or --template-stack")
				}
				if len(targets) != 1 {
					return errors.New("panos v2: select one --vsys, --device-group (including shared), --ngfw, --template or --template-stack")
				}
				kind := kinds[0]
				catalog.RuleGroups = nil
				for _, service := range options.Resources {
					if service == "*" {
						continue
					}
					if err := panos_terraforming.CheckLocation(service, kind); err != nil {
						return err
					}
					if strings.HasSuffix(service, "_policy_rules") {
						if slices.Contains(options.Resources, "*") || slices.Contains(options.Excludes, service) {
							return fmt.Errorf("panos v2: %s requires explicit firewall --vsys selection without a wildcard or exclusion", service)
						}
						catalog.RuleGroups = append(catalog.RuleGroups, service)
					}
				}
				paths, err := scopePaths(options, "panos", targets, func(v string) string {
					return strings.ReplaceAll(options.PathPattern, "{provider}", "{provider}/v2/"+kind+"/"+v)
				})
				if err != nil {
					return err
				}
				options.PathPattern = paths[0]
				return Import(catalog, options, []string{kind, targets[0]})
			}
			if deviceGroup != "" || template != "" || templateStack != "" || ngfw {
				return errors.New("panos: selecting --device-group, --ngfw, --template or --template-stack requires --panos-v2")
			}
			// Check before device selection drops unknown groups and a v2
			// filter silently lets all v1 objects through.
			selection := ImportPlan{Provider: "panos", Options: options}
			if err := selection.checkSelectors(); err != nil {
				return err
			}
			vsys, client, err := panos_terraforming.SelectVsys(vsys)
			if err != nil {
				return err
			}

			requested := options.Resources
			options.Resources = panos_terraforming.FilterCallableResources(client, requested)
			if !slices.Contains(requested, "*") {
				options.dropped = slices.DeleteFunc(slices.Clone(requested), func(name string) bool {
					return slices.Contains(options.Resources, name) || slices.Contains(options.Excludes, name)
				})
			}

			paths, err := scopePaths(options, "panos", vsys, func(v string) string {
				return strings.ReplaceAll(options.PathPattern, "{provider}", "{provider}/"+v)
			})
			if err != nil {
				return err
			}
			for i, v := range vsys {
				provider := newPanosProvider()
				log.Println(provider.GetName() + " importing VSYS " + v)
				options := options
				options.PathPattern = paths[i]

				err := Import(provider, options, []string{v})
				if err != nil {
					return err
				}
			}

			return nil
		},
	}

	cmd.AddCommand(listCmd(catalog))
	cmd.PersistentFlags().BoolVar(&catalog.V2, "panos-v2", false, "Fresh v2 object imports (requires PaloAltoNetworks/panos 2.0.15)")
	cmd.PersistentFlags().StringVar(&deviceGroup, "device-group", "", "Panorama device group or shared (v2 only)")
	cmd.PersistentFlags().BoolVar(&ngfw, "ngfw", false, "Network configuration of the connected firewall (v2 only)")
	cmd.PersistentFlags().StringVar(&template, "template", "", "Panorama template with network configuration (v2 only)")
	cmd.PersistentFlags().StringVar(&templateStack, "template-stack", "", "Panorama template stack with network configuration (v2 only)")
	baseProviderFlags(cmd.PersistentFlags(), &options, "firewall_device_config,firewall_networking,firewall_objects,firewall_policy", "")
	cmd.PersistentFlags().StringSliceVarP(&vsys, "vsys", "", []string{}, "")

	return cmd
}

func newPanosProvider() terraformutils.ProviderGenerator {
	return &panos_terraforming.PanosProvider{}
}
