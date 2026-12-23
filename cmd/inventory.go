// SPDX-License-Identifier: Apache-2.0
package cmd

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/chenrui333/terraformer/internal/inventory"
	"github.com/spf13/cobra"
)

type inventoryReader func(context.Context, string, string, []string) (inventory.Snapshot, error)

var inventorySource inventoryReader

func newInventoryCmd(read inventoryReader) *cobra.Command {
	var region, profile string
	var kinds []string
	cmd := &cobra.Command{Use: "inventory aws", Short: "Read selected AWS resource identities as JSON without generating configuration or state", Args: cobra.ExactArgs(1), SilenceErrors: false,
		RunE: func(cmd *cobra.Command, args []string) error {
			if args[0] != "aws" {
				return errors.New("inventory supports aws only")
			}
			if cmd.Flags().Changed("report") {
				return errors.New("inventory writes JSON only to stdout; --report is not supported")
			}
			snapshot, err := read(cmd.Context(), profile, region, kinds)
			if err != nil {
				return err
			}
			if err := snapshot.Normalize(); err != nil {
				return err
			}
			if err := json.NewEncoder(cmd.OutOrStdout()).Encode(snapshot); err != nil {
				return err
			}
			for _, c := range snapshot.Collections {
				if c.Status != inventory.Complete {
					return errors.New("inventory is not complete; see collection statuses in JSON")
				}
			}
			return nil
		}}
	cmd.Flags().StringVar(&profile, "profile", "", "AWS shared config profile")
	cmd.Flags().StringVar(&region, "region", "", "one AWS region, or global for IAM")
	cmd.Flags().StringSliceVar(&kinds, "types", nil, "comma-separated AWS types: aws_vpc, aws_subnet, aws_security_group, aws_db_instance, aws_rds_cluster or aws_iam_role")
	return cmd
}
