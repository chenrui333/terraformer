// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

// importRegions imports one disk into each region, like a provider command.
func importRegions(t *testing.T, run *importRun, dir string, services ...*outcomeService) error {
	t.Helper()
	for i, service := range services {
		if err := importSample(t, run, dir, []string{"one", "two", "three"}[i], map[string]*outcomeService{"disks": service}); err != nil {
			return err
		}
	}
	return nil
}

func statuses(o importreport.Outcome) []string {
	var all []string
	for _, scope := range o.Scopes {
		all = append(all, string(scope.Output.Status))
	}
	return all
}

func regionFolder(dir, region string) string { return filepath.Join(dir, "sample", "disks", region) }

// A write can fail after earlier regions are live. The user must learn which
// ones, and the same command must finish the rest.
func TestLateFailureSaysWhatIsPublished(t *testing.T) {
	quietLog(t)
	for _, strict := range []bool{false, true} {
		dir := t.TempDir()
		// Only rendering finds a file of the user with a generated name.
		foreign := filepath.Join(regionFolder(dir, "two"), "provider.tf")
		if err := errors.Join(os.MkdirAll(filepath.Dir(foreign), 0o700), os.WriteFile(foreign, []byte("# mine\n"), 0o600)); err != nil {
			t.Fatal(err)
		}
		run := &importRun{ctx: t.Context(), strict: strict}
		o, err := readOutcome(t, run, importRegions(t, run, dir, disks("a"), disks("a"), disks("a")))
		want := []string{"published", "failed"} // the third was not reached
		if strict {
			want = append(want, "withheld")
		}
		if code, _ := ExitStatus(err); code != 1 || o.Published || !slices.Equal(statuses(o), want) {
			t.Fatalf("strict %v: exit %d, %v, %v", strict, code, statuses(o), err)
		}
		for i, status := range want {
			line := "\n  " + filepath.ToSlash(dir) + "/sample/{service}/" + []string{"one", "two", "three"}[i] + "/: " + status
			if !strings.Contains(filepath.ToSlash(err.Error()), line) {
				t.Errorf("strict %v: no %q in %v", strict, line, err)
			}
		}
		if string(savedFile(t, foreign)) != "# mine\n" || files(t, filepath.Dir(foreign)) != 2 { // and the lock
			t.Error("the failed region changed")
		}
		state := filepath.Join(regionFolder(dir, "one"), "terraform.tfstate")
		before, err := os.Stat(state)
		if err := errors.Join(err, os.Remove(foreign)); err != nil {
			t.Fatal(err)
		}
		run = &importRun{ctx: t.Context(), strict: strict}
		o, err = readOutcome(t, run, importRegions(t, run, dir, disks("a"), disks("a"), disks("a")))
		if err != nil || !o.Published || !slices.Equal(statuses(o), []string{"published", "published", "published"}) {
			t.Fatalf("strict %v: the same command again: %v, %v", strict, statuses(o), err)
		}
		if after, err := os.Stat(state); err != nil || !os.SameFile(before, after) || !before.ModTime().Equal(after.ModTime()) {
			t.Errorf("strict %v: wrote identical output again: %v", strict, err)
		}
	}
}

