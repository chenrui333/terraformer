// SPDX-License-Identifier: Apache-2.0
package cmd

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
	"github.com/chenrui333/terraformer/terraformutils/terraformoutput"
	terraformerVersion "github.com/chenrui333/terraformer/version"
	"github.com/spf13/cobra"
)

type ImportPlan struct {
	Version          string
	Provider         string
	ProviderSource   string `json:",omitempty"`
	Options          ImportOptions
	Args             []string
	ImportedResource map[string][]terraformutils.Resource
}

func newPlanCmd(run *importRun) *cobra.Command {
	options := ImportOptions{
		run:  run,
		Plan: true,
	}
	cmd := &cobra.Command{
		Use:           "plan",
		Short:         "Plan to import current state to Terraform configuration",
		Long:          "Plan to import current state to Terraform configuration",
		SilenceUsage:  true,
		SilenceErrors: false,
		//Version:       version.String(),
	}

	for _, subcommand := range providerImporterSubcommands() {
		cmd.AddCommand(subcommand(options))
	}
	return cmd
}

func newCmdPlanImporter(options ImportOptions) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "plan",
		Short: "Import planned state to Terraform configuration",
		Long:  "Import planned state to Terraform configuration",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) (err error) {
			report := options.startReport()
			service := "plan"
			defer func() {
				if err != nil {
					// Plan arguments and provider diagnostics may contain credentials.
					report.Add(importreport.ResourceEvent{
						Service: service, Status: importreport.StatusFailed,
						Category: importreport.ClassifyError(err), Error: "plan replay failed",
					})
				}
			}()
			plan, err := LoadPlanfile(args[0])
			if err != nil {
				return err
			}

			plan.Options.run = options.run
			if err := options.context().Err(); err != nil {
				return err
			}
			service = plan.Provider
			provider, err := initPlanProvider(plan.Provider, plan.Args, providerGenerators())
			if err != nil {
				return err
			}

			for _, name := range plan.Options.Resources {
				if err := options.context().Err(); err != nil {
					return err
				}
				if err = provider.InitService(name, options.Verbose); err != nil {
					service = name
					return err
				}
			}

			if err := ImportFromPlan(provider, plan); err != nil {
				return err
			}
			for name := range plan.ImportedResource {
				report.Add(importreport.ResourceEvent{Service: name, Status: importreport.StatusSuccess})
			}
			plan.recordPublished(report)
			return nil
		},
	}
	return cmd
}

func LoadPlanfile(path string) (*ImportPlan, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	plan := &ImportPlan{}
	dec := json.NewDecoder(f)
	dec.UseNumber()
	dec.DisallowUnknownFields()
	if err := dec.Decode(plan); err != nil {
		return nil, err
	}

	if err := dec.Decode(new(json.RawMessage)); err != io.EOF {
		return nil, fmt.Errorf("unexpected content after the plan; regenerate the plan")
	}
	if err := validateDatadogPlan(plan); err != nil {
		return nil, err
	}
	if err := plan.checkProviderSource(); err != nil {
		return nil, err
	}

	// Older plans need recovery guidance before the generic version check.
	switch plan.Provider {
	case "metal", "alicloud":
		return nil, fmt.Errorf("the %q provider was removed; use the exact Terraformer build that created this plan (version %q)", plan.Provider, plan.Version)
	case "aws":
		for _, service := range plan.Options.Resources {
			if err := checkAWSPlanService(service); err != nil {
				return nil, err
			}
		}
		for service := range plan.ImportedResource {
			if err := checkAWSPlanService(service); err != nil {
				return nil, err
			}
		}
	}

	if plan.Version != terraformerVersion.Version {
		return nil, fmt.Errorf("planfile version did not match. expected: %s, actual: %s", terraformerVersion.Version, plan.Version)
	}

	return plan, nil
}

