// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"os"

	"github.com/chenrui333/terraformer/cmd/internal/review"
	"github.com/chenrui333/terraformer/version"
	"github.com/spf13/cobra"
)

func main() {
	root := &cobra.Command{
		Use:           "terraformer-review",
		Short:         "Review local AWS inventories and state snapshots offline",
		Version:       version.Version,
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	review.AddCommands(root, nil)
	code, err := review.ExitStatus(root.Execute())
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
	}
	os.Exit(code)
}
