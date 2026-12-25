// SPDX-License-Identifier: Apache-2.0

package review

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

// KubernetesGraph is supplied only by builds with the Kubernetes inventory adapter.
type KubernetesGraph func(path, clusterARN string, aws []inventory.Snapshot) (inventory.Snapshot, error)

func newGraphCmd(kubernetesGraph KubernetesGraph) *cobra.Command {
	var paths, checksums []string
	var format, clusterFile, clusterARN string
	var query relationships.Query
	var depth int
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
			if cmd.Flags().Changed("root") && query.Root == "" {
				return errors.New("--root requires a full node key")
			}
			if cmd.Flags().Changed("to") && query.To == "" {
				return errors.New("--to requires a full node key")
			}
			if cmd.Flags().Changed("depth") {
				query.Depth = &depth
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
			return runGraph(cmd.OutOrStdout(), snapshots, query, format)
		},
	}
	flags := cmd.Flags()
	flags.StringArrayVar(&paths, "inventory", nil, "Local inventory snapshot (repeatable)")
	flags.StringArrayVar(&checksums, "inventory-sha256", nil, "Expected SHA-256 of each raw inventory file, in input order (repeatable)")
	flags.StringVar(&query.Root, "root", "", "Full node key to traverse from")
	flags.BoolVar(&query.Reverse, "reverse", false, "Follow dependents instead of dependencies from --root")
	flags.IntVar(&depth, "depth", 0, "Limit traversal from --root to this many hops (default unlimited)")
	flags.StringVar(&query.To, "to", "", "Explain one shortest path from --root to this full node key")
	flags.BoolVar(&query.SharedOnly, "shared-only", false, "Show dependencies with multiple consumers and their direct consumers")
	flags.BoolVar(&query.UnresolvedOnly, "unresolved-only", false, "Show unresolved nodes and their direct consumers")
	flags.StringVar(&format, "format", "json", "Output format: json, dot or mermaid")
	flags.StringVar(&clusterFile, "kubernetes-file", "", "Local Kubernetes list for offline AWS linking")
	flags.StringVar(&clusterARN, "cluster-arn", "", "EKS cluster ARN for --kubernetes-file")
	return cmd
}

func runGraph(out io.Writer, snapshots []inventory.Snapshot, query relationships.Query, format string) error {
	report, err := relationships.Explore(snapshots, nil, query)
	if err != nil {
		return err
	}
	switch format {
	case "json":
		return json.NewEncoder(out).Encode(report)
	case "dot":
		return report.DOT(out)
	case "mermaid":
		return report.Mermaid(out)
	default:
		return errors.New("--format must be json, dot or mermaid")
	}
}
