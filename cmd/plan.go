// SPDX-License-Identifier: Apache-2.0
package cmd

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
	"github.com/chenrui333/terraformer/terraformutils/terraformoutput"
	terraformerVersion "github.com/chenrui333/terraformer/version"
	goversion "github.com/hashicorp/go-version"
	"github.com/spf13/cobra"
)

var errProviderVersion = errors.New("invalid provider version in the plan")

// releaseVersion accepts only the full and usual form of a version, with the
// parser that Terraform uses for constraints. Its input can be an edited plan.
// That parser allows a tilde, but the configuration does not.
func releaseVersion(text string) bool {
	v, err := goversion.NewSemver(text)
	return err == nil && len(v.Segments()) == 3 && v.Metadata() == "" && v.String() == text && !strings.Contains(text, "~")
}

type ImportPlan struct {
	Version          string
	Provider         string
	ProviderSource   string `json:",omitempty"`
	ProviderVersion  string `json:",omitempty"` // of the plugin that converted the resources
	VerifiedScope    string `json:",omitempty"`
	Options          ImportOptions
	Args             []string
	ImportedResource map[string][]terraformutils.Resource
	decoded          bool
	// Publication may release each resource as soon as it is staged. Only the
	// addresses remain, for the report.
	disposable bool
	// The published output still has a journal.
	unfinished bool
	// The plan file is in place, even if a later step failed.
	exported bool
}

// UnmarshalJSON gives Go callers the same wire checks as LoadPlanfile.
func (plan *ImportPlan) UnmarshalJSON(data []byte) error {
	saved, err := decodePlan(bytes.NewReader(data))
	if err != nil {
		return err
	}
	*plan = *saved
	return nil
}

// Clearing the version of a decoded plan cannot turn it into fresh discovery.
func (plan *ImportPlan) isReplay() bool {
	return plan.decoded || plan.Version != ""
}

func newPlanCmd(run *importRun) *cobra.Command {
	options := ImportOptions{
		run:  run,
		Plan: true,
	}
	cmd := &cobra.Command{
		Use:           "plan",
		Short:         "Plan to import current state to Terraform configuration",
		Long:          "Plan to import current state to Terraform configuration",
		SilenceUsage:  true,
		SilenceErrors: false,
		//Version:       version.String(),
	}

	run.outcomeFlags(cmd)
	for _, subcommand := range providerImporterSubcommands() {
		cmd.AddCommand(subcommand(options))
	}
	return cmd
}

func newCmdPlanImporter(options ImportOptions) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "plan",
		Short: "Import planned state to Terraform configuration",
		Long:  "Import planned state to Terraform configuration",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) (err error) {
			if options.run != nil {
				if options.run.strict {
					return errors.New("--strict checks discovery, which a saved plan does not repeat; use it with terraformer plan")
				}
				options.run.command = importreport.CommandReplay
			}
			plan, err := LoadPlanfile(args[0])
			if err == nil && plan.Options.State == "bucket" {
				if supportErr := terraformoutput.CheckBucketSupport(); supportErr != nil {
					return supportErr
				}
			}
			report := options.startReport()
			service, provider := "plan", "" // The outcome prints only a verified provider.
			reason := importreport.ReasonOperatorInput
			begin := func() {
				output := importreport.Output{Kind: "configuration", State: "local", Location: publicLocation(DefaultPathPattern)}
				if plan != nil {
					output.Location = publicLocation(plan.Options.PathPattern)
					if plan.Options.State == "bucket" {
						output.State = "bucket"
					}
				}
				report.BeginScope(provider, 0, output)
			}
			defer func() {
				if err != nil {
					if report.CurrentScope() < 0 {
						begin()
					}
					if options.context().Err() != nil {
						report.ScopeCancelled()
					}
					// Plan arguments and provider diagnostics may contain credentials.
					report.FailScope(report.CurrentScope(), importreport.ResourceEvent{
						Service: service, Status: importreport.StatusFailed,
						Category: importreport.ClassifyError(err), Error: "plan replay failed",
						Reason: importreport.ReasonFor(err, reason),
					})
					if _, unfinished := errors.AsType[*terraformoutput.UnfinishedError](err); unfinished {
						report.ScopeUnfinished(report.CurrentScope())
					}
				}
			}()
			if err != nil {
				return err
			}

			plan.Options.run = options.run
			plan.disposable = true
			if err := options.context().Err(); err != nil {
				return err
			}
			service = plan.Provider
			target, err := plan.selectProvider(providerGenerators())
			if err != nil {
				return err
			}
			provider = plan.Provider
			begin()
			plan.Options.nameScope(report, provider)
			// Another command can write while the provider and its services start.
			if err := plan.Options.inspectFolders(provider); err != nil {
				reason = importreport.ReasonPublication
				return err
			}
			if err := initSavedProvider(target, plan.Args); err != nil {
				return err
			}

			for _, name := range plan.Options.Resources {
				if err := options.context().Err(); err != nil {
					return err
				}
				if err = target.InitService(name, options.Verbose); err != nil {
					service, reason = name, importreport.ReasonUnsupported
					return err
				}
				report.RecognizeService(name)
			}

			reason = importreport.ReasonPublication
			if err := publishPlan(target, plan); err != nil {
				return err
			}
			for name, resources := range plan.ImportedResource {
				report.Add(importreport.ResourceEvent{Service: name, Status: importreport.StatusSuccess})
				report.ServiceDiscovered(name, 0, len(resources))
			}
			report.ScopePublished(report.CurrentScope(), plan.serviceCounts())
			if plan.unfinished {
				report.ScopeUnfinished(report.CurrentScope())
			}
			plan.recordPublished(report)
			return nil
		},
	}
	return cmd
}

