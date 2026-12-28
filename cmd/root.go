// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"context"
	"errors"
	"os"
	"os/signal"
	"syscall"

	"github.com/chenrui333/terraformer/cmd/internal/review"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/terraformoutput"
	terraformerVersion "github.com/chenrui333/terraformer/version"
	"github.com/spf13/cobra"
)

func NewCmdRoot() *cobra.Command {
	return newCmdRoot(&importRun{})
}

func newCmdRoot(run *importRun) *cobra.Command {
	cmd := &cobra.Command{
		Use:           "terraformer",
		Short:         "Review infrastructure or generate Terraform configuration and state",
		Example:       "  terraformer adopt --inventory east.json --state network.tfstate\n  terraformer compare before.json after.json --json --detailed-exitcode",
		SilenceUsage:  true,
		SilenceErrors: true,
		Version:       terraformerVersion.Version,
		PersistentPreRunE: func(cmd *cobra.Command, _ []string) error {
			run.ctx = cmd.Context()
			if err := run.checkOutcomeFlags(cmd); err != nil {
				return err
			}
			if err := run.checkReportFile(cmd); err != nil {
				return err
			}
			run.cmd = cmd
			if err := run.ctx.Err(); err != nil {
				return err
			}
			// Reject even a lone --bucket rather than silently writing locally.
			state := cmd.Flags().Lookup("state")
			if cmd.Flags().Changed("bucket") || (state != nil && state.Value.String() == "bucket") {
				return terraformoutput.CheckBucketSupport()
			}
			return nil
		},
		PersistentPostRunE: func(cmd *cobra.Command, _ []string) error {
			if err := run.checkStarted(cmd); err != nil {
				return err
			}
			return run.publishPending()
		},
	}
	cmd.PersistentFlags().StringVar(&run.path, "report", "", "new file for the JSON import report (must not exist)")
	if inventorySource != nil || kubernetesInventory != nil {
		cmd.AddCommand(newInventoryCmd(inventorySource, inventorySourceV2, inventoryECSConfigSource, inventoryManagerSource))
	}
	if inventorySource != nil {
		cmd.Example = "  terraformer inventory aws --region us-east-1 --types aws_vpc\n" + cmd.Example
	}
	cmd.AddCommand(newImportCmd(run))
	cmd.AddCommand(newPlanCmd(run))
	review.AddCommands(cmd, kubernetesGraph)
	cmd.AddCommand(newRecoverCmd())
	return cmd
}

func newRecoverCmd() *cobra.Command {
	var bucket string
	cmd := &cobra.Command{
		Use:   "recover DIRECTORY [DIRECTORY...]",
		Short: "Recover an interrupted output publication",
		Long: "Stop all writers and back up the affected directories first. " +
			"Pass every module directory from the interrupted publication, using the original paths. " +
			"For GCS state, also pass the original --bucket.",
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, paths []string) error {
			var remote *terraformoutput.BucketState
			if bucket != "" {
				remote = &terraformoutput.BucketState{Name: bucket}
			}
			return terraformoutput.Recover(cmd.Context(), paths, remote)
		},
	}
	cmd.Flags().StringVarP(&bucket, "bucket", "b", "", "original GCS state bucket")
	return cmd
}

func Execute() error {
	run := &importRun{}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	// A second interrupt must still terminate a blocked discovery SDK.
	context.AfterFunc(ctx, stop)
	return run.execute(ctx, newCmdRoot(run))
}

// execute runs a command to its report and final error.
func (run *importRun) execute(ctx context.Context, root *cobra.Command) error {
	err := root.ExecuteContext(ctx)
	if err == nil && run.report != nil && run.report.HasFailures() {
		err = errors.New("import reported failures")
	}
	return run.end(err)
}

// end writes the report after the command. A strict refusal has its own exit
// code only if automation can read why.
func (run *importRun) end(err error) error {
	if err != nil {
		run.reportEarly(err)
	}
	_, refused := errors.AsType[*strictError](err)
	if err != nil && !refused && run.report != nil {
		run.report.SetStopped()
	}
	reportErr := run.finish()
	if refused && reportErr != nil {
		err = errors.New(err.Error())
	}
	err = errors.Join(err, reportErr, run.held.close())
	if err != nil && !refused {
		if status := run.status(); status != "" {
			err = errors.Join(err, errors.New(status))
		}
	}
	return err
}

// ExitStatus distinguishes completed reviews and refused strict imports from
// errors needing a diagnostic.
func ExitStatus(err error) (int, error) {
	if _, ok := errors.AsType[*strictError](err); ok {
		return exitStrict, err
	}
	return review.ExitStatus(err)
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
