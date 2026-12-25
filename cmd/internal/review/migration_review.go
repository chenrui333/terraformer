// SPDX-License-Identifier: Apache-2.0

package review

import (
	"errors"
	"io"
	"os"
	"strings"
	"time"

	"github.com/chenrui333/terraformer/internal/adoption"
	"github.com/chenrui333/terraformer/internal/comparison"
	"github.com/chenrui333/terraformer/internal/inventory"
	"github.com/chenrui333/terraformer/internal/migration"
	"github.com/chenrui333/terraformer/internal/relationships"
	"github.com/spf13/cobra"
)

type migrationOptions struct {
	policy                                                                     string
	kubernetesGraph                                                            KubernetesGraph
	destinationStates, destinationBindings, destinationContext                 []string
	destinationWorkspaces                                                      string
	source, destination, mapping, workspaces, cluster, objects, impact, format string
	states, bindings, context                                                  []string
	show, detailed                                                             bool
}

func newMigrationReviewCmd(link KubernetesGraph) *cobra.Command {
	o := migrationOptions{kubernetesGraph: link}
	cmd := &cobra.Command{Use: "migration-review --source FILE --destination FILE", Args: cobra.NoArgs,
		Short:   "Review migration dependencies, state ownership and destination gaps offline",
		Example: `  terraformer migration-review --source east.json --destination west.json --mapping pairs.json --state network.tfstate --format markdown`,
		RunE:    o.run}
	f := cmd.Flags()
	f.StringVar(&o.source, "source", "", "Source AWS inventory")
	f.StringVar(&o.destination, "destination", "", "Destination AWS inventory")
	f.StringArrayVar(&o.destinationStates, "destination-state", nil, "Destination state snapshot (repeatable; enables two-sided review)")
	f.StringArrayVar(&o.destinationBindings, "destination-bind", nil, "Attest a destination state: NUMBER:aws:ACCOUNT:REGION")
	f.StringVar(&o.destinationWorkspaces, "destination-workspaces", "", "Reviewed destination workspace and alias bindings")
	f.StringArrayVar(&o.destinationContext, "destination-context", nil, "Additional destination dependency inventory (repeatable)")
	f.StringVar(&o.mapping, "mapping", "", "Directional comparison mapping file")
	f.StringVar(&o.policy, "policy", "", "Reviewed retention and exclusion decisions (enables two-sided review)")
	f.StringArrayVar(&o.states, "state", nil, "Source state snapshot (repeatable)")
	f.StringArrayVar(&o.bindings, "bind", nil, "Attest a source state: NUMBER:aws:ACCOUNT:REGION (repeatable)")
	f.StringVar(&o.workspaces, "workspaces", "", "Reviewed source workspace and alias bindings")
	f.StringArrayVar(&o.context, "context", nil, "Additional source dependency inventory, not compared (repeatable)")
	f.StringVar(&o.objects, "kubernetes-file", "", "Local Kubernetes list for dependency analysis")
	f.StringVar(&o.cluster, "cluster-arn", "", "EKS ARN for --kubernetes-file")
	f.StringVar(&o.impact, "impact", "", "Full graph key to trace potential dependents")
	f.BoolVar(&o.show, "show-identities", false, "Include sensitive node keys in JSON")
	f.StringVar(&o.format, "format", "json", "json, markdown, summary, dot or mermaid")
	AddDetailedExitFlag(cmd, &o.detailed)
	return cmd
}

func (o *migrationOptions) run(cmd *cobra.Command, _ []string) error {
	if cmd.Flags().Changed("report") {
		return errors.New("migration-review writes only to stdout")
	}
	for _, key := range []string{"source", "destination", "mapping", "policy", "workspaces", "destination-workspaces", "cluster-arn", "kubernetes-file", "impact"} {
		if f := cmd.Flags().Lookup(key); f.Changed && f.Value.String() == "" {
			return errors.New("empty --" + key)
		}
	}
	if o.source == "" || o.destination == "" {
		return errors.New("provide --source and --destination AWS snapshots")
	}
	if len(o.states) == 0 && (o.workspaces != "" || len(o.bindings) > 0) {
		return errors.New("workspace bindings require --state")
	}
	if len(o.destinationStates) == 0 && (o.destinationWorkspaces != "" || len(o.destinationBindings) > 0) {
		return errors.New("destination bindings require --destination-state")
	}
	if (o.policy != "" || len(o.destinationStates) > 0 || len(o.destinationContext) > 0) && (o.format == "mermaid" || o.format == "dot") {
		return errors.New("two-sided review requires json, markdown or summary; use graph for individual diagrams")
	}
	if o.show && o.format != "json" {
		return errors.New("--show-identities requires --format json")
	}
	result, err := o.review()
	if err != nil {
		if o.detailed {
			var invalid interface{ InvalidMapping() }
			var ambiguous interface{ AmbiguousOwnership() }
			var unsupported interface{ UnsupportedState() }
			switch {
			case errors.As(err, &invalid):
				return reviewExit{exitInvalidMapping, err}
			case errors.As(err, &ambiguous):
				return reviewExit{exitAmbiguous, err}
			case errors.As(err, &unsupported):
				return reviewExit{exitUnsupportedState, err}
			}
		}
		return err
	}
	if err := cmd.Context().Err(); err != nil {
		return err
	}
	if err := result.Render(Output{cmd.OutOrStdout()}, o.format); err != nil {
		return err
	}
	if o.detailed && result.ExitCode != 0 {
		return reviewExit{result.ExitCode, nil}
	}
	return nil
}