func LoadPlanfile(path string) (*ImportPlan, error) {
	f, err := os.Open(path) // #nosec G703 -- the operator selects the file
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return decodePlan(f)
}

// inputSize is only a hint. It returns zero if the size is not known.
func inputSize(input io.Reader) int64 {
	switch input := input.(type) {
	case *os.File:
		if info, err := input.Stat(); err == nil {
			return info.Size()
		}
	case interface{ Size() int64 }: // Readers of strings and bytes.
		return input.Size()
	}
	return 0
}

func decodePlan(input io.Reader) (*ImportPlan, error) {
	plan := &ImportPlan{decoded: true}
	if err := plan.decode(input); err != nil {
		// Another version can have other fields. That is not damage.
		if file, ok := input.(io.ReadSeeker); ok && plan.Version == "" {
			if _, err := file.Seek(0, io.SeekStart); err == nil {
				plan.Version = findVersion(file)
			}
		}
		if plan.Version != "" {
			if err := plan.checkVersion(); err != nil {
				return nil, err
			}
		}
		return nil, fmt.Errorf("the plan is damaged, or not a plan file: %w; regenerate the plan", err)
	}
	if err := plan.checkCompatibility(); err != nil {
		return nil, err
	}
	return plan, nil
}

// findVersion reads only the version of a plan, wherever it is. It keeps no more
// than one value at a time, and returns "" if there is none.
func findVersion(input io.Reader) (version string) {
	dec := json.NewDecoder(input)
	if token, err := dec.Token(); err != nil || token != json.Delim('{') {
		return ""
	}
	for dec.More() {
		key, err := dec.Token()
		if err != nil {
			return ""
		}
		if name, ok := key.(string); ok && strings.EqualFold(name, "Version") {
			if dec.Decode(&version) != nil {
				return ""
			}
			return version
		}
		for depth := 0; ; {
			token, err := dec.Token()
			if err != nil {
				return ""
			}
			switch token {
			case json.Delim('{'), json.Delim('['):
				depth++
			case json.Delim('}'), json.Delim(']'):
				depth--
			}
			if depth == 0 {
				break
			}
		}
	}
	return ""
}

