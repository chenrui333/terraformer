// SPDX-License-Identifier: Apache-2.0

package review

import (
	"context"
	"errors"
	"os"
	"runtime/debug"
	"slices"

	"github.com/chenrui333/terraformer/internal/document"
	"github.com/chenrui333/terraformer/internal/upgrade"
	"github.com/spf13/cobra"
)

func newUpgradeReviewCmd() *cobra.Command {
	var in upgrade.Input
	var format, private string
	var detailed bool
	cmd := &cobra.Command{Use: "upgrade-review --old FOLDER --new FOLDER",
		Short: "Compare the output of an older Terraformer with a new one offline",
		Long: `Compare the output of an older Terraformer with a new one offline.

Import into a new, empty folder first. Then compare both folders before you use the
new configuration with the old state. The command reads the files that you name. It
does not run Terraform, use the network or change a file.

Findings from a plan and guesses from files are separate lists. A report without
findings does not mean that an apply changes nothing. With --detailed-exitcode, exit 2
means findings and 3 means that evidence is incomplete, with or without findings.`,
		Example: `  terraformer upgrade-review --old generated-0.21 --new generated-0.23 --format markdown
  terraformer upgrade-review --old-state old.tfstate --new generated --plan plan.json --detailed-exitcode
  terraformer upgrade-review --old before --new after --private-report addresses.json --format html > review.html`,
		// Cobra would echo the argument, which may be a private path.
		Args: func(_ *cobra.Command, args []string) error {
			if len(args) > 0 {
				return errors.New("upgrade-review takes no arguments; use --old and --new")
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := checkUpgrade(cmd, &in, format, private); err != nil {
				return err
			}
			in.Private = private != ""
			// Most garbage is text of a file that was just read. Collecting it
			// earlier takes 5% more time and saves a fifth of the memory.
			if os.Getenv("GOGC") == "" {
				defer debug.SetGCPercent(debug.SetGCPercent(50))
			}
			report, err := upgrade.Run(cmd.Context(), in)
			if input, ok := errors.AsType[upgrade.InputError](err); ok {
				return errors.New(input.Error() + ": " + fileProblem(input.Cause))
			}
			if err != nil {
				return err
			}
			defer catchBrokenPipe()()
			if err := withPrivate(cmd.Context(), private, report.RenderPrivate, createPrivate, func(context.Context) error {
				if report.Render(Output{cmd.OutOrStdout()}, format) != nil {
					return errors.New("cannot write upgrade review")
				}
				return nil
			}); err != nil || !detailed {
				return err
			}
			switch report.Result {
			case upgrade.Incomplete:
				return reviewExit{exitIncomplete, nil}
			case upgrade.Findings:
				return reviewExit{exitDrift, nil}
			}
			return nil
		}}
	cmd.SetFlagErrorFunc(flagError)
	f := cmd.Flags()
	f.StringArrayVar(&in.Old, "old", nil, "Output folder of the older Terraformer, with its subfolders (repeatable)")
	f.StringArrayVar(&in.New, "new", nil, "Output folder of the new import, with its subfolders (repeatable)")
	f.StringArrayVar(&in.OldStates, "old-state", nil, "State file that is not in --old, for example from a bucket (repeatable)")
	f.StringArrayVar(&in.NewStates, "new-state", nil, "State file that is not in --new (repeatable)")
	f.StringArrayVar(&in.Outcomes, "outcome", nil, "Report of the new import, written with --report-format outcome (repeatable)")
	f.StringArrayVar(&in.Plans, "plan", nil, "Output of show -json PLANFILE of Terraform or OpenTofu, one for each new folder (repeatable)")
	f.StringVar(&format, "format", "json", "json, markdown or html, all redacted")
	f.StringVar(&private, "private-report", "", "New file with the addresses of each finding")
	f.BoolVar(&detailed, "detailed-exitcode", false, "exit 0 without findings, 1 error, 2 findings, 3 incomplete evidence")
	return cmd
}

// checkUpgrade rejects unusable invocations before opening any file.
func checkUpgrade(cmd *cobra.Command, in *upgrade.Input, format, private string) error {
	if cmd.Flags().Changed("report") {
		return errors.New("upgrade-review writes to stdout; use --private-report instead of --report")
	}
	if err := document.CheckFormat(format); err != nil {
		return err
	}
	for _, list := range [][]string{in.Old, in.New, in.OldStates, in.NewStates, in.Outcomes, in.Plans} {
		if slices.Contains(list, "") {
			return errors.New("empty file name in a flag")
		}
	}
	if cmd.Flags().Changed("private-report") && private == "" {
		return errors.New("empty --private-report")
	}
	if len(in.Old)+len(in.OldStates) == 0 {
		return errors.New("provide --old or --old-state with the output of the older Terraformer")
	}
	if len(in.New)+len(in.NewStates) == 0 && len(in.Plans) == 0 {
		return errors.New("provide --new or --new-state with the output of the new import, or --plan")
	}
	for _, before := range slices.Concat(in.Old, in.OldStates) {
		a, err := os.Stat(before)
		if err != nil {
			continue // reported when it is opened
		}
		for _, after := range slices.Concat(in.New, in.NewStates) {
			if b, err := os.Stat(after); err == nil && os.SameFile(a, b) {
				return errors.New("the old and new input are the same; import into a new, empty folder")
			}
		}
	}
	return nil
}