// SIGTERM cancels the context of the command.
func TestCancelBetweenScopes(t *testing.T) {
	quietLog(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	run, dir := &importRun{ctx: ctx, strict: true}, t.TempDir()
	if err := importRegions(t, run, dir, disks("a"), disks("a")); err != nil {
		t.Fatal(err)
	}
	publish := run.pending[0].publish
	run.pending[0].publish = func() error { defer cancel(); return publish() }
	o, err := readOutcome(t, run, nil)
	if !errors.Is(err, context.Canceled) || o.Scopes[0].Output.Status != importreport.OutputPublished || o.Scopes[1].Output.Published {
		t.Errorf("%v, %v", statuses(o), err)
	}
	if _, err := os.Stat(filepath.Join(regionFolder(dir, "two"), "terraform.tfstate")); !os.IsNotExist(err) {
		t.Errorf("wrote after the signal: %v", err)
	}
}

// What must stop the publication anyway must not wait for a long discovery.
func TestOutputIsCheckedBeforeDiscovery(t *testing.T) {
	quietLog(t)
	for _, strict := range []bool{false, true} {
		dir := t.TempDir()
		journal := filepath.Join(regionFolder(dir, "one"), ".terraformer-publish")
		if err := errors.Join(os.MkdirAll(journal, 0o700), os.WriteFile(journal+".lock", nil, 0o600)); err != nil {
			t.Fatal(err)
		}
		discovered := false
		service := &outcomeService{discover: func(s *terraformutils.Service) error {
			discovered = true
			addDisks(s, "a")
			return nil
		}}
		run := &importRun{ctx: t.Context(), strict: strict}
		o, err := readOutcome(t, run, importRegions(t, run, dir, service))
		command := "terraformer recover " + strings.TrimSuffix(filepath.Dir(journal), "/")
		if code, _ := ExitStatus(err); code != 1 || discovered || !slices.Equal(statuses(o), []string{"needs-recovery"}) || o.Scopes[0].Output.Published {
			t.Errorf("strict %v: exit %d, discovered %v, %v, %v", strict, code, discovered, statuses(o), err)
		}
		if filepath.Separator == '/' && !strings.Contains(err.Error(), command) {
			t.Errorf("no %q in %v", command, err)
		}
		root := NewCmdRoot()
		root.SetArgs([]string{"recover", regionFolder(dir, "one") + "/"})
		if err := root.Execute(); err != nil {
			t.Fatal(err)
		}
		run = &importRun{ctx: t.Context(), strict: strict}
		if o, err := readOutcome(t, run, importRegions(t, run, dir, service)); err != nil || !discovered || !o.Published {
			t.Errorf("strict %v: after recovery: %v, %v", strict, statuses(o), err)
		}
	}
}

func TestPlanLockIsCheckedBeforeDiscovery(t *testing.T) {
	quietLog(t)
	dir := t.TempDir()
	lock := filepath.Join(dir, "sample", "terraformer", "one", "plan.json.lock")
	if err := os.MkdirAll(lock, 0o700); err != nil {
		t.Fatal(err)
	}
	run := &importRun{ctx: t.Context(), command: importreport.CommandPlan}
	o, err := readOutcome(t, run, importRegions(t, run, dir, &outcomeService{discover: func(*terraformutils.Service) error {
		t.Error("started the discovery")
		return nil
	}}))
	if err == nil || !strings.Contains(err.Error(), "remove the folder") || !strings.Contains(err.Error(), "plan.json.lock") || !slices.Equal(statuses(o), []string{"failed"}) {
		t.Errorf("%v, %v", statuses(o), err)
	}
}

// Two commands can discover at the same time. The slower one must not replace
// what the faster one wrote, and must not mind its own earlier regions.
func TestConcurrentImports(t *testing.T) {
	quietLog(t)
	for _, command := range []string{importreport.CommandImport, importreport.CommandPlan} {
		for _, strict := range []bool{false, true} {
			dir := t.TempDir()
			path := filepath.Join(regionFolder(dir, "two"), "terraform.tfstate")
			if command == importreport.CommandPlan {
				path = filepath.Join(dir, "sample", "terraformer", "two", "plan.json")
			}
			other := func(name string) *outcomeService {
				return &outcomeService{discover: func(s *terraformutils.Service) error {
					addDisks(s, "slow")
					fast := &importRun{ctx: t.Context(), command: command}
					return importSample(t, fast, dir, "two", map[string]*outcomeService{"disks": disks(name)})
				}}
			}
			run := &importRun{ctx: t.Context(), strict: strict, command: command}
			o, err := readOutcome(t, run, importRegions(t, run, dir, disks("a"), other("fast")))
			if code, _ := ExitStatus(err); code != 1 || !strings.Contains(err.Error(), "after this one started") || !slices.Equal(statuses(o), []string{"published", "failed"}) {
				t.Errorf("%s strict %v: exit %d, %v, %v", command, strict, code, statuses(o), err)
			}
			if !strings.Contains(string(savedFile(t, path)), "canary-id-fast") {
				t.Errorf("%s strict %v: replaced the output of the other command", command, strict)
			}
			run = &importRun{ctx: t.Context(), strict: strict, command: command}
			if o, err := readOutcome(t, run, importRegions(t, run, dir, disks("a"), disks("slow"))); err != nil || !o.Published {
				t.Errorf("%s strict %v: the same command again: %v", command, strict, err)
			}
		}
	}
}

// The temporary folder can fill up at a later region. Nothing is live then.
func TestTemporaryFolderFillsUp(t *testing.T) {
	quietLog(t)
	run, dir := &importRun{ctx: t.Context(), strict: true}, t.TempDir()
	if err := importRegions(t, run, dir, disks("a")); err != nil {
		t.Fatal(err)
	}
	full, err := os.Open(os.DevNull) // refuses every write
	if err != nil {
		t.Fatal(err)
	}
	held := run.held.file
	run.held.file = full
	err = importSample(t, run, dir, "two", map[string]*outcomeService{"disks": disks("a")})
	run.held.file = held
	o, err := readOutcome(t, run, errors.Join(err, full.Close()))
	if err == nil || !strings.Contains(err.Error(), "cannot hold the import on disk") || !slices.Equal(statuses(o), []string{"withheld", "failed"}) || files(t, dir) != 0 {
		t.Errorf("%v, %v", statuses(o), err)
	}
}

// leavingProvider puts a file into the journal while its output is written, so
// that the cleanup after the commit must stop.
type leavingProvider struct {
	outputTestProvider
	file string
}

func (p *leavingProvider) GetProviderData(args ...string) map[string]interface{} {
	_ = os.WriteFile(p.file, nil, 0o600)
	return p.outputTestProvider.GetProviderData(args...)
}

func TestLiveOutputWithJournal(t *testing.T) {
	quietLog(t)
	provider, plan, dir := replayFixture(t)
	run := &importRun{ctx: t.Context(), command: importreport.CommandImport}
	plan.Options.run = run
	leaving := &leavingProvider{*provider, filepath.Join(dir, ".terraformer-publish", "foreign")}
	report := plan.Options.startReport()
	plan.Options.beginScope(report, leaving)
	report.RecognizeService("svc")
	report.ServiceDiscovered("svc", 0, 1)
	err := plan.publish(leaving, report, 0)
	o, err := readOutcome(t, run, err)
	if err != nil || !o.Published || !slices.Equal(statuses(o), []string{"needs-recovery"}) {
		t.Fatalf("%v, %v", statuses(o), err)
	}
	savedFile(t, filepath.Join(dir, "terraform.tfstate"))
}

// An import must not end in an error about its report after it has published.
func TestReportFileIsCheckedFirst(t *testing.T) {
	quietLog(t)
	sample := providers[0]
	path := filepath.Join(t.TempDir(), "report.json")
	if err := os.WriteFile(path, []byte("earlier"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"import", sample.key, "--resources=canary"}, {"plan", sample.key, "--resources=canary"}, {"import", "plan", "canary.json"}} {
		run := &importRun{}
		root := newCmdRoot(run)
		root.SetErr(io.Discard)
		root.SetArgs(append(args, "--report="+path))
		if err := run.end(root.ExecuteContext(t.Context())); err == nil || !strings.Contains(err.Error(), "already exists") || run.report != nil {
			t.Errorf("%v: %v", args, err)
		}
	}
	if string(savedFile(t, path)) != "earlier" {
		t.Error("changed the earlier report")
	}

	// It can still fail later, for example on a full disk.
	run, dir := &importRun{ctx: t.Context(), strict: true}, t.TempDir()
	if err := importRegions(t, run, dir, disks("a")); err != nil {
		t.Fatal(err)
	}
	run.path, run.format = filepath.Join(dir, "missing", "report.json"), reportOutcome
	err := run.end(run.publishPending())
	if code, _ := ExitStatus(err); code != 1 || !strings.Contains(err.Error(), "report file") || !strings.Contains(err.Error(), "/one/: published") {
		t.Errorf("exit %d, %v", code, err)
	}
}
