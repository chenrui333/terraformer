// SPDX-License-Identifier: Apache-2.0

package review

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/chenrui333/terraformer/internal/assurance"
	"github.com/chenrui333/terraformer/internal/document"
	"github.com/chenrui333/terraformer/internal/inventory"
	"github.com/chenrui333/terraformer/internal/migration"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

type assessOptions struct {
	manifest, format, asOf, private string
	resources                       bool
	maxAge                          time.Duration
	gates                           []string
}

func newAssessCmd() *cobra.Command {
	var o assessOptions
	cmd := &cobra.Command{Use: "assess --manifest FILE",
		Short: "Print a redacted verdict on a two-sided migration review offline",
		Long: `Print a redacted verdict on a two-sided migration review offline.

The manifest lists your files. The smallest one names two inventories:

  {"version": 1, "source": {"inventory": "east.json"}, "destination": {"inventory": "west.json"}}

Paths are relative to the directory of the manifest. Create each inventory with
"terraformer inventory aws --snapshot-version 2". Exit 0 means that the assessment
completed and every gate in --fail-on passed, 7 that a gate did not pass, and 1 an error.

The report also proposes an order for reviewing what still has to move, and lists what
holds back the retirement of the source. Neither is permission to apply or delete.`,
		Example: `  terraformer assess --manifest review.json --format markdown
  terraformer assess --manifest review.json --max-age 24h --fail-on blockers,stale-evidence
  terraformer assess --manifest review.json --format html > review.html`,
		// Cobra would echo the argument, which may be a private path.
		Args: func(_ *cobra.Command, args []string) error {
			if len(args) > 0 {
				return errors.New("assess takes no arguments; use --manifest")
			}
			return nil
		},
		RunE: o.run}
	cmd.SetFlagErrorFunc(flagError)
	f := cmd.Flags()
	f.StringVar(&o.manifest, "manifest", "", "Version 1 JSON file listing the evidence, relative to its own directory")
	f.StringVar(&o.format, "format", "json", "json, markdown or html, all redacted")
	f.BoolVar(&o.resources, "resources", false, "Add a row for every source resource to the JSON report")
	f.StringVar(&o.asOf, "as-of", "", "RFC 3339 time for evidence age and decision expiry (default now)")
	f.DurationVar(&o.maxAge, "max-age", 0, "Check inventory completion times against this age, such as 24h")
	f.StringVar(&o.private, "private-report", "", "New file for the identity-bearing review; becomes the next previous review")
	f.Var((*gateList)(&o.gates), "fail-on", "Exit 7 unless every listed gate passes: "+assurance.GateList())
	return cmd
}

// flagError drops the text that pflag quotes from the command line. It may be
// a private path, or contain line breaks that a CI log would interpret.
func flagError(cmd *cobra.Command, err error) error {
	var invalid *pflag.InvalidValueError
	var missing *pflag.ValueRequiredError
	switch {
	case errors.As(err, &invalid):
		message := "invalid value for --" + invalid.GetFlag().Name
		if invalid.GetFlag().Name == "max-age" {
			message += "; use hours or minutes, such as 24h"
		}
		return errors.New(message)
	case errors.As(err, &missing):
		return errors.New("missing value for --" + missing.GetFlag().Name)
	}
	return errors.New("unknown or malformed flag; see " + cmd.Name() + " --help")
}

// gateList splits on commas only and keeps every element for CheckGates. A
// CSV parser would silently drop anything after the first line.
type gateList []string

func (g *gateList) Set(value string) error {
	*g = append(*g, strings.Split(value, ",")...)
	return nil
}
func (g *gateList) String() string { return strings.Join(*g, ",") }
func (*gateList) Type() string     { return "gates" }