func (plan *ImportPlan) checkProviderSource() error {
	// A version like "dev" does not identify the publisher used at discovery.
	switch plan.Provider {
	case "metal", "alicloud":
		return nil // The removal diagnostic below supersedes a publisher mismatch.
	case "octopusdeploy":
		for _, service := range plan.Options.Resources {
			if err := checkOctopusService(service); err != nil {
				return err
			}
		}
		for service := range plan.ImportedResource {
			if err := checkOctopusService(service); err != nil {
				return err
			}
		}
	case "fastly":
		for _, resources := range plan.ImportedResource {
			for _, r := range resources {
				if r.InstanceInfo != nil && strings.HasSuffix(r.InstanceInfo.Type, "_v1") {
					return fmt.Errorf("obsolete Fastly resource %q; regenerate the plan with the current Fastly provider", r.InstanceInfo.Type)
				}
			}
		}
	}
	requiresSource := plan.Provider == "octopusdeploy" || plan.Provider == "xenorchestra"
	want := terraformutils.ProviderSource(plan.Provider)
	if (requiresSource || plan.ProviderSource != "") && !strings.EqualFold(plan.ProviderSource, want) {
		return fmt.Errorf("missing or incompatible plan provider source for %q; initialize %s and regenerate the plan", plan.Provider, want)
	}
	return nil
}

func checkOctopusService(service string) error {
	switch service {
	case "accounts", "certificates", "feeds":
		return fmt.Errorf("the Octopus Deploy service %q was removed; regenerate the plan without it", service)
	}
	return nil
}

func checkAWSPlanService(service string) error {
	switch service {
	case "appmesh", "media_store", "opsworks", "pinpoint", "qldb", "waf", "waf_regional":
		return fmt.Errorf("AWS shut down %q; regenerate the plan without that service or use the original Terraformer build for offline recovery", service)
	}
	return nil
}

func ExportPlanFile(plan *ImportPlan, path, filename string) (result error) {
	if err := plan.validateResources(); err != nil {
		return err
	}
	plan.Version = terraformerVersion.Version
	plan.ProviderSource = terraformutils.ProviderSource(plan.Provider)

	planfilePath := filepath.Join(path, filename)
	log.Println("Saving planfile to", planfilePath)

	if err := os.MkdirAll(path, 0o700); err != nil {
		return err
	}
	if !filepath.IsLocal(filename) || filepath.Base(filename) != filename || filename == "." {
		return fmt.Errorf("invalid plan filename %q", filename)
	}
	// Serialize the whole read/check/publish transaction, not just the rename.
	lock := planfilePath + ".lock"
	if err := os.Mkdir(lock, 0o700); err != nil {
		return fmt.Errorf("cannot reserve plan; check for an active or interrupted export: %w", err)
	}
	defer func() {
		if err := os.Remove(lock); err != nil {
			result = errors.Join(result, fmt.Errorf("release plan lock: %w", err))
		}
	}()
	previous, err := os.Lstat(planfilePath)
	if err == nil {
		if !previous.Mode().IsRegular() {
			return fmt.Errorf("refusing to replace non-regular plan %s", planfilePath)
		}
		old, err := LoadPlanfile(planfilePath)
		if err != nil {
			return fmt.Errorf("refusing to replace unrecognized plan %s: %w", planfilePath, err)
		}
		if err := terraformoutput.CheckReplacement(old.outputOwner(), plan.outputOwner(), old.serviceCounts(), plan.serviceCounts()); err != nil {
			return fmt.Errorf("cannot replace %s: %w", planfilePath, err)
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	// Preserve the previous plan until encoding and close both succeed.
	f, err := os.CreateTemp(path, ".plan-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	enc := json.NewEncoder(f)
	enc.SetIndent("", "\t")
	if err := enc.Encode(plan); err != nil {
		return errors.Join(err, f.Close())
	}
	if err := errors.Join(f.Sync(), f.Close()); err != nil {
		return err
	}
	if err := os.Chmod(path, 0o700); err != nil {
		return err
	}
	if err := plan.Options.context().Err(); err != nil {
		return err
	}
	if previous == nil {
		return os.Link(f.Name(), planfilePath)
	}
	current, err := os.Lstat(planfilePath)
	if err != nil {
		return err
	}
	if !os.SameFile(previous, current) {
		return fmt.Errorf("plan changed while writing %s", planfilePath)
	}
	return os.Rename(f.Name(), planfilePath)
}
