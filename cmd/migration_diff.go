// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"encoding/json"
	"errors"
	"os"

	"github.com/chenrui333/terraformer/internal/migration"
	"github.com/spf13/cobra"
)

func newMigrationDiffCmd() *cobra.Command {
	var before, after string
	var detailed, show bool
	cmd := &cobra.Command{Use: "migration-diff --before FILE --after FILE", Short: "Compare two identity-bearing bilateral reviews offline", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		if cmd.Flags().Changed("report") {
			return errors.New("migration-diff writes only to stdout")
		}
		a, err := os.Open(before)
		if err != nil {
			return errors.New("cannot open --before review")
		}
		defer a.Close()
		b, err := os.Open(after)
		if err != nil {
			return errors.New("cannot open --after review")
		}
		defer b.Close()
		result, err := migration.Diff(a, b, show)
		if err != nil {
			return err
		}
		if err := cmd.Context().Err(); err != nil {
			return err
		}
		if err := json.NewEncoder(inventoryOutput{cmd.OutOrStdout()}).Encode(result); err != nil {
			return err
		}
		if detailed && result.ExitCode != 0 {
			return reviewExit{result.ExitCode, nil}
		}
		return nil
	}}
	cmd.Flags().StringVar(&before, "before", "", "Previous private review JSON")
	cmd.Flags().StringVar(&after, "after", "", "Current private review JSON")
	cmd.Flags().BoolVar(&show, "show-identities", false, "Include sensitive graph keys in changes")
	cmd.Flags().BoolVar(&detailed, "detailed-exitcode", false, "exit 0 unchanged, 1 error, 2 changes, 3 incomplete evidence")
	return cmd
}