func (o *assessOptions) run(cmd *cobra.Command, _ []string) error {
	now, err := o.check(cmd)
	if err != nil {
		return err
	}
	manifest, missing, err := readManifest(o.manifest)
	if err != nil {
		return err
	}
	if manifest.Previous == "" && slices.ContainsFunc(o.gates, assurance.NeedsPrevious) {
		return errors.New("--fail-on new-blockers and unreviewed-changes require previous in the manifest; list a file that an earlier run wrote with --private-report")
	}
	if err := manifest.checkFiles(); err != nil {
		return err
	}
	in, err := manifest.review(now, o.private != "")
	if err != nil {
		return err
	}
	if err := cmd.Context().Err(); err != nil {
		return err
	}
	in.NotSupplied, in.AsOf, in.MaxAge, in.Gates, in.Resources = missing, now, o.maxAge, o.gates, o.resources
	if err := in.Order(); err != nil {
		return err
	}
	report := assurance.Assess(in)
	if err := o.publish(cmd, &report, &in.Current); err != nil {
		return err
	}
	if report.Failed() {
		return reviewExit{exitGate, nil}
	}
	return nil
}

// check rejects unusable invocations before opening any file.
func (o *assessOptions) check(cmd *cobra.Command) (time.Time, error) {
	now := time.Now()
	if cmd.Flags().Changed("report") {
		return now, errors.New("assess writes to stdout; use --private-report instead of --report")
	}
	if o.manifest == "" {
		return now, errors.New("provide --manifest with a JSON file that lists your evidence; see assess --help")
	}
	if err := document.CheckFormat(o.format); err != nil {
		return now, err
	}
	if o.resources && o.format != "json" {
		return now, errors.New("--resources requires --format json; html always has a table of resources")
	}
	if cmd.Flags().Changed("private-report") && o.private == "" {
		return now, errors.New("empty --private-report")
	}
	if cmd.Flags().Changed("as-of") {
		var err error
		if now, err = time.Parse(time.RFC3339, o.asOf); err != nil {
			return now, errors.New("--as-of requires an RFC 3339 time, such as 2027-01-31T09:00:00Z")
		}
	}
	if cmd.Flags().Changed("max-age") && o.maxAge <= 0 {
		return now, errors.New("--max-age must be positive")
	}
	gates, err := assurance.CheckGates(o.gates)
	if err != nil {
		return now, err
	}
	if o.maxAge == 0 && slices.Contains(gates, "stale-evidence") {
		return now, errors.New("--fail-on stale-evidence requires --max-age")
	}
	o.gates = gates
	return now, nil
}

// review runs the same bilateral review as migration-review. If keep is set,
// it also checks that a later run can read the review back.
func (m *assessManifest) review(now time.Time, keep bool) (assurance.Input, error) {
	var in assurance.Input
	o := migrationOptions{
		source: m.Source.Inventory, states: m.Source.States, bindings: m.Source.Bindings,
		workspaces: m.Source.Workspaces, context: m.Source.Context,
		destination: m.Destination.Inventory, destinationStates: m.Destination.States, destinationBindings: m.Destination.Bindings,
		destinationWorkspaces: m.Destination.Workspaces, destinationContext: m.Destination.Context,
		mapping: m.Mapping, policy: m.Policy, show: true, bilateral: true,
		clock: func() time.Time { return now },
	}
	built, err := o.review()
	if err != nil {
		return in, manifestError(m.locate(err))
	}
	in.Current = built.report
	for i, side := range []struct {
		name      string
		snapshots []inventory.Snapshot
	}{{"source", built.source}, {"destination", built.targets}} {
		in.Supplied[i] = make(map[string]bool)
		for j, s := range side.snapshots {
			for _, c := range s.Collections {
				in.Supplied[i][migration.Scope(s.Account, s.Region, c.Type)] = true
			}
			evidence := assurance.Inventory{Side: side.name, Context: j > 0}
			if s.Provenance != nil {
				evidence.Completed = s.Provenance.CompletedAt
			}
			in.Inventories = append(in.Inventories, evidence)
		}
	}
	if m.Previous == "" && !keep {
		return in, nil
	}
	current, err := prepare(built.report, keep)
	if err != nil {
		return in, fmt.Errorf("current review: %w", err)
	}
	if m.Previous == "" {
		return in, nil
	}
	in.History = assurance.NewSeries()
	for i, path := range m.History {
		key := fmt.Sprintf("history, entry %d", i+1)
		older, err := readReview(path)
		if err == nil {
			err = follow(in.History, &older.Report)
		}
		if err != nil {
			return in, manifestError(inputError{key, err})
		}
	}
	previous, err := readReview(m.Previous)
	if err == nil {
		err = in.History.Check(&previous.Report)
	}
	if err != nil {
		return in, manifestError(inputError{"previous", err})
	}
	if in.Progress, err = previous.Compare(current, in.Supplied, true); err != nil {
		return in, manifestError(inputError{"previous", err})
	}
	// Drop the index of the previous review with the rest of it.
	report := previous.Report
	in.Previous = &report
	return in, nil
}

