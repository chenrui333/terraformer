// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
	"github.com/chenrui333/terraformer/terraformutils/terraformoutput"
	"github.com/chenrui333/terraformer/version"
	"github.com/spf13/cobra"
)

// replayCommand runs terraformer import plan for a provider named sample.
func replayCommand(ctx context.Context, t *testing.T, provider terraformutils.ProviderGenerator, plan *ImportPlan) (importreport.Outcome, error) {
	t.Helper()
	registered := providers
	defer func() { providers = registered }()
	providers = slices.DeleteFunc(slices.Clone(registered), func(p providerDescriptor) bool { return p.key == "sample" })
	providers = append(providers, providerDescriptor{
		"sample", func(ImportOptions) *cobra.Command { return &cobra.Command{Use: "sample"} },
		func() terraformutils.ProviderGenerator { return provider },
	})
	plan.Version = version.Version
	path := filepath.Join(t.TempDir(), "outcome.json")
	run := &importRun{}
	root := newCmdRoot(run)
	root.SetErr(io.Discard)
	root.SetArgs([]string{"import", "plan", writeReplayPlan(t, *plan), "--report=" + path, "--report-format=outcome"})
	err := run.execute(ctx, root)
	var o importreport.Outcome
	if err := json.Unmarshal(savedFile(t, path), &o); err != nil {
		t.Fatal(err)
	}
	if len(o.Scopes) != 1 {
		t.Fatalf("got %+v", o)
	}
	return o, err
}

// twoServices returns a plan with the services first and svc.
func twoServices(t *testing.T) (provider *outputTestProvider, plan *ImportPlan, first, svc string) {
	t.Helper()
	provider, plan, svc = replayFixture(t)
	plan.Options.Resources = []string{"first", "svc"}
	plan.ImportedResource["first"] = []terraformutils.Resource{replayResource("2", "two", "sample_other")}
	return provider, plan, filepath.Join(filepath.Dir(svc), "first"), svc
}

// names accepts both separators, because path patterns have slashes on Windows.
func names(err error, folder string) bool {
	return strings.Contains(filepath.ToSlash(err.Error()), filepath.ToSlash(folder))
}

func folderContent(t *testing.T, dir string) map[string]string {
	t.Helper()
	content := map[string]string{}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		content[entry.Name()] = ""
		if !entry.IsDir() && !strings.HasSuffix(entry.Name(), ".lock") {
			content[entry.Name()] = string(savedFile(t, filepath.Join(dir, entry.Name())))
		}
	}
	return content
}

// A replay must refuse all folders before it creates anything in the first one.
func TestReplayChecksEveryFolderFirst(t *testing.T) {
	quietLog(t)
	for name, tc := range map[string]struct {
		change func(plan *ImportPlan, svc string) error
		want   string
		status importreport.OutputStatus
	}{
		"applied state": {func(_ *ImportPlan, svc string) error {
			return os.WriteFile(filepath.Join(svc, "terraform.tfstate"), []byte(`{"version":4,"serial":7}`), 0o600)
		}, "refusing to replace modified file terraform.tfstate", importreport.OutputFailed},
		"deleted configuration": {func(_ *ImportPlan, svc string) error {
			return os.Remove(filepath.Join(svc, "record.tf"))
		}, "record.tf", importreport.OutputFailed},
		"foreign state": {func(_ *ImportPlan, svc string) error {
			return os.Remove(filepath.Join(svc, ".terraformer-manifest.json"))
		}, "unmanaged file", importreport.OutputFailed},
		"other scope": {func(plan *ImportPlan, _ string) error {
			plan.Options.Zone = "other"
			return nil
		}, "different import scope", importreport.OutputFailed},
		"fewer resources": {func(plan *ImportPlan, _ string) error {
			plan.ImportedResource["svc"] = nil
			return nil
		}, `replacement of service "svc"`, importreport.OutputFailed},
		"interrupted import": {func(_ *ImportPlan, svc string) error {
			return os.Mkdir(filepath.Join(svc, ".terraformer-publish"), 0o700)
		}, "terraformer recover", importreport.OutputNeedsRecovery},
		"read-only folder": {func(_ *ImportPlan, svc string) error {
			return os.Chmod(svc, 0o500) // #nosec G302 -- read-only for the test
		}, "cannot publish to", importreport.OutputFailed},
	} {
		t.Run(name, func(t *testing.T) {
			if name == "read-only folder" && (runtime.GOOS == "windows" || os.Geteuid() == 0) {
				t.Skip("requires enforced POSIX permissions")
			}
			provider, plan, first, svc := twoServices(t)
			if err := ImportFromPlan(provider, plan); err != nil {
				t.Fatal(err)
			}
			if err := errors.Join(os.RemoveAll(first), tc.change(plan, svc)); err != nil {
				t.Fatal(err)
			}
			before := folderContent(t, svc)
			o, err := replayCommand(t.Context(), t, provider, plan)
			if name == "read-only folder" {
				if err := os.Chmod(svc, 0o700); err != nil { // #nosec G302 -- a directory
					t.Fatal(err)
				}
			}
			if err == nil || !strings.Contains(err.Error(), tc.want) || !names(err, svc) {
				t.Errorf("wanted %q for %s, got %v", tc.want, svc, err)
			}
			if tc.status == importreport.OutputFailed && err != nil && names(err, first) {
				t.Errorf("the message names another folder: %v", err)
			}
			if got := o.Scopes[0].Output; got.Status != tc.status || got.Published || o.Published {
				t.Errorf("status %+v", got)
			}
			if _, err := os.Stat(first); !os.IsNotExist(err) {
				t.Errorf("wrote to the first folder before it checked the second: %v", err)
			}
			if !maps.Equal(before, folderContent(t, svc)) {
				t.Error("a refused replay changed the folder")
			}
		})
	}
}

