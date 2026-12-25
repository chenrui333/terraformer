//go:build !tfm_select || tfm_aws

// SPDX-License-Identifier: Apache-2.0
package cmd

import (
	"fmt"
	"log"
	"path/filepath"
	"slices"
	"strings"

	awsterraformer "github.com/chenrui333/terraformer/providers/aws"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/terraformoutput"
	"github.com/spf13/cobra"
)

func init() {
	registerProvider("aws", newCmdAwsImporter, newAWSProvider)
	inventorySource = awsterraformer.Inventory
	inventorySourceV2 = awsterraformer.InventoryV2
	awsInventoryTypes = awsterraformer.InventoryTypes()
}

func newCmdAwsImporter(options ImportOptions) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "aws",
		Short: "Import current state to Terraform configuration from AWS",
		Long:  "Import current state to Terraform configuration from AWS",
		RunE: func(_ *cobra.Command, _ []string) error {
			if err := options.validateServiceSelection(newAWSProvider(), nil); err != nil {
				return err
			}
			scopes, err := planAWSImports(options)
			if err != nil {
				return err
			}
			for _, scope := range scopes {
				region := scope.args[0]
				if region == awsterraformer.GlobalRegion || region == awsterraformer.NoRegion {
					log.Println("aws importing default region")
				} else {
					log.Println("aws importing region " + region)
				}
				if err := Import(newAWSProvider(), scope.options, scope.args); err != nil {
					return err
				}
			}
			return nil
		},
	}
	cmd.AddCommand(listCmd(newAWSProvider()))
	baseProviderFlags(cmd.PersistentFlags(), &options, "vpc,subnet,nacl", "elb=id1:id2:id4")

	cmd.PersistentFlags().StringVarP(&options.Profile, "profile", "", "default", "prod")
	cmd.PersistentFlags().StringSliceVarP(&options.Regions, "regions", "", []string{}, "eu-west-1,eu-west-2,us-east-1")
	return cmd
}

type awsImportScope struct {
	options ImportOptions
	args    []string
}

func planAWSImports(options ImportOptions) ([]awsImportScope, error) {
	// Check explicit selectors before wildcard expansion replaces them.
	// Retired filters would otherwise leave unrelated inventory unfiltered.
	selection := ImportPlan{Provider: "aws", Options: options}
	selection.Options.Resources = awsSelection(options.Resources, options.Excludes)
	if err := selection.checkSelectors(); err != nil {
		return nil, err
	}
	if slices.Contains(options.Resources, "*") {
		options.Resources = awsSelection(providerServices(newAWSProvider()), options.Excludes)
	} else {
		options.Resources = selection.Options.Resources
	}
	options.Excludes = nil
	regions := awsSelection(options.Regions, nil)

	var scopes []awsImportScope
	add := func(resources []string, region, pattern, suffix string) {
		if len(resources) == 0 {
			return
		}
		scoped := options
		scoped.Resources = resources
		if region != awsterraformer.NoRegion {
			scoped.Regions = []string{region}
		}
		scoped.PathPattern = pattern
		if suffix != "" {
			scoped.PathPattern = strings.TrimSuffix(pattern, "/") + "/" + suffix + "/"
		}
		scopes = append(scopes, awsImportScope{scoped, []string{region, options.Profile}})
	}

	pattern := options.PathPattern
	if len(regions) == 0 {
		// Let the SDK resolve the implicit region for all services together.
		add(options.Resources, awsterraformer.NoRegion, pattern, "")
	} else {
		global, east, chatbot, once, regional := parseAndGroupResources(options.Resources)
		add(global, awsterraformer.GlobalRegion, pattern, "")
		eastSuffix := ""
		if len(global) != 0 {
			eastSuffix = "east-only"
		}
		add(east, awsterraformer.MainRegionPublicPartition, pattern, eastSuffix)

		// Plans use "terraformer" in place of {service}. Region alone can't
		// distinguish multiple passes through the same endpoint.
		addRegional := func(resources []string, region, base, prefix string) {
			suffix := ""
			if len(resources) != len(options.Resources) {
				suffix = prefix + region
			} else if len(regions) > 1 {
				suffix = region
			}
			add(resources, region, base, suffix)
		}
		if len(chatbot) > 0 {
			base := chatbotPathPattern(pattern)
			for _, region := range chatbotImportRegions(regions) {
				addRegional(chatbot, region, base, "chatbot-")
			}
		}
		addRegional(once, regions[0], pattern, "regional-once-")
		for _, region := range regions {
			addRegional(regional, region, pattern, "")
		}
	}
	if err := validateAWSDestinations(scopes); err != nil {
		return nil, err
	}
	return scopes, nil
}