func readReview(path string) (migration.PrivateReview, error) {
	f, err := os.Open(path)
	if err != nil {
		return migration.PrivateReview{}, errors.New("cannot open review")
	}
	defer f.Close()
	return migration.ReadPrevious(f)
}

// follow adds a review that the operator listed after all others.
func follow(s *assurance.Series, r *migration.Report) error {
	if err := s.Check(r); err != nil {
		return err
	}
	return s.Add(assurance.Entry{Report: r})
}

// prepare rejects a review to keep if a later comparison would refuse it.
func prepare(report migration.Report, keep bool) (migration.PrivateReview, error) {
	if keep {
		return migration.IndexWritable(report)
	}
	return migration.IndexReview(report)
}

// publish keeps the private file only if the redacted report was delivered.
func (o *assessOptions) publish(cmd *cobra.Command, report *assurance.Report, private *migration.Report) error {
	defer catchBrokenPipe()()
	save := func(w io.Writer) error { return private.Render(w, "json") }
	return withPrivate(cmd.Context(), o.private, save, createPrivate, func(context.Context) error {
		if err := report.Render(Output{cmd.OutOrStdout()}, o.format); err != nil {
			return errors.New("cannot write assessment verdict")
		}
		return nil
	})
}

// catchBrokenPipe turns a closed pipe into an error, so that it cannot end the
// process before the private file is removed. Call the result to undo it.
func catchBrokenPipe() func() {
	pipe := make(chan os.Signal, 1)
	signal.Notify(pipe, syscall.SIGPIPE)
	return func() { signal.Stop(pipe) }
}

type privateFile interface {
	io.WriteCloser
	Sync() error
}

func createPrivate(path string) (privateFile, error) {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, fs.ErrExist) {
		return nil, errors.New("--private-report already exists; choose a new file")
	}
	if err != nil {
		return nil, errors.New("cannot create --private-report")
	}
	return f, nil
}

// withPrivate saves a file before deliver runs, and removes it again if either
// fails or a signal arrives. An empty path saves nothing.
func withPrivate(parent context.Context, path string, save func(io.Writer) error, create func(string) (privateFile, error), deliver func(context.Context) error) (err error) {
	signals := []os.Signal{os.Interrupt, syscall.SIGTERM}
	// Under nohup, registering SIGHUP would stop ignoring it.
	if !signal.Ignored(syscall.SIGHUP) {
		signals = append(signals, syscall.SIGHUP)
	}
	ctx, stop := signal.NotifyContext(parent, signals...)
	defer stop()
	context.AfterFunc(ctx, stop) // a second interrupt still terminates
	if path != "" {
		f, createErr := create(path)
		if createErr != nil {
			return createErr
		}
		// Named result, so that every later failure removes the file.
		defer func() {
			if err != nil && os.Remove(path) != nil {
				err = fmt.Errorf("%w; the --private-report file could not be removed, delete it", err)
			}
		}()
		err = save(Output{f})
		if err == nil {
			err = f.Sync()
		}
		if closeErr := f.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			return errors.New("cannot write --private-report")
		}
	}
	if err := deliver(ctx); err != nil {
		return err
	}
	return ctx.Err()
}
