//go:build !tfm_select || tfm_panos

// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"errors"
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
	var deviceGroup string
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
				catalog.ExplicitRuleGroup = slices.Contains(options.Resources, "security_policy_rules")
				if catalog.ExplicitRuleGroup && (deviceGroup != "" || slices.Contains(options.Resources, "*") || slices.Contains(options.Excludes, "security_policy_rules")) {
					return errors.New("panos v2: security_policy_rules requires explicit firewall --vsys selection without a wildcard or exclusion")
				}
				services := catalog.GetSupportedService()
				for _, service := range options.Resources {
					if service == "zones" && deviceGroup != "" {
						return errors.New("panos v2: zones require a firewall --vsys")
					}
					if service != "*" && services[service] == nil {
						return errors.New("panos v2: unsupported service; use panos list --panos-v2")
					}
				}
				kind, targets := "vsys", vsys
				if deviceGroup != "" {
					if len(vsys) != 0 {
						return errors.New("panos v2: select either --vsys or --device-group")
					}
					kind, targets = "device_group", []string{deviceGroup}
				}
				if len(targets) != 1 {
					return errors.New("panos v2: select one --vsys or --device-group (including shared)")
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
			if deviceGroup != "" {
				return errors.New("panos: --device-group requires --panos-v2")
			}
			// Check before device selection drops unknown groups and a v2
			// filter silently lets all v1 objects through.
			selection := ImportPlan{Provider: "panos", Options: options}
			if err := selection.checkSelectors(); err != nil {
				return err
			}
			var client interface{}
			var err error
			if len(vsys) == 0 {
				vsys, client, err = panos_terraforming.GetVsysList()
			} else {
				client, err = panos_terraforming.Initialize()
			}
			if err != nil {
				return err
			}

			options.Resources = panos_terraforming.FilterCallableResources(client, options.Resources)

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
	baseProviderFlags(cmd.PersistentFlags(), &options, "firewall_device_config,firewall_networking,firewall_objects,firewall_policy", "")
	cmd.PersistentFlags().StringSliceVarP(&vsys, "vsys", "", []string{}, "")

	return cmd
}

func newPanosProvider() terraformutils.ProviderGenerator {
	return &panos_terraforming.PanosProvider{}
}
