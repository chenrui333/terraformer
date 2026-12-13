// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"github.com/chenrui333/terraformer/terraformutils"
	terraformerVersion "github.com/chenrui333/terraformer/version"
	"github.com/spf13/cobra"
)

func NewCmdRoot() *cobra.Command {
	cmd := &cobra.Command{
		SilenceUsage:  true,
		SilenceErrors: true,
		Version:       terraformerVersion.Version,
	}
	cmd.PersistentFlags().StringVar(&reportPath, "report", "", "path to write JSON import report")
	cmd.AddCommand(newImportCmd())
	cmd.AddCommand(newPlanCmd())
	cmd.AddCommand(versionCmd)
	return cmd
}

func Execute() error {
	cmd := NewCmdRoot()
	return cmd.Execute()
}

// Each selected provider file contributes both halves of its registration.
// The command/build key and the Terraform provider name may differ (azure/azurerm).
type providerDescriptor struct {
	key     string
	command func(ImportOptions) *cobra.Command
	create  func() terraformutils.ProviderGenerator
}

var providers []providerDescriptor

func registerProvider(key string, command func(ImportOptions) *cobra.Command, create func() terraformutils.ProviderGenerator) {
	if key == "" || command == nil || create == nil {
		panic("invalid provider registration: " + key)
	}
	for _, existing := range providers {
		if existing.key == key {
			panic("duplicate provider registration: " + key)
		}
	}
	providers = append(providers, providerDescriptor{key, command, create})
}

func providerImporterSubcommands() []func(ImportOptions) *cobra.Command {
	commands := make([]func(ImportOptions) *cobra.Command, len(providers))
	for i, provider := range providers {
		commands[i] = provider.command
	}
	return commands
}

func providerGenerators() map[string]func() terraformutils.ProviderGenerator {
	list := make(map[string]func() terraformutils.ProviderGenerator, len(providers))
	for _, descriptor := range providers {
		name := descriptor.create().GetName()
		if name == "" || list[name] != nil {
			panic("invalid or duplicate Terraform provider: " + name)
		}
		list[name] = descriptor.create
	}
	return list
}
