// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
	"github.com/chenrui333/terraformer/terraformutils/terraformoutput"
	"github.com/spf13/cobra"
)

// earlierOutput is what the folders of a scope contained before its discovery.
type earlierOutput struct {
	folders map[string]terraformoutput.Folder
	plan    string // Digest of the plan file, or "".
}

// inspectOutput finds, before discovery, what must stop the publication of a
// scope anyway. It leaves nothing behind.
func (options *ImportOptions) inspectOutput(provider terraformutils.ProviderGenerator) error {
	bucket, err := options.bucketState()
	if err != nil {
		return err
	}
	if options.Plan {
		folder := options.folder(provider, "terraformer")
		path := filepath.Join(folder, planFile)
		if err := checkPlanLock(path); err != nil {
			return err
		}
		if err := terraformoutput.CheckWritable(folder); err != nil {
			return err
		}
		digest, err := fileDigest(path)
		options.earlier = &earlierOutput{plan: digest}
		return err
	}
	var paths []string
	for _, service := range options.Resources {
		if path := options.folder(provider, service); !slices.Contains(paths, path) {
			paths = append(paths, path)
		}
	}
	folders, err := terraformoutput.Inspect(paths, bucket)
	options.earlier = &earlierOutput{folders: folders}
	return err
}

func (options *ImportOptions) folder(provider terraformutils.ProviderGenerator, service string) string {
	return Path(options.PathPattern, provider.GetName(), service, options.PathOutput)
}

// checkPlanLock names what a killed export leaves behind. The system does not
// remove this lock, and nothing proves that its owner is gone.
func checkPlanLock(path string) error {
	lock := path + ".lock"
	_, err := os.Lstat(lock) // #nosec G703 -- the operator selects the folder
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return fmt.Errorf("another export to %s is active, or one was interrupted, which does not damage the plan. "+
		"If no export is running, remove the folder %s and the files %s, then run the command again",
		path, lock, filepath.Join(filepath.Dir(path), ".plan-*"))
}

// fileDigest returns "" for a missing file.
func fileDigest(path string) (string, error) {
	f, err := os.Open(path) // #nosec G703 -- the operator selects the file
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	h := sha256.New()
	_, err = io.Copy(h, f)
	return fmt.Sprintf("%x", h.Sum(nil)), errors.Join(err, f.Close())
}

// failPublication records why a scope was not written.
func failPublication(report *importreport.Report, scope int, provider string, err error) error {
	report.FailScope(scope, importreport.ResourceEvent{
		Service:  provider,
		Status:   importreport.StatusFailed,
		Category: importreport.ClassifyError(err),
		Error:    err.Error(),
		Reason:   importreport.ReasonFor(err, importreport.ReasonPublication),
	})
	if _, ok := errors.AsType[*terraformoutput.UnfinishedError](err); ok {
		report.ScopeUnfinished(scope)
	}
	return err
}

// checkReportFile stops a command that could not write its report after it has
// published its output. An import can still create a missing folder.
func (run *importRun) checkReportFile(cmd *cobra.Command) error {
	replay := cmd.Name() == "plan" && cmd.HasParent() && cmd.Parent().Name() == "import"
	if run.path == "" || !replay && !importsProvider(cmd) {
		return nil
	}
	if _, err := os.Lstat(run.path); err == nil {
		return fmt.Errorf("the report file %s already exists; delete it or choose another name", run.path)
	}
	dir := filepath.Dir(run.path)
	if _, err := os.Stat(dir); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err := terraformoutput.CheckWritable(dir); err != nil {
		return fmt.Errorf("the report could not be written: %w", err)
	}
	return nil
}

// status says after an error what each scope wrote, and how to continue. It has
// real paths, so it belongs to stderr and not to the outcome.
func (run *importRun) status() string {
	if run.report == nil {
		return ""
	}
	scopes := run.report.Outcome(run.outcome()).Scopes
	written := func(s importreport.ScopeOutcome) bool {
		return s.Output.Published || s.Output.Status == importreport.OutputNeedsRecovery
	}
	if len(scopes) < 2 && !slices.ContainsFunc(scopes, written) {
		return ""
	}
	var text strings.Builder
	text.WriteString("status of the output:")
	recovery := false
	for i, scope := range scopes {
		name := run.folders[i]
		if name == "" {
			name = strings.TrimSpace(scope.Provider + " " + scope.Region)
		}
		fmt.Fprintf(&text, "\n  %s: %s", name, scope.Output.Status)
		switch {
		case scope.Output.Status != importreport.OutputNeedsRecovery:
			if !scope.Output.Published {
				text.WriteString(", its files are as before")
			}
			continue
		case scope.Output.Published:
			text.WriteString(", the new output is complete")
		}
		recovery = true
	}
	text.WriteString("\nregions, projects or accounts that are not in this list were not reached.\n")
	if recovery {
		text.WriteString("run the terraformer recover command from the message above first. ")
	}
	text.WriteString("to continue, run the same command again")
	if run.path != "" {
		text.WriteString(" with a new --report file")
	}
	text.WriteString(". It checks published output again and writes only what changed")
	return text.String()
}
