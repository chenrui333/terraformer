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
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/chenrui333/terraformer/internal/assurance"
	"github.com/chenrui333/terraformer/internal/inventory"
	"github.com/chenrui333/terraformer/internal/migration"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

type assessOptions struct {
	manifest, format, asOf, private string
	maxAge                          time.Duration
	gates                           []string
}

func newAssessCmd() *cobra.Command {
	var o assessOptions
	cmd := &cobra.Command{Use: "assess --manifest FILE",
		Short: "Print a redacted verdict on a two-sided migration review offline",
		Example: `  terraformer assess --manifest review.json --format markdown
  terraformer assess --manifest review.json --max-age 24h --fail-on blockers,stale-evidence`,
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
	f.StringVar(&o.format, "format", "json", "json or markdown, both redacted")
	f.StringVar(&o.asOf, "as-of", "", "RFC 3339 time for evidence age and decision expiry (default now)")
	f.DurationVar(&o.maxAge, "max-age", 0, "Check inventory completion times against this age, such as 24h")
	f.StringVar(&o.private, "private-report", "", "New file for the identity-bearing review; becomes the next previous review")
	f.Var((*gateList)(&o.gates), "fail-on", "Exit 7 unless every listed gate passes: "+assurance.GateList())
	return cmd
}

// flagError drops the text that pflag quotes from the command line. It may be
// a private path, or contain line breaks that a CI log would interpret.
func flagError(_ *cobra.Command, err error) error {
	var invalid *pflag.InvalidValueError
	var missing *pflag.ValueRequiredError
	switch {
	case errors.As(err, &invalid):
		return errors.New("invalid value for --" + invalid.GetFlag().Name)
	case errors.As(err, &missing):
		return errors.New("missing value for --" + missing.GetFlag().Name)
	}
	return errors.New("unknown or malformed flag; see assess --help")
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

type assessSide struct {
	Inventory  string   `json:"inventory"`
	States     []string `json:"states"`
	Bindings   []string `json:"bindings"`
	Workspaces string   `json:"workspaces"`
	Context    []string `json:"context"`
}

type assessManifest struct {
	Version     int        `json:"version"`
	Source      assessSide `json:"source"`
	Destination assessSide `json:"destination"`
	Mapping     string     `json:"mapping"`
	Policy      string     `json:"policy"`
	Previous    string     `json:"previous"`
}

// readManifest also returns the optional keys that were left out or empty.
func readManifest(path string) (assessManifest, []string, error) {
	var m assessManifest
	f, err := os.Open(path)
	if err != nil {
		return m, nil, errors.New("cannot open --manifest")
	}
	defer f.Close()
	if inventory.Decode(f, &m) != nil || m.Version != 1 {
		return m, nil, errors.New("invalid --manifest: expected version 1 JSON without unknown, repeated or null keys")
	}
	// The system resolves links before "..", so neither the manifest's
	// directory nor a listed path may be simplified as text.
	dir, _ := filepath.Split(path)
	if dir == "" {
		dir = "."
	}
	if dir, err = filepath.EvalSymlinks(dir); err != nil {
		return m, nil, errors.New("cannot open --manifest")
	}
	resolve := func(file *string) {
		if *file != "" && !filepath.IsAbs(*file) {
			*file = dir + string(filepath.Separator) + *file
		}
	}
	var missing []string
	for _, s := range []struct {
		name string
		*assessSide
	}{{"source", &m.Source}, {"destination", &m.Destination}} {
		if s.Inventory == "" {
			return m, nil, errors.New("manifest " + s.name + ".inventory: required")
		}
		if len(s.States) == 0 && (len(s.Bindings) > 0 || s.Workspaces != "") {
			return m, nil, errors.New("manifest " + s.name + ".states: required by bindings or workspaces")
		}
		for _, list := range []struct {
			key   string
			files []string
		}{{"states", s.States}, {"context", s.Context}} {
			if slices.Contains(list.files, "") {
				return m, nil, errors.New("manifest " + s.name + "." + list.key + ": empty file name")
			}
			for i := range list.files {
				resolve(&list.files[i])
			}
			if len(list.files) == 0 {
				missing = append(missing, s.name+"."+list.key)
			}
		}
		if len(s.Bindings) == 0 {
			missing = append(missing, s.name+".bindings")
		}
		if s.Workspaces == "" {
			missing = append(missing, s.name+".workspaces")
		}
		resolve(&s.Inventory)
		resolve(&s.Workspaces)
	}
	for _, file := range []struct {
		key  string
		path *string
	}{{"mapping", &m.Mapping}, {"policy", &m.Policy}, {"previous", &m.Previous}} {
		if *file.path == "" {
			missing = append(missing, file.key)
		}
		resolve(file.path)
	}
	return m, missing, nil
}

// The shared review builder names migration-review flags in its messages.
var manifestKeys = strings.NewReplacer(
	"--destination-workspaces", "destination.workspaces", "--destination-bind", "destination.bindings",
	"--destination-state", "destination.states", "--workspaces", "source.workspaces", "--bind", "source.bindings",
	"--state", "source.states", "--mapping", "mapping", "--policy", "policy")

func manifestError(err error) error {
	message := manifestKeys.Replace(err.Error())
	var input inputError
	if errors.As(err, &input) {
		return fmt.Errorf("manifest %s: %s", input.key, message)
	}
	return errors.New("manifest evidence: " + message)
}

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
		return errors.New("--fail-on new-blockers and unreviewed-changes require previous in the manifest")
	}
	in, err := manifest.review(now, o.private != "")
	if err != nil {
		return err
	}
	if err := cmd.Context().Err(); err != nil {
		return err
	}
	in.NotSupplied, in.AsOf, in.MaxAge, in.Gates = missing, now, o.maxAge, o.gates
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
		return now, errors.New("provide --manifest")
	}
	if err := assurance.CheckFormat(o.format); err != nil {
		return now, err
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
		return in, manifestError(err)
	}
	in.Current = built.report
	for _, side := range []struct {
		name      string
		snapshots []inventory.Snapshot
	}{{"source", built.source}, {"destination", built.targets}} {
		for i, s := range side.snapshots {
			evidence := assurance.Inventory{Side: side.name, Context: i > 0}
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
	f, err := os.Open(m.Previous)
	if err != nil {
		return in, errors.New("manifest previous: cannot open review")
	}
	defer f.Close()
	previous, err := migration.ReadPrevious(f)
	if err != nil {
		return in, fmt.Errorf("manifest previous: %w", err)
	}
	if in.Progress, err = previous.Compare(current, true); err != nil {
		return in, fmt.Errorf("manifest previous: %w", err)
	}
	in.Previous = &previous.Report
	return in, nil
}

// prepare rejects a review to keep if a later comparison would refuse it. It
// never holds the encoded review, which can be larger than the review itself.
func prepare(report migration.Report, keep bool) (migration.PrivateReview, error) {
	if !keep {
		return migration.IndexReview(report)
	}
	r, w := io.Pipe()
	done := make(chan error)
	go func() {
		err := report.Render(w, "json")
		w.Close()
		done <- err
	}()
	current, err := migration.ReadPrevious(r)
	// Stop a writer blocked on an early rejection before waiting for it.
	// Its closed-pipe error is a consequence, not the reason for rejection.
	r.Close()
	if encodeErr := <-done; encodeErr != nil && !errors.Is(encodeErr, io.ErrClosedPipe) {
		return migration.PrivateReview{}, errors.New("cannot serialize private review")
	}
	return current, err
}

// publish keeps the private file only if the redacted report was delivered.
func (o *assessOptions) publish(cmd *cobra.Command, report *assurance.Report, private *migration.Report) error {
	// Turn a closed pipe into an error, so that it cannot end the process
	// before the private file is removed.
	pipe := make(chan os.Signal, 1)
	signal.Notify(pipe, syscall.SIGPIPE)
	defer signal.Stop(pipe)
	save := func(w io.Writer) error { return private.Render(w, "json") }
	return withPrivate(cmd.Context(), o.private, save, createPrivate, func(context.Context) error {
		if err := report.Render(Output{cmd.OutOrStdout()}, o.format); err != nil {
			return errors.New("cannot write assessment verdict")
		}
		return nil
	})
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
	ctx, stop := signal.NotifyContext(parent, os.Interrupt, syscall.SIGTERM)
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
