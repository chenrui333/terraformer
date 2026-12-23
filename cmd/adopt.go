// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"encoding/json"
	"errors"

	"github.com/chenrui333/terraformer/internal/adoption"
	"github.com/spf13/cobra"
)

func newAdoptCmd() *cobra.Command {
	var path, format string
	var states, bindings, targets []string
	cmd := &cobra.Command{
		Use:   "adopt --inventory FILE --state FILE [--state FILE...]",
		Short: "Compare local Terraform or OpenTofu states with AWS inventory, without writing state",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if format != "human" && format != "json" {
				return errors.New("--format must be human or json")
			}
			if cmd.Flags().Changed("report") {
				return errors.New("adopt writes only to stdout; use --format json instead of --report")
			}
			r, err := adoption.Compare(path, states, bindings, targets)
			if err != nil {
				return err
			}
			if format == "json" {
				return json.NewEncoder(cmd.OutOrStdout()).Encode(r)
			}
			return r.Human(cmd.OutOrStdout())
		},
	}
	flags := cmd.Flags()
	flags.StringVar(&path, "inventory", "", "local AWS inventory JSON")
	flags.StringArrayVar(&states, "state", nil, "raw version 4 state file (repeatable; numbered from 1)")
	flags.StringArrayVar(&bindings, "bind", nil, "attest every AWS alias in a state: NUMBER:aws:ACCOUNT:REGION (repeatable)")
	flags.StringArrayVar(&targets, "target", nil, "attest intended destination and identity for HCL review: NUMBER:ADDRESS=INVENTORY_ID (repeatable)")
	flags.StringVar(&format, "format", "human", "human or json")
	return cmd
}