func (plan *ImportPlan) decode(input io.Reader) error {
	// JSON null decoded directly into a string becomes "", which can select
	// a different provider variant or fall back to environment credentials.
	var args []*string
	versioned := false
	dec := json.NewDecoder(input)
	dec.UseNumber()
	dec.DisallowUnknownFields()
	// Decode buffers a full JSON value. Walk the containers so that the
	// decoder retains at most the largest resource or metadata field.
	token, err := dec.Token()
	if err != nil {
		return err
	}
	if token != json.Delim('{') {
		return errors.New("expected a plan object")
	}
	for dec.More() {
		key, err := dec.Token()
		if err != nil {
			return err
		}
		name := key.(string) // Object keys are always strings.
		var dst any
		switch {
		case strings.EqualFold(name, "Version"):
			dst = &plan.Version
		case strings.EqualFold(name, "Provider"):
			dst = &plan.Provider
		case strings.EqualFold(name, "ProviderSource"):
			dst = &plan.ProviderSource
		case strings.EqualFold(name, "ProviderVersion"):
			if versioned {
				return errProviderVersion
			}
			var value *string // Only an older plan has no version at all.
			if err := dec.Decode(&value); err != nil || value == nil || !releaseVersion(*value) {
				return errProviderVersion
			}
			versioned, plan.ProviderVersion = true, *value
			continue
		case strings.EqualFold(name, "VerifiedScope"):
			dst = &plan.VerifiedScope
		case strings.EqualFold(name, "Options"):
			dst = &plan.Options
		case strings.EqualFold(name, "Args"):
			dst = &args
		case strings.EqualFold(name, "ImportedResource"):
			if err := plan.decodeInventory(dec, inputSize(input)); err != nil {
				return err
			}
			continue
		default:
			return fmt.Errorf("json: unknown field %q", name)
		}
		if err := dec.Decode(dst); err != nil {
			return err
		}
	}
	if _, err := dec.Token(); err != nil { // }
		return err
	}
	if _, err := dec.Token(); err != io.EOF {
		return errors.New("unexpected content after the plan")
	}
	if args != nil {
		plan.Args = make([]string, len(args))
		for i, arg := range args {
			if arg == nil {
				return fmt.Errorf("invalid plan argument at index %d", i)
			}
			plan.Args[i] = *arg
		}
	}
	return nil
}

const rowsPerPiece = 1024

func (plan *ImportPlan) decodeInventory(dec *json.Decoder, size int64) error {
	token, err := dec.Token()
	if err != nil {
		return err
	}
	if token == nil {
		plan.ImportedResource = nil
		return nil
	}
	if token != json.Delim('{') {
		return errors.New("expected ImportedResource to be an object")
	}
	if plan.ImportedResource == nil {
		plan.ImportedResource = make(map[string][]terraformutils.Resource)
	}
	for dec.More() {
		key, err := dec.Token()
		if err != nil {
			return err
		}
		service := key.(string)
		token, err = dec.Token()
		if err != nil {
			return err
		}
		if token == nil {
			plan.ImportedResource[service] = nil
			continue
		}
		if token != json.Delim('[') {
			return errors.New("expected a service resource array")
		}
		// Growing one slice copies every row several times. After the first
		// piece, make room for the rest of the service, as if all remaining
		// services had the same size. Collect more pieces if that is too
		// little, and join them when the count is known.
		var pieces [][]terraformutils.Resource
		rows := []terraformutils.Resource{}
		start := dec.InputOffset()
		for dec.More() {
			if len(rows) == rowsPerPiece && pieces == nil {
				// No complete row is shorter than the lower limit.
				perRow := max(256, (dec.InputOffset()-start)/rowsPerPiece)
				services := max(1, len(plan.Options.Resources)-len(plan.ImportedResource))
				rest := int(max(0, size-dec.InputOffset())/perRow) / services
				rows = append(make([]terraformutils.Resource, 0, rowsPerPiece+rest+rest/32), rows...)
				pieces = [][]terraformutils.Resource{}
			} else if len(rows) == cap(rows) && pieces != nil {
				pieces = append(pieces, rows)
				rows = make([]terraformutils.Resource, 0, rowsPerPiece)
			}
			rows = append(rows, terraformutils.Resource{})
			if err := dec.Decode(&rows[len(rows)-1]); err != nil {
				return err
			}
		}
		if _, err := dec.Token(); err != nil { // ]
			return err
		}
		if len(pieces) != 0 {
			rows = slices.Concat(append(pieces, rows)...)
		}
		plan.ImportedResource[service] = rows
	}
	_, err = dec.Token() // }
	return err
}

