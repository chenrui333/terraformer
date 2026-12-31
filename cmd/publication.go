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
	if !options.Plan {
		return options.inspectFolders(provider.GetName())
	}
	if _, err := options.bucketState(); err != nil {
		return err
	}
	folder := options.folder(provider.GetName(), "terraformer")
	path := filepath.Join(folder, planFile)
	if err := checkPlanLock(path); err != nil {
		return err
	}
	if err := terraformoutput.CheckWritable(folder); err != nil {
		return err
	}
	digest, err := planDigest(path)
	options.earlier = &earlierOutput{plan: digest}
	if err == nil && digest != "" {
		_, err = loadPrevious(path, provider)
	}
	return err
}

// inspectFolders does this for configuration and state. A replay needs the name
// of its provider before the provider is ready.
func (options *ImportOptions) inspectFolders(provider string) error {
	bucket, err := options.bucketState()
	if err != nil {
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

func (options *ImportOptions) folder(provider, service string) string {
	return Path(options.PathPattern, provider, service, options.PathOutput)
}

// nameScope keeps the folder of the current scope for messages on stderr. The
// options of a provider can change its name, for example to google-beta.
func (options *ImportOptions) nameScope(report *importreport.Report, provider string) {
	run := options.run
	if run == nil {
		return
	}
	if run.folders == nil {
		run.folders = make(map[int]string)
	}
	service := "{service}"
	if options.Plan {
		service = "terraformer"
	}
	run.folders[report.CurrentScope()] = options.folder(provider, service)
}

// checkPlanLock refuses an export while another one may be running. The system
// does not remove this lock with the process, and nothing proves that its owner
// is gone. So the user has to decide.
func checkPlanLock(path string) error {
	lock := path + ".lock"
	info, err := os.Lstat(lock) // #nosec G703 -- the operator selects the folder
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("cannot check for another export to %s: %w", path, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("cannot lock %s: %s exists, and Terraformer did not create it", path, lock)
	}
	entries, err := os.ReadDir(lock)
	if err != nil {
		return fmt.Errorf("cannot check for another export to %s: %w", path, err)
	}
	if len(entries) != 0 {
		return fmt.Errorf("cannot lock %s: the folder %s has files, and Terraformer did not write them", path, lock)
	}
	return fmt.Errorf("another export to %s is active, or one was killed, which does not damage the plan. "+
		"If you are sure that no export is running, remove the empty folder %s, then run the command again", path, lock)
}

// planDigest returns "" for a missing file. Like checkPrevious, it refuses
// anything but a regular file: a pipe or device might never end.
func planDigest(path string) (string, error) {
	info, err := os.Lstat(path) // #nosec G703 -- the operator selects the file
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("refusing to replace non-regular plan %s", path)
	}
	f, err := os.Open(path) // #nosec G703 -- the operator selects the file
	if err != nil {
		return "", err
	}
	if opened, err := f.Stat(); err != nil || !os.SameFile(info, opened) {
		return "", errors.Join(fmt.Errorf("the plan %s changed while it was read", path), err, f.Close())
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
	if err := terraformoutput.CheckFiles(dir); err != nil {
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
				text.WriteString(", not changed by this command")
			}
			continue
		case scope.Output.Published:
			text.WriteString(", the new output is complete")
		}
		recovery = true
	}
	if run.command != importreport.CommandReplay { // A saved plan has one scope.
		text.WriteString("\nregions, projects or accounts that are not in this list were not reached.")
	}
	text.WriteString("\n")
	if recovery {
		text.WriteString("first recover the interrupted import, as the message above says. ")
	}
	text.WriteString("to continue, run the same command again")
	if run.path != "" {
		text.WriteString(" with a new --report file")
	}
	text.WriteString(". It checks published output again and writes only what changed")
	return text.String()
}
