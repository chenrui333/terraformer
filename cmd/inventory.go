// SPDX-License-Identifier: Apache-2.0
package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"

	"github.com/chenrui333/terraformer/cmd/internal/review"
	"github.com/chenrui333/terraformer/internal/inventory"
	"github.com/spf13/cobra"
)

type inventoryReader func(context.Context, string, string, []string) (inventory.Snapshot, error)
type enrichedReader func(context.Context, string, string, []string, int) (inventory.Snapshot, error)

var inventorySource, inventorySourceV2 inventoryReader
var inventoryECSConfigSource, inventoryManagerSource enrichedReader
var awsInventoryTypes []string
var kubernetesInventory func(io.Writer, string) error

var kubernetesGraph review.KubernetesGraph

func newInventoryCmd(read, readV2 inventoryReader, readECSLinks, readTags enrichedReader) *cobra.Command {
	var version int
	var region, profile, file string
	var detailed, ecsLinks, inspectManagers bool
	var kinds, sources []string
	cmd := &cobra.Command{
		Short: "Read inventory as JSON without generating configuration or state",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if cmd.Flags().Changed("report") {
				return errors.New("inventory writes JSON only to stdout; --report is not supported")
			}
			if args[0] == "kubernetes" && kubernetesInventory != nil {
				if cmd.Flags().Changed("profile") || cmd.Flags().Changed("region") || cmd.Flags().Changed("types") || cmd.Flags().Changed("snapshot-version") || cmd.Flags().Changed("ecs-config-links") || cmd.Flags().Changed("inspect-managers") {
					return errors.New("AWS flags are not supported for Kubernetes inventory")
				}
				if file == "" {
					return errors.New("provide --file with a kubectl JSON list for Kubernetes inventory")
				}
				return kubernetesInventory(cmd.OutOrStdout(), file)
			}
			if args[0] != "aws" || read == nil {
				return errors.New("unsupported inventory source for this build")
			}
			if cmd.Flags().Changed("file") {
				return errors.New("--file is only supported for Kubernetes inventory")
			}
			source := read
			if version == inventory.Version2 {
				source = readV2
			}
			if source == nil || version != inventory.Version && version != inventory.Version2 {
				return errors.New("unsupported --snapshot-version; expected 1 or 2")
			}
			var snapshot inventory.Snapshot
			var err error
			switch {
			case ecsLinks:
				snapshot, err = readECSLinks(cmd.Context(), profile, region, kinds, version)
			case inspectManagers:
				snapshot, err = readTags(cmd.Context(), profile, region, kinds, version)
			default:
				snapshot, err = source(cmd.Context(), profile, region, kinds)
			}
			if err != nil {
				return err
			}
			if snapshot.Version != version {
				return errors.New("inventory source did not return the requested snapshot version")
			}
			if err := snapshot.Normalize(); err != nil {
				return err
			}
			if err := cmd.Context().Err(); err != nil {
				return err
			}
			if err := json.NewEncoder(review.Output{Writer: cmd.OutOrStdout()}).Encode(snapshot); err != nil {
				return errors.New("cannot write inventory JSON to stdout")
			}
			for _, c := range snapshot.Collections {
				if c.Status != inventory.Complete {
					err := errors.New("inventory is not complete; check collection statuses and read permissions, then rescan before replacing a baseline")
					if detailed {
						return review.Incomplete(err)
					}
					return err
				}
			}
			return nil
		}}
	if read != nil {
		sources = append(sources, "aws")
		review.AddDetailedExitFlag(cmd, &detailed)
		cmd.Example = `  terraformer inventory aws --profile audit --region us-east-1 --types aws_vpc,aws_subnet
  terraformer inventory aws --region global --types aws_iam_role --detailed-exitcode`
		cmd.Flags().IntVar(&version, "snapshot-version", inventory.Version, "AWS snapshot schema: 1 (default) or 2 with scan provenance and partition")
		cmd.Flags().StringVar(&profile, "profile", "", "AWS shared config profile")
		cmd.Flags().StringVar(&region, "region", "", "one AWS region, or global for global services such as IAM and Route 53")
		cmd.Flags().StringSliceVar(&kinds, "types", nil, "comma-separated AWS types: "+strings.Join(awsInventoryTypes, ", "))
		if readECSLinks != nil {
			cmd.Flags().BoolVar(&ecsLinks, "ecs-config-links", false, "enrich selected aws_ecs_service or aws_ecs_task_definition lists using AWS Config (incomplete results)")
		}
		if readTags != nil {
			cmd.Flags().BoolVar(&inspectManagers, "inspect-managers", false, "also look for other managers: read all CloudFormation stacks in the region, and the tags of types whose list has none (many more requests)")
			if readECSLinks != nil {
				cmd.MarkFlagsMutuallyExclusive("ecs-config-links", "inspect-managers")
			}
		}
	}
	if kubernetesInventory != nil {
		sources = append(sources, "kubernetes")
		if cmd.Example != "" {
			cmd.Example += "\n"
		}
		cmd.Example += "  terraformer inventory kubernetes --file objects.json"
		cmd.Flags().StringVar(&file, "file", "", "offline Kubernetes JSON list from kubectl get -o json --show-managed-fields")
	}
	cmd.Use = "inventory " + strings.Join(sources, "|")
	cmd.ValidArgs = sources
	return cmd
}
