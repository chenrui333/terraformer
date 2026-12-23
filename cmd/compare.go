// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"encoding/json"
	"fmt"
	"io"
	"os"

	"github.com/chenrui333/terraformer/internal/comparison"
	"github.com/spf13/cobra"
)

func newCompareCmd() *cobra.Command {
	var mapping string
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "compare LEFT.json RIGHT.json",
		Short: "Compare independent inventory snapshots offline",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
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
				return err
			}
			out := cmd.OutOrStdout()
			if asJSON {
				return json.NewEncoder(out).Encode(report)
			}
			if _, err := fmt.Fprintf(out, "Compared %d pairs; %d findings\n", report.Compared, len(report.Findings)); err != nil {
				return err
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
		},
	}
	cmd.Flags().StringVar(&mapping, "mapping", "", "scope-bound logical resource pairs and expected differences (JSON)")
	cmd.Flags().BoolVar(&asJSON, "json", false, "write a JSON comparison report")
	return cmd
}
