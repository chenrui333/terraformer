// SPDX-License-Identifier: Apache-2.0

package review

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/chenrui333/terraformer/internal/adoption"
	"github.com/chenrui333/terraformer/internal/inventory"
	"github.com/spf13/cobra"
)

func newAdoptCmd() *cobra.Command {
	var format string
	var detailed bool
	var paths, states, bindings, targets, mappings []string
	cmd := &cobra.Command{
		Use:   "adopt --inventory FILE --state FILE [--state FILE...]",
		Short: "Compare local Terraform or OpenTofu states with AWS inventory, without writing state",
		Example: `  terraformer adopt --inventory east.json --state network.tfstate --state shared.tfstate --format json
  terraformer adopt --inventory east.json --state network.tfstate --target '1:aws_vpc.app=vpc-11111111111111111'`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if format != "human" && format != "json" {
				return errors.New("--format must be human or json")
			}
			if cmd.Flags().Changed("report") {
				return errors.New("adopt writes only to stdout; use --format json instead of --report")
			}
			if len(paths) != 1 || paths[0] == "" {
				return errors.New("provide --inventory with exactly one local AWS snapshot")
			}
			var mapping string
			if len(mappings) != 0 {
				if len(mappings) != 1 || mappings[0] == "" {
					return errors.New("provide exactly one nonempty --mapping file")
				}
				mapping = mappings[0]
			}
			r, err := adoption.Compare(paths[0], states, bindings, targets, mapping)
			if err != nil {
				var unsupported interface{ UnsupportedState() }
				var ambiguous interface{ AmbiguousOwnership() }
				var invalid interface{ InvalidMapping() }
				switch {
				case errors.As(err, &invalid):
					if detailed {
						return reviewExit{exitInvalidMapping, err}
					}
				case errors.As(err, &unsupported):
					err = fmt.Errorf("%w; use raw version 4 state, not a plan or show output", err)
					if detailed {
						return reviewExit{exitUnsupportedState, err}
					}
				case errors.As(err, &ambiguous):
					err = fmt.Errorf("%w; verify owners and every provider alias before binding a state", err)
					if detailed {
						return reviewExit{exitAmbiguous, err}
					}
				}
				return err
			}
			if format == "json" {
				err = json.NewEncoder(cmd.OutOrStdout()).Encode(r)
			} else {
				err = r.Human(cmd.OutOrStdout())
			}
			if err != nil || !detailed {
				return err
			}
			return adoptionResult(r)
		},
	}
	flags := cmd.Flags()
	flags.StringArrayVar(&paths, "inventory", nil, "one local AWS inventory JSON file")
	flags.StringArrayVar(&mappings, "mapping", nil, "reviewed JSON workspace, lineage and provider bindings instead of --bind")
	flags.StringArrayVar(&states, "state", nil, "raw version 4 state file (repeatable; numbered from 1)")
	flags.StringArrayVar(&bindings, "bind", nil, "attest every AWS alias in a state: NUMBER:aws:ACCOUNT:REGION (repeatable)")
	flags.StringArrayVar(&targets, "target", nil, "attest intended destination and identity for HCL review: NUMBER:ADDRESS=INVENTORY_ID (repeatable)")
	flags.StringVar(&format, "format", "human", "human or json")
	AddDetailedExitFlag(cmd, &detailed)
	return cmd
}

func adoptionResult(r adoption.Report) error {
	code := 0
	if r.Unsupported != 0 {
		code = exitUnsupportedState
	}
	for _, f := range r.Findings {
		// A supported state object with no corresponding scan has legacy
		// coverage "unsupported". Rescan it; the state itself was readable.
		if f.Coverage != inventory.Complete {
			return reviewExit{exitIncomplete, nil}
		}
		switch f.Status {
		case "unmanaged", "absent":
			code = max(code, exitDrift)
		case "unsupported":
			code = max(code, exitUnsupportedState)
		case "duplicate_owners", "deposed", "controller_or_external", "unknown_ownership":
			code = exitAmbiguous
		}
		if f.Withheld != "" || f.Ownership == "unknown" || f.Ownership == "external" {
			code = exitAmbiguous
		}
		for _, owner := range f.Owners {
			if owner.Tainted || owner.Deposed {
				code = exitAmbiguous
				break
			}
		}
	}
	if code != 0 {
		return reviewExit{code, nil}
	}
	return nil
}