func (plan *ImportPlan) checkCompatibility() error {
	// Older plans need recovery guidance before the generic version check.
	switch plan.Provider {
	case "metal", "alicloud", "gmailfilter":
		return fmt.Errorf("the %q provider was removed; use the exact Terraformer build that created this plan (version %q)", plan.Provider, plan.Version)
	}
	if err := plan.checkSelectors(); err != nil {
		return err
	}
	if err := plan.checkCredentials(); err != nil {
		return err
	}
	// A version like "dev" does not identify the publisher used at discovery.
	requiresSource := plan.Provider == "octopusdeploy" || plan.Provider == "xenorchestra"
	want := terraformutils.ProviderSource(plan.Provider)
	if (requiresSource || plan.ProviderSource != "") && !strings.EqualFold(plan.ProviderSource, want) {
		return fmt.Errorf("missing or incompatible plan provider source for %q; initialize %s and regenerate the plan", plan.Provider, want)
	}
	if plan.ProviderVersion != "" && !releaseVersion(plan.ProviderVersion) {
		return fmt.Errorf("%w; regenerate the plan", errProviderVersion)
	}
	if err := plan.checkVersion(); err != nil {
		return err
	}
	if _, key := plan.missingTarget(); key != "" {
		return fmt.Errorf("%s: missing discovery target %s; regenerate the plan", plan.Provider, key)
	}
	return nil
}

func (plan *ImportPlan) checkVersion() error {
	if plan.Version != terraformerVersion.Version {
		return fmt.Errorf("planfile version did not match. expected: %s, actual: %s; use the original Terraformer build or regenerate the plan", terraformerVersion.Version, plan.Version)
	}
	return nil
}

// Replay is offline. Never obtain new credentials from an editable plan or
// silently adopt an inventory from before account or cluster verification.
func (plan *ImportPlan) checkScope() error {
	if plan.VerifiedScope == "" && plan.Provider != "aws" && plan.Provider != "kubernetes" && plan.Provider != "helm" {
		return nil
	}
	if len(plan.VerifiedScope) == 64 {
		if _, err := hex.DecodeString(plan.VerifiedScope); err == nil {
			return nil
		}
	}
	return errors.New("missing or invalid verified inventory scope; back up previous output and regenerate in a fresh destination")
}

// stamped returns the copy of an inventory that a plan file holds.
func (plan *ImportPlan) stamped() (*ImportPlan, error) {
	if plan.Options.State == "bucket" {
		if err := terraformoutput.CheckBucketSupport(); err != nil {
			return nil, err
		}
	}
	// Stamp the copy only. Re-exporting a saved plan must not silently
	// upgrade its version, migrate its publisher or resolve a new target.
	saved := *plan
	if !saved.isReplay() {
		saved.pinDiscoveryTarget()
		saved.Version = terraformerVersion.Version
		if saved.ProviderSource == "" {
			saved.ProviderSource = terraformutils.ProviderSource(saved.Provider)
		}
	}
	if err := saved.checkCompatibility(); err != nil {
		return nil, err
	}
	if err := saved.validateResources(); err != nil {
		return nil, err
	}
	if err := saved.checkScope(); err != nil {
		return nil, err
	}
	// Compare the same public targets we will persist for replay.
	var err error
	saved.Args, err = savedPlanArgs(saved.Provider, saved.Args, plan.Version == "")
	return &saved, err
}

// checkReplay repeats the checks of a replay that need no plugin.
func (plan *ImportPlan) checkReplay(provider terraformutils.ProviderGenerator) error {
	if err := plan.checkSettings(); err != nil {
		return err
	}
	if err := plan.validateForPublication(provider); err != nil {
		return err
	}
	if err := plan.checkScope(); err != nil {
		return err
	}
	_, err := savedPlanArgs(plan.Provider, plan.Args, false)
	return err
}

// loadPrevious reads a plan that a new one would replace. A command also passes
// its provider, and gets an error for a plan that no replay accepts. Go callers
// can export plans without the settings of a replay, and replace them.
func loadPrevious(path string, provider terraformutils.ProviderGenerator) (*ImportPlan, error) {
	old, err := LoadPlanfile(path)
	if err == nil && provider != nil {
		err = old.checkReplay(provider)
	} else if err == nil {
		err = old.validateResources()
	}
	if err != nil {
		return nil, fmt.Errorf("refusing to replace %s, because this Terraformer version cannot use it. Move the file away, then run the command again: %w", path, err)
	}
	return old, nil
}

// checkPrevious refuses to replace a file that is not a plan of the same scope,
// or that has more resources. The result is nil if there is no file.
func (plan *ImportPlan) checkPrevious(planfilePath string) (os.FileInfo, error) {
	previous, err := os.Lstat(planfilePath)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !previous.Mode().IsRegular() {
		return nil, fmt.Errorf("refusing to replace non-regular plan %s", planfilePath)
	}
	old, err := loadPrevious(planfilePath, nil)
	if err != nil {
		return nil, err
	}
	if err := terraformoutput.CheckReplacement(old.outputOwner(), plan.outputOwner(), old.serviceCounts(), plan.serviceCounts()); err != nil {
		return nil, fmt.Errorf("cannot replace %s: %w", planfilePath, err)
	}
	return previous, nil
}

