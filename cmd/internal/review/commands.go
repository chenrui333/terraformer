// SPDX-License-Identifier: Apache-2.0

// Package review supplies the local-file commands to both Terraformer binaries.
package review

import (
	"errors"
	"io"
	"strings"

	"github.com/spf13/cobra"
)

func AddCommands(root *cobra.Command, link KubernetesGraph) {
	for _, cmd := range []*cobra.Command{
		newCompareCmd(), newGraphCmd(link), newMigrationReviewCmd(link),
		newMigrationDiffCmd(), newAssessCmd(), newUpgradeReviewCmd(), newVersionCmd(), newAdoptCmd(),
	} {
		if root.Name() != "terraformer" {
			cmd.Example = strings.ReplaceAll(cmd.Example, "  terraformer ", "  "+root.Name()+" ")
		}
		root.AddCommand(cmd)
	}
}

// Output catches short writes that json.Encoder would otherwise ignore.
type Output struct{ io.Writer }

func (w Output) Write(p []byte) (int, error) {
	n, err := w.Writer.Write(p)
	if err == nil && n != len(p) {
		err = io.ErrShortWrite
	}
	return n, err
}

const (
	exitDrift            = 2
	exitIncomplete       = 3
	exitInvalidMapping   = 4
	exitUnsupportedState = 5
	exitAmbiguous        = 6
	exitGate             = 7
)

type reviewExit struct {
	code       int
	diagnostic error
}

func Incomplete(err error) error { return reviewExit{exitIncomplete, err} }

func (e reviewExit) Error() string {
	if e.diagnostic != nil {
		return e.diagnostic.Error()
	}
	return "review completed with findings"
}

func (e reviewExit) Unwrap() error { return e.diagnostic }

// ExitStatus distinguishes completed reviews from errors needing a diagnostic.
func ExitStatus(err error) (int, error) {
	if err == nil {
		return 0, nil
	}
	var result reviewExit
	if errors.As(err, &result) {
		return result.code, result.diagnostic
	}
	return 1, err
}

func AddDetailedExitFlag(cmd *cobra.Command, detailed *bool) {
	cmd.Flags().BoolVar(detailed, "detailed-exitcode", false, "exit 0 clean, 1 error, 2 drift, 3 incomplete, 4 invalid mapping, 5 unsupported state, 6 ambiguous ownership or identity")
}
