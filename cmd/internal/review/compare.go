// SPDX-License-Identifier: Apache-2.0

package review

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/chenrui333/terraformer/internal/comparison"
	"github.com/spf13/cobra"
)

func newCompareCmd() *cobra.Command {
	var mapping string
	var asJSON, detailed bool
	cmd := &cobra.Command{
		Use:   "compare LEFT.json RIGHT.json",
		Short: "Compare independent inventory snapshots offline",
		Example: `  terraformer compare before.json after.json --json --detailed-exitcode
  terraformer compare east.json west-account.json --mapping mapping.json`,
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if cmd.Flags().Changed("report") {
				return errors.New("compare writes only to stdout; use --json instead of --report")
			}
			if cmd.Flags().Changed("mapping") && mapping == "" {
				return errors.New("--mapping requires a local JSON file")
			}
			left, err := os.Open(args[0])
			if err != nil {
				return err
			}
			defer left.Close()
			right, err := os.Open(args[1])
			if err != nil {
				return err
			}
			defer right.Close()
			var rules io.Reader
			if mapping != "" {
				f, err := os.Open(mapping)
				if err != nil {
					return err
				}
				defer f.Close()
				rules = f
			}
			report, err := comparison.Compare(left, right, rules)
			if err != nil {
				var invalid interface{ InvalidMapping() }
				if errors.As(err, &invalid) {
					err = fmt.Errorf("%w; verify mapping direction, account, region and unique endpoints", err)
					if detailed {
						return reviewExit{exitInvalidMapping, err}
					}
				}
				return err
			}
			out := cmd.OutOrStdout()
			if asJSON {
				err = json.NewEncoder(out).Encode(report)
			} else {
				err = writeHumanComparison(out, report)
			}
			if err != nil || !detailed {
				return err
			}
			code := 0
			for _, f := range report.Findings {
				switch f.Kind {
				case "unknown":
					return reviewExit{exitIncomplete, nil}
				case "ambiguous":
					code = exitAmbiguous
				case "drift":
					code = max(code, exitDrift)
				}
			}
			if code != 0 {
				return reviewExit{code, nil}
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&mapping, "mapping", "", "scope-bound logical resource pairs and expected differences (JSON)")
	cmd.Flags().BoolVar(&asJSON, "json", false, "write a JSON comparison report")
	AddDetailedExitFlag(cmd, &detailed)
	return cmd
}

func writeHumanComparison(out io.Writer, report comparison.Report) error {
	if _, err := fmt.Fprintf(out, "Compared %d pairs; %d findings\n", report.Compared, len(report.Findings)); err != nil {
		return err
	}
	for _, r := range report.Migration {
		p := r.Configuration
		if _, err := fmt.Fprintf(out, "%s %s: %s; coverage=%s/%s pairs=%d ownership_review=%d; fields equal=%d expected=%d changed=%d unknown=%d unobserved=%d\n",
			r.Service, r.Type, r.Readiness, r.Left, r.Right, r.Compared, r.OwnershipReview, p.Equal, p.Expected, p.Drift, p.Unknown, p.Unobserved); err != nil {
			return err
		}
	}
	for _, f := range report.Findings {
		label := f.LogicalID
		if label == "" {
			label = fmt.Sprintf("left=%d right=%d", f.Left, f.Right)
		}
		if _, err := fmt.Fprintf(out, "%s %s %s: %s %s\n", f.Kind, f.Type, label, f.Field, f.Reason); err != nil {
			return err
		}
	}
	return nil
}
