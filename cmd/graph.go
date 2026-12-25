// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/chenrui333/terraformer/internal/inventory"
	"github.com/chenrui333/terraformer/internal/relationships"
	"github.com/spf13/cobra"
)

// Registered only in builds with the Kubernetes inventory adapter.
var kubernetesGraph func(path, clusterARN string, aws []inventory.Snapshot) (inventory.Snapshot, error)

func newGraphCmd() *cobra.Command {
	var paths, checksums []string
	var root, format, clusterFile, clusterARN string
	var reverse bool
	cmd := &cobra.Command{
		Use:   "graph --inventory FILE [--inventory FILE...]",
		Short: "Explore dependencies in local inventory snapshots",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if len(paths) == 0 {
				return errors.New("graph requires --inventory")
			}
			if len(checksums) != 0 && len(checksums) != len(paths) {
				return errors.New("provide one --inventory-sha256 per --inventory in the same order")
			}
			if cmd.Flags().Changed("report") {
				return errors.New("graph writes only to stdout")
			}
			if cmd.Flags().Changed("root") && root == "" {
				return errors.New("--root requires a full node key")
			}
			snapshots := make([]inventory.Snapshot, 0, len(paths))
			for i, path := range paths {
				f, err := os.Open(path)
				if err != nil {
					return fmt.Errorf("cannot open inventory input %d", i+1)
				}
				var s inventory.Snapshot
				if len(checksums) == 0 {
					s, err = inventory.Read(f)
				} else {
					s, err = inventory.ReadChecked(f, checksums[i])
				}
				f.Close()
				if err != nil {
					return fmt.Errorf("inventory input %d: %w", i+1, err)
				}
				snapshots = append(snapshots, s)
			}
			if cmd.Flags().Changed("kubernetes-file") || cmd.Flags().Changed("cluster-arn") {
				if clusterFile == "" || clusterARN == "" {
					return errors.New("--kubernetes-file and --cluster-arn must be supplied together")
				}
				if kubernetesGraph == nil {
					return errors.New("this build lacks Kubernetes inventory support")
				}
				for _, s := range snapshots {
					if s.Provider != "aws" {
						return errors.New("cluster linking requires AWS inventory inputs")
					}
				}
				cluster, err := kubernetesGraph(clusterFile, clusterARN, snapshots)
				if err != nil {
					return err
				}
				if err := cluster.Normalize(); err != nil {
					return err
				}
				snapshots = append(snapshots, cluster)
			}
			return runGraph(cmd.OutOrStdout(), snapshots, nil, root, reverse, format)
		},
	}
	flags := cmd.Flags()
	flags.StringArrayVar(&paths, "inventory", nil, "Local inventory snapshot (repeatable)")
	flags.StringArrayVar(&checksums, "inventory-sha256", nil, "Expected SHA-256 of each raw inventory file, in input order (repeatable)")
	flags.StringVar(&root, "root", "", "Full node key to traverse from")
	flags.BoolVar(&reverse, "reverse", false, "Follow dependents instead of dependencies from --root")
	flags.StringVar(&format, "format", "json", "Output format: json or dot")
	flags.StringVar(&clusterFile, "kubernetes-file", "", "Local Kubernetes list for offline AWS linking")
	flags.StringVar(&clusterARN, "cluster-arn", "", "EKS cluster ARN for --kubernetes-file")
	return cmd
}

func runGraph(out io.Writer, snapshots []inventory.Snapshot, extra []relationships.Edge, root string, reverse bool, format string) error {
	report, err := relationships.Build(snapshots, extra, root, reverse)
	if err != nil {
		return err
	}
	switch format {
	case "json":
		return json.NewEncoder(out).Encode(report)
	case "dot":
		return report.DOT(out)
	default:
		return errors.New("--format must be json or dot")
	}
}
