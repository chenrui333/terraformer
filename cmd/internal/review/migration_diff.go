// SPDX-License-Identifier: Apache-2.0

package review

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"

	"github.com/chenrui333/terraformer/internal/assurance"
	"github.com/chenrui333/terraformer/internal/migration"
	"github.com/spf13/cobra"
)

// seriesDiff compares the last two reviews and follows findings through all.
type seriesDiff struct {
	migration.Progress
	Series *assurance.Progress `json:"series"`
}

func newMigrationDiffCmd() *cobra.Command {
	var before []string
	var after string
	var detailed, show bool
	cmd := &cobra.Command{Use: "migration-diff --before FILE --after FILE", Short: "Compare identity-bearing bilateral reviews offline",
		Long: `Compare identity-bearing bilateral reviews offline.

Repeat --before to follow findings through a series, from the oldest review to the
newest. The events and the exit code always describe the last two reviews.`,
		Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
			if cmd.Flags().Changed("report") {
				return errors.New("migration-diff writes only to stdout")
			}
			var result any
			var code int
			var err error
			if len(before) > 1 {
				result, code, err = compareSeries(before, after, show)
			} else {
				result, code, err = comparePair(append(before, "")[0], after, show)
			}
			if err != nil {
				return err
			}
			if err := cmd.Context().Err(); err != nil {
				return err
			}
			if err := json.NewEncoder(Output{cmd.OutOrStdout()}).Encode(result); err != nil {
				return err
			}
			if detailed && code != 0 {
				return reviewExit{code, nil}
			}
			return nil
		}}
	cmd.Flags().StringArrayVar(&before, "before", nil, "Previous private review JSON (repeatable, oldest first)")
	cmd.Flags().StringVar(&after, "after", "", "Current private review JSON")
	cmd.Flags().BoolVar(&show, "show-identities", false, "Include sensitive graph keys in changes")
	cmd.Flags().BoolVar(&detailed, "detailed-exitcode", false, "exit 0 unchanged, 1 error, 2 changes, 3 incomplete evidence")
	return cmd
}

func comparePair(before, after string, show bool) (any, int, error) {
	a, err := os.Open(before)
	if err != nil {
		return nil, 0, errors.New("cannot open --before review")
	}
	defer a.Close()
	b, err := os.Open(after)
	if err != nil {
		return nil, 0, errors.New("cannot open --after review")
	}
	defer b.Close()
	result, err := migration.Diff(a, b, show)
	return result, result.ExitCode, err
}

// compareSeries holds at most two reviews in memory.
func compareSeries(before []string, after string, show bool) (any, int, error) {
	series := assurance.NewSeries()
	add := func(name, path string) (migration.PrivateReview, error) {
		r, err := readReview(path)
		if err == nil {
			err = follow(series, &r.Report)
		}
		if err != nil {
			err = fmt.Errorf("%s: %w", name, err)
		}
		return r, err
	}
	var last migration.PrivateReview
	var err error
	for i, path := range before {
		if last, err = add(fmt.Sprintf("--before review %d", i+1), path); err != nil {
			return nil, 0, err
		}
	}
	current, err := add("--after review", after)
	if err != nil {
		return nil, 0, err
	}
	result, err := last.Compare(current, [2]map[string]bool{}, show)
	return seriesDiff{result, series.Progress(show)}, result.ExitCode, err
}