// Another command can publish while a replay starts its provider or a service, or
// after the replay has checked its folders.
func TestReplayKeepsConcurrentOutput(t *testing.T) {
	quietLog(t)
	for _, phase := range []string{"init", "service", "connect"} {
		for _, existing := range []bool{false, true} {
			provider, plan, _, svc := twoServices(t)
			plan.Options.Connect = true
			if existing {
				if err := ImportFromPlan(provider, plan); err != nil {
					t.Fatal(err)
				}
			}
			rival := *plan
			rival.ImportedResource = map[string][]terraformutils.Resource{
				"first": {replayResource("2", "two", "sample_other")}, "svc": {replayResource("1", "rival", "sample_record")},
			}
			plan.ImportedResource["svc"][0] = replayResource("1", "late", "sample_record")
			racing := &hookedProvider{outputTestProvider: *provider, at: phase, hook: func() {
				if err := ImportFromPlan(provider, &rival); err != nil {
					t.Error(err)
				}
			}}
			o, err := replayCommand(t.Context(), t, racing, plan)
			if err == nil || !strings.Contains(err.Error(), "another import changed the output") || o.Published {
				t.Errorf("%s, existing=%v: replaced concurrent output: %v", phase, existing, err)
			}
			if state := string(savedFile(t, filepath.Join(svc, "terraform.tfstate"))); !strings.Contains(state, "rival") {
				t.Errorf("%s, existing=%v: lost the output of the other command", phase, existing)
			}
			if o, err := replayCommand(t.Context(), t, provider, plan); err != nil || !o.Published {
				t.Errorf("%s, existing=%v: the same command again: %v", phase, existing, err)
			}
		}
	}
}

