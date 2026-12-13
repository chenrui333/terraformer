// SPDX-License-Identifier: Apache-2.0
package cmd

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/chenrui333/terraformer/terraformutils"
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

func newPlanCmd() *cobra.Command {
	options := ImportOptions{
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
		RunE: func(_ *cobra.Command, args []string) error {
			plan, err := LoadPlanfile(args[0])
			if err != nil {
				return err
			}

			provider, err := initPlanProvider(plan.Provider, plan.Args, providerGenerators())
			if err != nil {
				return err
			}

			for _, service := range plan.Options.Resources {
				if err = provider.InitService(service, options.Verbose); err != nil {
					return err
				}
			}

			return ImportFromPlan(provider, plan)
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

func ExportPlanFile(plan *ImportPlan, path, filename string) error {
	plan.Version = terraformerVersion.Version
	plan.ProviderSource = terraformutils.ProviderSource(plan.Provider)

	planfilePath := filepath.Join(path, filename)
	log.Println("Saving planfile to", planfilePath)

	if err := os.MkdirAll(path, 0o700); err != nil {
		return err
	}
	// MkdirAll leaves an existing directory's mode alone; tighten one created by older releases.
	if err := os.Chmod(path, 0o700); err != nil {
		return err
	}

	f, err := openPrivateFile(planfilePath)
	if err != nil {
		return err
	}

	enc := json.NewEncoder(f)
	enc.SetIndent("", "\t")
	if err := enc.Encode(plan); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// openPrivateFile truncates or creates name with owner-only permissions.
// Plan and state files can contain provider credentials and resource secrets.
func openPrivateFile(name string) (*os.File, error) {
	f, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return nil, err
	}
	// OpenFile applies the mode only on creation; tighten files written by older releases.
	if err := f.Chmod(0o600); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

func writePrivateFile(name string, data []byte) error {
	f, err := openPrivateFile(name)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}