// checkPlanDestination reports what ExportPlanFile would refuse, and writes
// nothing.
func (plan *ImportPlan) checkPlanDestination(path, filename string) error {
	stamped, err := plan.stamped()
	if err != nil {
		return err
	}
	if info, err := os.Stat(path); err == nil && !info.IsDir() {
		return fmt.Errorf("the plan folder %s is not a directory", path)
	} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	planfilePath := filepath.Join(path, filename)
	if err := checkPlanLock(planfilePath); err != nil {
		return err
	}
	_, err = stamped.checkPrevious(planfilePath)
	return err
}

func ExportPlanFile(inventory *ImportPlan, path, filename string) (result error) {
	plan, err := inventory.stamped()
	if err != nil {
		return err
	}
	if err := plan.Options.context().Err(); err != nil {
		return err
	}
	if !filepath.IsLocal(filename) || filepath.Base(filename) != filename || filename == "." {
		return fmt.Errorf("invalid plan filename %q", filename)
	}
	planfilePath := filepath.Join(path, filename)
	log.Println("Saving planfile to", planfilePath)

	if err := terraformoutput.MkdirAll(path); err != nil {
		return err
	}
	// Serialize the whole read/check/publish transaction, not just the rename.
	lock := planfilePath + ".lock"
	if err := checkPlanLock(planfilePath); err != nil {
		return err
	}
	if err := os.Mkdir(lock, 0o700); err != nil {
		return fmt.Errorf("cannot reserve plan: %w", err)
	}
	// Pin the directory through encoding. A replacement at the same path
	// belongs to another writer and must neither authorize nor be removed.
	reservation, err := os.Open(lock)
	if err != nil {
		return err
	}
	checkLock := func() error {
		held, err := reservation.Stat()
		if err != nil {
			return err
		}
		current, err := os.Lstat(lock)
		if err != nil || !held.IsDir() || !os.SameFile(held, current) {
			return fmt.Errorf("plan lock changed while writing %s", planfilePath)
		}
		return nil
	}
	defer func() {
		err := errors.Join(checkLock(), reservation.Close())
		if err == nil {
			err = os.Remove(lock)
		}
		if err != nil {
			result = errors.Join(result, fmt.Errorf("release plan lock: %w", err))
		}
	}()
	previous, err := plan.checkPrevious(planfilePath)
	if err != nil {
		return err
	}
	if earlier := plan.Options.earlier; earlier != nil {
		digest, err := planDigest(planfilePath)
		if err != nil {
			return err
		}
		if digest != earlier.plan {
			return fmt.Errorf("another command changed %s after this one started. It was not replaced; run the command again", planfilePath)
		}
	}
	// Preserve the previous plan until encoding and close both succeed.
	f, err := os.CreateTemp(path, ".plan-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	enc := json.NewEncoder(f)
	enc.SetIndent("", "\t")
	if err := enc.Encode(plan); err != nil {
		return errors.Join(err, f.Close())
	}
	if err := errors.Join(f.Sync(), f.Close()); err != nil {
		return err
	}
	if err := plan.Options.context().Err(); err != nil {
		return err
	}
	if err := checkLock(); err != nil {
		return err
	}
	if err := os.Chmod(path, 0o700); err != nil {
		return err
	}
	if previous == nil {
		if err := os.Link(f.Name(), planfilePath); err != nil {
			return err
		}
		inventory.exported = true
		return syncPlan(path, planfilePath)
	}
	current, err := os.Lstat(planfilePath)
	if err != nil {
		return err
	}
	if !os.SameFile(previous, current) {
		return fmt.Errorf("plan changed while writing %s", planfilePath)
	}
	if err := os.Rename(f.Name(), planfilePath); err != nil {
		return err
	}
	inventory.exported = true
	return syncPlan(path, planfilePath)
}

// The file was synced before it was installed; its new name was not.
func syncPlan(dir, planfilePath string) error {
	if err := terraformoutput.SyncDir(dir); err != nil {
		return fmt.Errorf("plan saved to %s but may not survive power loss: %w", planfilePath, err)
	}
	return nil
}