// Preserve selection order: regional-once services use the first requested region.
func awsSelection(values, excludes []string) []string {
	seen := make(map[string]bool, len(values)+len(excludes))
	for _, value := range excludes {
		seen[value] = true
	}
	selected := make([]string, 0, len(values))
	for _, value := range values {
		if !seen[value] {
			seen[value] = true
			selected = append(selected, value)
		}
	}
	return selected
}

func validateAWSDestinations(scopes []awsImportScope) error {
	plans := make(map[string]bool)
	directories := make(map[string]bool)
	keys := make(map[string]bool)
	for _, scope := range scopes {
		options := scope.options
		if options.Plan {
			file := filepath.Join(Path(options.PathPattern, "aws", "terraformer", options.PathOutput), "plan.json")
			if plans[file] {
				return fmt.Errorf("AWS plan collision at %q", file)
			}
			plans[file] = true
		}
		// Check replay destinations too. Without {service}, ImportFromPlan
		// deliberately combines all services in this scope into one state.
		services := options.Resources
		if !strings.Contains(options.PathPattern, "{service}") {
			services = []string{""}
		}
		for _, service := range services {
			path := Path(options.PathPattern, "aws", service, options.PathOutput)
			if options.State == "bucket" {
				bucket := terraformoutput.BucketState{Name: options.Bucket}
				key := bucket.BucketPrefix(path) + "/default.tfstate"
				if keys[key] {
					return fmt.Errorf("AWS bucket state collision at %q", key)
				}
				keys[key] = true
			}
			dir := filepath.Clean(path)
			if directories[dir] {
				return fmt.Errorf("AWS output collision at %q; choose a distinct --path-pattern", dir)
			}
			directories[dir] = true
		}
	}
	return nil
}

// returns global, east-only, chatbot, regional-once, regional resources
func parseAndGroupResources(allResources []string) ([]string, []string, []string, []string, []string) {
	var globalResources, eastOnlyResources, chatbotResources, regionalOnceResources, regionalResources []string
	for _, resourceName := range allResources {
		switch {
		case slices.Contains(awsterraformer.SupportedGlobalResources, resourceName):
			globalResources = append(globalResources, resourceName)
		case slices.Contains(awsterraformer.SupportedEastOnlyResources, resourceName):
			eastOnlyResources = append(eastOnlyResources, resourceName)
		case slices.Contains(awsterraformer.SupportedChatbotResources, resourceName):
			chatbotResources = append(chatbotResources, resourceName)
		case slices.Contains(awsterraformer.SupportedRegionalOnceResources, resourceName):
			regionalOnceResources = append(regionalOnceResources, resourceName)
		default:
			regionalResources = append(regionalResources, resourceName)
		}
	}
	return globalResources, eastOnlyResources, chatbotResources, regionalOnceResources, regionalResources
}

func chatbotPathPattern(pathPattern string) string {
	if strings.Contains(pathPattern, "{service}") {
		return pathPattern
	}
	if strings.Contains(pathPattern, "{provider}") {
		return strings.Replace(pathPattern, "{provider}", "{provider}/{service}", 1)
	}
	if strings.HasSuffix(pathPattern, "/") {
		return pathPattern + "{service}/"
	}
	return pathPattern + "/{service}/"
}

func chatbotImportRegions(regions []string) []string {
	seen := map[string]bool{}
	result := make([]string, 0, len(regions))
	for _, region := range regions {
		effectiveRegion := awsterraformer.ChatbotAPIRegion(region)
		if seen[effectiveRegion] {
			continue
		}
		seen[effectiveRegion] = true
		result = append(result, effectiveRegion)
	}
	return result
}

func newAWSProvider() terraformutils.ProviderGenerator {
	return &awsterraformer.AWSProvider{}
}