// ImportFromPlan always writes configuration, also with the options of a command
// that wrote a plan. It must check these folders, and not the ones of the plan.
func TestReplayWithPlanOptions(t *testing.T) {
	quietLog(t)
	provider, plan, first, svc := twoServices(t)
	plan.Version, plan.Options.Plan, plan.Options.Connect = version.Version, true, true
	lock := filepath.Join(plan.Options.PathOutput, "sample", "terraformer", "plan.json.lock")
	if err := os.MkdirAll(lock, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := ImportFromPlan(provider, plan); err != nil {
		t.Errorf("the lock of a plan file stopped a replay: %v", err)
	}
	if err := os.Remove(lock); err != nil {
		t.Fatal(err)
	}
	rival := *plan
	rival.ImportedResource = map[string][]terraformutils.Resource{
		"first": {replayResource("2", "two", "sample_other")}, "svc": {replayResource("1", "rival", "sample_record")},
	}
	plan.ImportedResource["svc"][0] = replayResource("1", "late", "sample_record")
	racing := &hookedProvider{outputTestProvider: *provider, at: "connect", hook: func() {
		if err := ImportFromPlan(provider, &rival); err != nil {
			t.Error(err)
		}
	}}
	if err := ImportFromPlan(racing, plan); err == nil || !strings.Contains(err.Error(), "another import changed the output") {
		t.Errorf("replaced concurrent output: %v", err)
	}
	if err := errors.Join(os.RemoveAll(first), os.WriteFile(filepath.Join(svc, "terraform.tfstate"), []byte("{}"), 0o600)); err != nil {
		t.Fatal(err)
	}
	if err := ImportFromPlan(provider, plan); err == nil || !strings.Contains(err.Error(), "modified file") {
		t.Errorf("got %v", err)
	}
	if _, err := os.Stat(first); !os.IsNotExist(err) {
		t.Errorf("wrote to the first folder before it checked the second: %v", err)
	}
}

// Two replays of one plan can run at the same time. One of them is refused, or
// both write the same.
func TestSimultaneousReplays(t *testing.T) {
	quietLog(t)
	_, plan, first, svc := twoServices(t)
	var second error
	holding := &hookedProvider{at: "render", hook: func() {
		_, second = replayCommand(t.Context(), t, &outputTestProvider{testProvider{name: "sample"}}, plan)
	}}
	holding.name = "sample"
	o, err := replayCommand(t.Context(), t, holding, plan)
	if err != nil || !o.Published {
		t.Errorf("the first replay: %v", err)
	}
	if second == nil || !strings.Contains(second.Error(), "already active") || !names(second, first) {
		t.Errorf("the second replay: %v", second)
	}
	savedFile(t, filepath.Join(svc, "terraform.tfstate"))
}

// hookedProvider calls hook once, at one step of a replay.
type hookedProvider struct {
	outputTestProvider
	at   string
	hook func()
}

func (p *hookedProvider) reach(step string) {
	if hook := p.hook; hook != nil && step == p.at {
		p.hook = nil
		hook()
	}
}

func (p *hookedProvider) Init([]string) error { p.reach("init"); return nil }

func (p *hookedProvider) InitService(string, bool) error { p.reach("service"); return nil }

func (p *hookedProvider) GetResourceConnections() map[string]map[string][]string {
	p.reach("connect")
	return nil
}

func (p *hookedProvider) GetProviderData(args ...string) map[string]interface{} {
	p.reach("render")
	return p.outputTestProvider.GetProviderData(args...)
}

// SIGTERM cancels the context of the command.
func TestReplayCancelledAtEachPhase(t *testing.T) {
	quietLog(t)
	provider, plan, first, svc := twoServices(t)
	plan.Options.Connect = true
	if err := ImportFromPlan(provider, plan); err != nil {
		t.Fatal(err)
	}
	before := []map[string]string{folderContent(t, first), folderContent(t, svc)}
	plan.ImportedResource["svc"][0] = replayResource("1", "after", "sample_record")
	for _, phase := range []string{"start", "init", "service", "connect", "render"} {
		ctx, cancel := context.WithCancel(t.Context())
		if phase == "start" {
			cancel()
		}
		hooked := &hookedProvider{at: phase, hook: cancel}
		hooked.name = "sample"
		o, err := replayCommand(ctx, t, hooked, plan)
		cancel()
		if !errors.Is(err, context.Canceled) || o.Published || o.Scopes[0].Output.Published || o.Scopes[0].Output.Status == importreport.OutputNeedsRecovery {
			t.Errorf("%s: %+v, %v", phase, o.Scopes[0].Output, err)
		}
		if !maps.Equal(before[0], folderContent(t, first)) || !maps.Equal(before[1], folderContent(t, svc)) {
			t.Errorf("%s: changed the output", phase)
		}
	}
	if o, err := replayCommand(t.Context(), t, provider, plan); err != nil || !o.Published || !strings.Contains(string(savedFile(t, filepath.Join(svc, "terraform.tfstate"))), "after") {
		t.Errorf("the same command again: %v", err)
	}
}

// The user must learn which folders need recovery. A plan has only one scope,
// so there is nothing that the command did not reach.
func TestReplayStatusNamesTheFolder(t *testing.T) {
	quietLog(t)
	provider, plan, svc := replayFixture(t)
	if err := os.MkdirAll(filepath.Join(svc, ".terraformer-publish"), 0o700); err != nil {
		t.Fatal(err)
	}
	_, err := replayCommand(t.Context(), t, provider, plan)
	if err == nil {
		t.Fatal("wrote over an interrupted import")
	}
	line := "\n  " + filepath.ToSlash(plan.Options.PathOutput) + "/sample/{service}/: needs-recovery\n"
	if text := filepath.ToSlash(err.Error()); !strings.Contains(text, line) || strings.Contains(text, "were not reached") {
		t.Errorf("no %q alone in %v", line, err)
	}
	// Output that is live, but still has a journal.
	provider, plan, svc = replayFixture(t)
	o, err := replayCommand(t.Context(), t, &leavingProvider{*provider, filepath.Join(svc, ".terraformer-publish", "foreign")}, plan)
	if got := o.Scopes[0]; err != nil || !o.Published || got.Output.Status != importreport.OutputNeedsRecovery || got.Counts.Imported != 1 {
		t.Errorf("%+v, %v", got, err)
	}
}

// A Go caller can replay a plan and then save the same object again. What the
// replay saw in its folders says nothing about the plan file.
func TestPlanCanBeSavedAfterReplay(t *testing.T) {
	quietLog(t)
	provider, plan, svc := replayFixture(t)
	dir := t.TempDir()
	if err := ExportPlanFile(plan, dir, "plan.json"); err != nil {
		t.Fatal(err)
	}
	saved, err := LoadPlanfile(filepath.Join(dir, "plan.json"))
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := ImportFromPlan(provider, saved); err != nil {
			t.Fatal(err)
		}
		if err := ExportPlanFile(saved, dir, "plan.json"); err != nil {
			t.Error(err)
		}
	}
	// The same after a replay that was refused.
	if err := os.WriteFile(filepath.Join(svc, "terraform.tfstate"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := ImportFromPlan(provider, saved); err == nil {
		t.Error("replaced a modified state")
	}
	if err := ExportPlanFile(saved, dir, "plan.json"); err != nil {
		t.Error(err)
	}
}

// Each refusal must say what to do, and must not call an old plan damaged.
func TestUnusablePlanSaysWhatToDo(t *testing.T) {
	const damaged, old = "the plan is damaged", "use the original Terraformer build or regenerate the plan"
	_, plan, _ := replayFixture(t)
	plan.Version = version.Version
	whole := string(savedFile(t, writeReplayPlan(t, *plan)))
	for name, tc := range map[string]struct{ data, want string }{
		"empty":                     {"", damaged},
		"cut off":                   {whole[:len(whole)/2], damaged},
		"other file":                {`[]`, damaged},
		"unknown field":             {strings.Replace(whole, `{`, `{"Added":1,`, 1), damaged},
		"joined":                    {whole + whole, damaged},
		"old version":               {strings.Replace(whole, version.Version, "0.1.0", 1), old},
		"old version, other field":  {`{"Version":"0.1.0","Options":{"Removed":true}}`, old},
		"other field, old version":  {`{"Removed":true,"Version":"0.1.0"}`, old},
		"other object, old version": {`{"Removed":{"Version":"` + version.Version + `","List":[[],{}]},"version":"0.1.0","Other":1}`, old},
		"inventory, old version":    {`{"ImportedResource":{"svc":[{"Removed":[1]}]},"Version":"0.1.0"}`, old},
		"no version":                {`{"Removed":{"Version":"0.1.0"}}`, damaged},
	} {
		path := filepath.Join(t.TempDir(), "plan.json")
		if err := os.WriteFile(path, []byte(tc.data), 0o600); err != nil {
			t.Fatal(err)
		}
		if plan, err := LoadPlanfile(path); plan != nil || err == nil || !strings.Contains(err.Error(), tc.want) || strings.Count(err.Error(), "regenerate the plan") != 1 {
			t.Errorf("%s: %v", name, err)
		}
		var decoded ImportPlan
		if err := json.Unmarshal([]byte(tc.data), &decoded); json.Valid([]byte(tc.data)) && (err == nil || !strings.Contains(err.Error(), tc.want)) {
			t.Errorf("%s, decoded by a Go caller: %v", name, err)
		}
	}
}

// After an update, the old plan is still there. That must not show only after
// a long discovery, with the advice to run the command that just failed. The
// same is true for each plan that no replay accepts.
func TestUnusablePlanIsFoundBeforeDiscovery(t *testing.T) {
	quietLog(t)
	for name, change := range map[string]func(plan *ImportPlan){
		"old version":      func(plan *ImportPlan) { plan.Version = "0.1.0" },
		"no services":      func(plan *ImportPlan) { plan.Options.Resources = nil },
		"no output folder": func(plan *ImportPlan) { plan.Options.PathOutput = "" },
		"invalid format":   func(plan *ImportPlan) { plan.Options.Output = "yaml" },
		"missing resource": func(plan *ImportPlan) { plan.ImportedResource["svc"][0].InstanceState = nil },
		"unverified scope": func(plan *ImportPlan) { plan.VerifiedScope = "canary" },
		"other AWS profile": func(plan *ImportPlan) {
			plan.Provider, plan.Args, plan.VerifiedScope = "aws", []string{"us-east-1", "other"}, strings.Repeat("a", 64)
			plan.ImportedResource["svc"][0].Provider = "aws"
		},
	} {
		dir := t.TempDir()
		path := filepath.Join(dir, "sample", "terraformer", "one", "plan.json")
		_, plan, _ := replayFixture(t)
		plan.Version = version.Version
		change(plan)
		old, err := json.Marshal(plan)
		if err := errors.Join(err, os.MkdirAll(filepath.Dir(path), 0o700), os.WriteFile(path, old, 0o600)); err != nil {
			t.Fatal(err)
		}
		discovered := false
		service := func() *outcomeService {
			return &outcomeService{discover: func(s *terraformutils.Service) error {
				discovered = true
				addDisks(s, "a")
				return nil
			}}
		}
		run := &importRun{ctx: t.Context(), command: importreport.CommandPlan}
		_, err = readOutcome(t, run, importRegions(t, run, dir, service()))
		if err == nil || discovered || !strings.Contains(err.Error(), "Move the file away") || !strings.Contains(err.Error(), path) {
			t.Errorf("%s: discovered %v: %v", name, discovered, err)
		}
		if string(savedFile(t, path)) != string(old) {
			t.Errorf("%s: changed the old plan", name)
		}
		if err := os.Rename(path, path+".old"); err != nil {
			t.Fatal(err)
		}
		run = &importRun{ctx: t.Context(), command: importreport.CommandPlan}
		if o, err := readOutcome(t, run, importRegions(t, run, dir, service())); err != nil || !o.Published {
			t.Errorf("%s: after the move: %v", name, err)
		}
	}
}

// Another provider version is no problem of the output folder.
func TestReplayReportsProviderVersion(t *testing.T) {
	quietLog(t)
	provider, plan, svc := replayFixture(t)
	plan.ProviderVersion = "1.2.3"
	t.Chdir(t.TempDir())
	t.Setenv("HOME", t.TempDir())
	t.Setenv("TF_DATA_DIR", ".terraform")
	plugin := filepath.Join(".terraform", "providers", "registry.terraform.io", "hashicorp", "sample", "1.3.0", runtime.GOOS+"_"+runtime.GOARCH)
	if err := errors.Join(os.MkdirAll(plugin, 0o700), os.WriteFile(filepath.Join(plugin, "terraform-provider-sample_v1.3.0"), nil, 0o600)); err != nil {
		t.Fatal(err)
	}
	o, err := replayCommand(t.Context(), t, provider, plan)
	if err == nil || !strings.Contains(err.Error(), "1.3.0 is selected") {
		t.Fatal(err)
	}
	if reasons := o.Scopes[0].Reasons; len(reasons) != 1 || reasons[0].Code != importreport.ReasonOperatorInput {
		t.Errorf("got %+v", reasons)
	}
	if _, err := os.Stat(svc); !os.IsNotExist(err) {
		t.Errorf("wrote output: %v", err)
	}
}

// An object of another program must stop a replay before the first upload.
func TestReplayChecksBucketFirst(t *testing.T) {
	quietLog(t)
	if err := terraformoutput.CheckBucketSupport(); err != nil {
		t.Skip(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		foreign := strings.Contains(r.URL.String(), "svc")
		switch {
		case r.Method == http.MethodPost:
			t.Errorf("uploaded %s before every object was checked", r.URL.Query().Get("name"))
			if foreign {
				w.WriteHeader(http.StatusPreconditionFailed)
				return
			}
			fmt.Fprint(w, `{"generation":"1","metageneration":"1"}`)
		case r.Method == http.MethodGet && foreign:
			fmt.Fprint(w, `{"generation":"7","metageneration":"1"}`)
		case r.Method == http.MethodGet:
			http.NotFound(w, r)
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	defer server.Close()
	t.Setenv("STORAGE_EMULATOR_HOST", server.URL)
	provider, plan, first, svc := twoServices(t)
	plan.Options.State, plan.Options.Bucket = "bucket", "example"
	o, err := replayCommand(t.Context(), t, provider, plan)
	if err == nil || !strings.Contains(err.Error(), "unmanaged state") || !strings.Contains(err.Error(), "/svc/default.tfstate") || o.Scopes[0].Output.State != "bucket" {
		t.Errorf("%+v, %v", o.Scopes[0].Output, err)
	}
	for _, folder := range []string{first, svc} {
		if _, err := os.Stat(folder); !os.IsNotExist(err) {
			t.Errorf("wrote to %s: %v", folder, err)
		}
	}
}