func readMigrationSnapshot(path string) (inventory.Snapshot, error) {
	f, err := os.Open(path)
	if err != nil {
		return inventory.Snapshot{}, errors.New("cannot open migration inventory")
	}
	defer f.Close()
	s, err := inventory.Read(f)
	if err != nil {
		return inventory.Snapshot{}, err
	}
	if s.Provider != "aws" {
		return inventory.Snapshot{}, errors.New("migration inventory must be an AWS snapshot")
	}
	return s, nil
}

type workspaceDiagnostic struct{ cause error }

func (e workspaceDiagnostic) Unwrap() error { return e.cause }
func (e workspaceDiagnostic) Error() string {
	return strings.ReplaceAll(e.cause.Error(), "--mapping", "--workspaces")
}

func (o *migrationOptions) review() (migration.Report, error) {
	var empty migration.Report
	source, err := readMigrationSnapshot(o.source)
	if err != nil {
		return empty, err
	}
	destination, err := readMigrationSnapshot(o.destination)
	if err != nil {
		return empty, err
	}
	var rules io.Reader
	if o.mapping != "" {
		f, err := os.Open(o.mapping)
		if err != nil {
			return empty, errors.New("cannot read --mapping")
		}
		defer f.Close()
		rules = f
	}
	diff, err := comparison.CompareMigration(source, destination, rules)
	if err != nil {
		return empty, err
	}
	var inputs adoption.StateInputs
	var owners *adoption.Report
	if len(o.states) > 0 {
		r, err := inputs.Compare(source, o.states, o.bindings, nil, o.workspaces)
		if err != nil {
			return empty, workspaceDiagnostic{err}
		}
		owners = &r
	}
	snapshots := []inventory.Snapshot{source}
	for _, path := range o.context {
		s, err := readMigrationSnapshot(path)
		if err != nil {
			return empty, err
		}
		snapshots = append(snapshots, s)
	}
	if o.cluster != "" || o.objects != "" {
		if o.cluster == "" || o.objects == "" {
			return empty, errors.New("provide both --cluster-arn and --kubernetes-file")
		}
		if o.kubernetesGraph == nil {
			return empty, errors.New("this build lacks Kubernetes inventory support")
		}
		s, err := o.kubernetesGraph(o.objects, o.cluster, snapshots)
		if err != nil {
			return empty, err
		}
		if err := s.Normalize(); err != nil {
			return empty, err
		}
		snapshots = append(snapshots, s)
	}
	graph, err := relationships.BuildMigration(snapshots)
	if err != nil {
		return empty, err
	}
	if o.policy == "" && len(o.destinationStates) == 0 && len(o.destinationContext) == 0 {
		return migration.Review(source, graph, owners, diff, o.impact, o.show)
	}
	var destOwners *adoption.Report
	if len(o.destinationStates) > 0 {
		r, err := inputs.Compare(destination, o.destinationStates, o.destinationBindings, nil, o.destinationWorkspaces)
		if err != nil {
			return empty, destinationDiagnostic{err}
		}
		destOwners = &r
	}
	targets := []inventory.Snapshot{destination}
	for _, path := range o.destinationContext {
		s, err := readMigrationSnapshot(path)
		if err != nil {
			return empty, err
		}
		targets = append(targets, s)
	}
	destGraph, err := relationships.BuildMigration(targets)
	if err != nil {
		return empty, err
	}
	result, err := migration.Bilateral(source, destination, graph, destGraph, owners, destOwners, diff, o.impact, o.show)
	if err != nil || o.policy == "" {
		return result, err
	}
	file, err := os.Open(o.policy)
	if err != nil {
		return empty, errors.New("cannot open --policy")
	}
	defer file.Close()
	if err := result.ApplyPolicy(file, time.Now(), source, destination, graph, destGraph, o.show); err != nil {
		return empty, err
	}
	return result, nil
}

type destinationDiagnostic struct{ cause error }

func (e destinationDiagnostic) Unwrap() error { return e.cause }
func (e destinationDiagnostic) Error() string {
	return "destination: " + strings.NewReplacer("--mapping", "--destination-workspaces", "--bind", "--destination-bind", "--state", "--destination-state").Replace(e.cause.Error())
}
