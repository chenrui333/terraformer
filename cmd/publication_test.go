// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
	"github.com/chenrui333/terraformer/terraformutils/terraformoutput"
)

func replayResource(id, name, typ string) terraformutils.Resource {
	r := terraformutils.NewResource(id, name, typ, "sample", map[string]string{"id": id}, nil, nil)
	r.Item = map[string]interface{}{"name": name}
	return r
}

func replayFixture(t *testing.T) (*outputTestProvider, *ImportPlan, string) {
	t.Helper()
	out := t.TempDir()
	return &outputTestProvider{testProvider{name: "sample"}}, &ImportPlan{
		Provider:         "sample",
		Options:          ImportOptions{Resources: []string{"svc"}, PathPattern: DefaultPathPattern, PathOutput: out, State: "local", Output: "hcl"},
		ImportedResource: map[string][]terraformutils.Resource{"svc": {replayResource("1", "one", "sample_record")}},
	}, filepath.Join(out, "sample", "svc")
}

func savedFile(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func BenchmarkReplayPublication(b *testing.B) {
	// The fixture has no installed plugin. Keep lookup diagnostics out of
	// the benchmark rows consumed by benchstat.
	defer log.SetOutput(log.Writer())
	log.SetOutput(io.Discard)
	provider := &outputTestProvider{testProvider{name: "sample"}}
	dir := b.TempDir()
	rows := make([]terraformutils.Resource, 100)
	for i := range rows {
		id := strconv.Itoa(i)
		rows[i] = replayResource(id, "item_"+id, "sample_record")
	}
	plan := &ImportPlan{
		Provider:         "sample",
		Options:          ImportOptions{Resources: []string{"svc"}, PathPattern: DefaultPathPattern, PathOutput: dir, State: "local", Output: "hcl"},
		ImportedResource: map[string][]terraformutils.Resource{"svc": rows},
	}
	if err := ExportPlanFile(plan, dir, "plan.json"); err != nil {
		b.Fatal(err)
	}
	path := filepath.Join(dir, "plan.json")
	b.ReportAllocs()
	for b.Loop() {
		loaded, err := LoadPlanfile(path)
		if err != nil {
			b.Fatal(err)
		}
		if err := ImportFromPlan(provider, loaded); err != nil {
			b.Fatal(err)
		}
	}
}

func TestPlanExportPreflightLeavesNoDirectory(t *testing.T) {
	for _, filename := range []string{"../plan.json", "plan.json"} {
		_, plan, dir := replayFixture(t)
		if filename == "plan.json" {
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			plan.Options.run = &importRun{ctx: ctx}
		}
		if err := ExportPlanFile(plan, dir, filename); err == nil {
			t.Fatalf("unexpected export of %q", filename)
		}
		if _, err := os.Stat(dir); !os.IsNotExist(err) {
			t.Errorf("rejected export of %q created destination: %v", filename, err)
		}
	}
}

type planLockSwap func() error

func (swap planLockSwap) MarshalJSON() ([]byte, error) {
	return []byte(`"value"`), swap()
}

func TestPlanExportLosesReservation(t *testing.T) {
	_, plan, dir := replayFixture(t)
	path := filepath.Join(dir, "plan.json")
	if err := ExportPlanFile(plan, dir, "plan.json"); err != nil {
		t.Fatal(err)
	}
	before := savedFile(t, path)
	lock := path + ".lock"
	var held error
	plan.ImportedResource["svc"][0].Item["name"] = planLockSwap(func() error {
		if held = os.Rename(lock, lock+".moved"); held != nil {
			return held
		}
		return os.Mkdir(lock, 0o700)
	})
	if err := ExportPlanFile(plan, dir, "plan.json"); err == nil {
		t.Error("published after losing the reservation")
	}
	if !bytes.Equal(before, savedFile(t, path)) {
		t.Error("replaced the previous plan")
	}
	if held != nil && runtime.GOOS == "windows" {
		t.Skipf("nobody can take a held lock: %v", held)
	}
	if _, err := os.Stat(lock); err != nil {
		t.Errorf("lost the other writer's reservation: %v", err)
	}
}

func TestCanceledRunCannotPublish(t *testing.T) {
	provider, plan, dir := replayFixture(t)
	if err := ImportFromPlan(provider, plan); err != nil {
		t.Fatal(err)
	}
	if err := ExportPlanFile(plan, dir, "plan.json"); err != nil {
		t.Fatal(err)
	}
	before := savedFile(t, filepath.Join(dir, "terraform.tfstate"))
	saved := savedFile(t, filepath.Join(dir, "plan.json"))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	plan.Options.run = &importRun{ctx: ctx}
	plan.ImportedResource["svc"][0] = replayResource("2", "two", "sample_record")
	// A fresh in-process inventory, not the saved copy.
	plan.Version = ""
	if err := ImportFromPlan(provider, plan); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled publication: %v", err)
	}
	if err := ExportPlanFile(plan, dir, "plan.json"); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled plan export: %v", err)
	}
	if !bytes.Equal(before, savedFile(t, filepath.Join(dir, "terraform.tfstate"))) || !bytes.Equal(saved, savedFile(t, filepath.Join(dir, "plan.json"))) {
		t.Fatal("cancellation replaced output")
	}
	root := NewCmdRoot()
	root.SetArgs([]string{"import", "plan", filepath.Join(dir, "not-present.json")})
	if err := root.ExecuteContext(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled root still attempted replay: %v", err)
	}
}

func TestReplayRefusesEmptyReplacement(t *testing.T) {
	provider, plan, dir := replayFixture(t)
	if err := ImportFromPlan(provider, plan); err != nil {
		t.Fatal(err)
	}
	state := filepath.Join(dir, "terraform.tfstate")
	before := savedFile(t, state)
	plan.ImportedResource["svc"] = nil
	if err := ImportFromPlan(provider, plan); err == nil {
		t.Error("unexpectedly accepted an empty replacement")
	}
	if !bytes.Equal(before, savedFile(t, state)) {
		t.Fatal("empty replacement changed existing state")
	}
}

func TestReplayRejectsAddressCollision(t *testing.T) {
	for _, pattern := range []string{DefaultPathPattern, "{output}"} {
		provider, plan, _ := replayFixture(t)
		plan.Options.PathPattern = pattern
		plan.ImportedResource["svc"] = []terraformutils.Resource{replayResource("1", "a/b", "sample_record"), replayResource("2", "a-002F-b", "sample_record")}
		if err := ImportFromPlan(provider, plan); err == nil {
			t.Fatalf("accepted competing IDs at one address in %s", pattern)
		}
	}
}

func TestReplayRejectsArtifactCollisions(t *testing.T) {
	data := replayResource("1", "one", "sample_record")
	data.DataFiles = map[string][]byte{"../outside.json": []byte("{}")}
	for name, resources := range map[string][]terraformutils.Resource{
		"data escape": {data},
		"reserved":    {replayResource("1", "one", "sample_provider")},
		"filename":    {replayResource("1", "one", "sample_record"), replayResource("2", "two", "other_record")},
		"output key":  {replayResource("1", "c", "sample_a_tfer--b"), replayResource("2", "b_tfer--c", "sample_a")},
	} {
		t.Run(name, func(t *testing.T) {
			provider, plan, dir := replayFixture(t)
			plan.ImportedResource["svc"] = resources
			if err := ImportFromPlan(provider, plan); err == nil {
				t.Fatal("accepted colliding or unsafe artifacts")
			}
			if _, err := os.Stat(filepath.Join(dir, "provider.tf")); !os.IsNotExist(err) {
				t.Errorf("published despite conflict: %v", err)
			}
		})
	}
}

func TestReplaySplitSelection(t *testing.T) {
	provider, plan, dir := replayFixture(t)
	plan.Options.Resources = []string{"svc", "other"}
	plan.ImportedResource["other"] = []terraformutils.Resource{replayResource("2", "two", "sample_other")}
	if err := ImportFromPlan(provider, plan); err != nil {
		t.Fatal(err)
	}
	plan.Options.Resources = []string{"other", "svc"}
	if err := ImportFromPlan(provider, plan); err != nil {
		t.Fatalf("equivalent scope was rejected: %v", err)
	}
	path := filepath.Join(dir, "terraform.tfstate")
	before := savedFile(t, path)
	delete(plan.ImportedResource, "other")
	plan.Options.Resources = []string{"svc"}
	plan.ImportedResource["svc"][0] = replayResource("3", "three", "sample_record")
	if err := ImportFromPlan(provider, plan); err == nil || !bytes.Equal(before, savedFile(t, path)) {
		t.Fatal("partial selection replaced split state")
	}
}

func TestPlanOwnershipAndReservation(t *testing.T) {
	_, plan, dir := replayFixture(t)
	plan.Options.State = "bucket"
	plan.Options.Bucket = "gs://example"
	if unsupported := terraformoutput.CheckBucketSupport(); unsupported != nil {
		if err := ExportPlanFile(plan, dir, "plan.json"); !errors.Is(err, unsupported) {
			t.Fatalf("bucket plan export: %v", err)
		}
		if _, err := os.Stat(dir); !os.IsNotExist(err) {
			t.Fatalf("created output before rejecting bucket plan: %v", err)
		}
		plan.Options.State, plan.Options.Bucket = "local", ""
	}
	if err := ExportPlanFile(plan, dir, "plan.json"); err != nil {
		t.Fatal(err)
	}
	if plan.Options.State == "bucket" {
		plan.Options.Bucket = "example"
		if err := ExportPlanFile(plan, dir, "plan.json"); err != nil {
			t.Fatalf("bucket spelling changed ownership: %v", err)
		}
		plan.Options.Bucket = "different"
		if err := ExportPlanFile(plan, dir, "plan.json"); err == nil {
			t.Fatal("different bucket replaced the plan")
		}
		plan.Options.Bucket = "example"
	}
	path := filepath.Join(dir, "plan.json")
	before := savedFile(t, path)
	if err := os.Mkdir(path+".lock", 0o700); err != nil {
		t.Fatal(err)
	}
	plan.ImportedResource["svc"][0] = replayResource("3", "three", "sample_record")
	if err := ExportPlanFile(plan, dir, "plan.json"); err == nil || !bytes.Equal(before, savedFile(t, path)) {
		t.Fatal("contending export replaced the reserved plan")
	}
	assertMode(t, path+".lock", 0o700)
}

func TestReplayMergedScopeAndDuplicates(t *testing.T) {
	provider, plan, _ := replayFixture(t)
	plan.Options.PathPattern = "{output}"
	plan.Options.Compact = true
	plan.Options.Resources = []string{"svc", "other"}
	plan.ImportedResource["other"] = []terraformutils.Resource{replayResource("2", "two", "sample_other")}
	plan.ImportedResource["svc"] = append(plan.ImportedResource["svc"], plan.ImportedResource["svc"][0])
	if err := ImportFromPlan(provider, plan); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(plan.Options.PathOutput, "terraform.tfstate")
	before := savedFile(t, path)
	var state terraformutils.TfStateV4
	if err := json.Unmarshal(before, &state); err != nil || len(state.Resources) != 2 || len(state.Outputs) != 2 {
		t.Fatalf("expected one state entry and output per unique address: %v", err)
	}
	plan.ImportedResource["other"] = nil
	if err := ImportFromPlan(provider, plan); err == nil {
		t.Fatal("accepted a merged replacement with an empty service")
	}
	delete(plan.ImportedResource, "other")
	if err := ImportFromPlan(provider, plan); err == nil {
		t.Fatal("accepted missing selected service")
	}
	plan.Options.Resources = []string{"svc"}
	if err := ImportFromPlan(provider, plan); err == nil {
		t.Fatal("accepted a smaller scope at the same destination")
	}
	if !bytes.Equal(before, savedFile(t, path)) {
		t.Fatal("incomplete merged replacement changed state")
	}
}

func TestReplayRetiresOnlyOwnedFiles(t *testing.T) {
	provider, plan, dir := replayFixture(t)
	plan.ImportedResource["svc"][0].DataFiles = map[string][]byte{"record.json": []byte("{}")}
	if err := ImportFromPlan(provider, plan); err != nil {
		t.Fatal(err)
	}
	user := filepath.Join(dir, "user.tf")
	if err := os.WriteFile(user, []byte("locals {}"), 0o600); err != nil {
		t.Fatal(err)
	}
	plan.Options.Output = "json"
	plan.ImportedResource["svc"] = []terraformutils.Resource{replayResource("2", "two", "sample_other")}
	if err := ImportFromPlan(provider, plan); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"record.tf", "provider.tf", "outputs.tf", "data/record.json"} {
		if _, err := os.Stat(filepath.Join(dir, name)); !os.IsNotExist(err) {
			t.Errorf("obsolete generated %s survived: %v", name, err)
		}
	}
	if string(savedFile(t, user)) != "locals {}" {
		t.Error("unowned file changed")
	}
	if !json.Valid(savedFile(t, filepath.Join(dir, "other.tf.json"))) {
		t.Fatal("missing replacement configuration")
	}
}

type overlappingServicesProvider struct{ outputTestProvider }

func (*overlappingServicesProvider) PostProcessImportResources(resources map[string][]terraformutils.Resource) map[string][]terraformutils.Resource {
	delete(resources, "configmapdata")
	return resources
}

func TestPublicationDistinguishesRemovedAndMissingServices(t *testing.T) {
	for _, export := range []bool{false, true} {
		provider, plan, _ := replayFixture(t)
		p := &overlappingServicesProvider{*provider}
		options := plan.Options
		options.Plan = export
		options.Resources = []string{"configmaps", "configmapdata"}
		mapping := terraformutils.NewProvidersMapping(p)
		mapping.AddService("configmaps", &terraformutils.Service{
			Resources: []terraformutils.Resource{replayResource("1", "one", "sample_config_map")},
		})
		if err := importFromPlan(mapping, options, nil, importreport.New(), 0); err == nil {
			t.Fatal("missing discovery result treated as post-processing")
		}
		mapping.AddService("configmapdata", &terraformutils.Service{
			Resources: []terraformutils.Resource{replayResource("1", "one", "sample_config_map_data")},
		})
		if err := importFromPlan(mapping, options, nil, importreport.New(), 0); err != nil {
			t.Fatalf("post-processed selection: %v", err)
		}
		out := filepath.Join(options.PathOutput, p.GetName())
		if export {
			saved, err := LoadPlanfile(filepath.Join(out, "terraformer", "plan.json"))
			if err != nil {
				t.Fatal(err)
			}
			if err := ImportFromPlan(p, saved); err != nil {
				t.Fatalf("post-processed plan replay: %v", err)
			}
		}
		assertMode(t, filepath.Join(out, "configmaps", "terraform.tfstate"), 0o600)
		if _, err := os.Stat(filepath.Join(out, "configmapdata")); !os.IsNotExist(err) {
			t.Fatalf("wrote duplicate service: %v", err)
		}
	}
}

func TestIncompleteImportDoesNotPublish(t *testing.T) {
	for _, status := range []importreport.Status{importreport.StatusFailed, importreport.StatusPanic, importreport.StatusSkipped} {
		provider, plan, dir := replayFixture(t)
		mapping := terraformutils.NewProvidersMapping(provider)
		mapping.AddService("svc", &terraformutils.Service{})
		report := importreport.New()
		report.Add(importreport.ResourceEvent{Service: "svc", Status: status, Category: importreport.CategoryAuth})
		if err := importFromPlan(mapping, plan.Options, nil, report, 0); err == nil {
			t.Errorf("published despite %s", status)
		}
		if _, err := os.Stat(filepath.Join(dir, "terraform.tfstate")); !os.IsNotExist(err) {
			t.Errorf("state created despite %s: %v", status, err)
		}
	}
}

func TestIncompletePartialConversionPreservesOutputAndPlan(t *testing.T) {
	for _, export := range []bool{false, true} {
		provider, plan, dir := replayFixture(t)
		options := plan.Options
		options.Plan = export
		path := filepath.Join(dir, "terraform.tfstate")
		if export {
			dir = Path(options.PathPattern, provider.GetName(), "terraformer", options.PathOutput)
			if err := ExportPlanFile(plan, dir, "plan.json"); err != nil {
				t.Fatal(err)
			}
			path = filepath.Join(dir, "plan.json")
		} else if err := ImportFromPlan(provider, plan); err != nil {
			t.Fatal(err)
		}
		before := savedFile(t, path)
		mapping := terraformutils.NewProvidersMapping(provider)
		mapping.AddService("svc", &terraformutils.Service{
			Resources: []terraformutils.Resource{replayResource("2", "two", "sample_record")},
		})
		report := importreport.New()
		report.Add(importreport.ResourceEvent{Service: "svc", ResourceID: "sample_record.one", Status: importreport.StatusFailed, Category: importreport.CategoryConvert})
		if err := importFromPlan(mapping, options, nil, report, 0); err == nil {
			t.Fatal("published a subset of a partially converted service")
		}
		if !bytes.Equal(before, savedFile(t, path)) || report.Summary().ResourcesImport != 0 {
			t.Fatal("conversion failure changed prior output or counted uncommitted resources")
		}
	}
}

func TestReplayLeavesUnmanagedStateIntact(t *testing.T) {
	provider, plan, dir := replayFixture(t)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	state := filepath.Join(dir, "terraform.tfstate")
	if err := os.WriteFile(state, []byte("legacy"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := ImportFromPlan(provider, plan); err == nil {
		t.Fatal("adopted untracked state")
	}
	if got := savedFile(t, state); string(got) != "legacy" {
		t.Fatal("overwrote untracked state")
	}
	if _, err := os.Stat(filepath.Join(dir, "provider.tf")); !os.IsNotExist(err) {
		t.Errorf("published configuration without state: %v", err)
	}
}

func TestIncompleteEventWindowDoesNotPoisonNextImport(t *testing.T) {
	provider, plan, dir := replayFixture(t)
	mapping := terraformutils.NewProvidersMapping(provider)
	mapping.AddService("svc", &terraformutils.Service{})
	report := importreport.New()
	report.Add(importreport.ResourceEvent{Service: "svc", Status: importreport.StatusFailed})
	start := report.EventCount()
	report.Add(importreport.ResourceEvent{Service: "svc", Status: importreport.StatusEmpty})
	if err := importFromPlan(mapping, plan.Options, nil, report, start); err != nil {
		t.Fatal(err)
	}
	assertMode(t, filepath.Join(dir, "terraform.tfstate"), 0o600)
}

func TestAtomicPlanRefusesEmptyReplacement(t *testing.T) {
	_, plan, dir := replayFixture(t)
	if err := ExportPlanFile(plan, dir, "plan.json"); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "plan.json")
	before := savedFile(t, path)
	plan.ImportedResource["svc"] = nil
	if err := ExportPlanFile(plan, dir, "plan.json"); err == nil {
		t.Fatal("accepted empty plan over prior resources")
	}
	if !bytes.Equal(before, savedFile(t, path)) {
		t.Fatal("empty plan replaced previous file")
	}
}

func TestPlanEncodingErrorPreservesPreviousFile(t *testing.T) {
	_, plan, dir := replayFixture(t)
	if err := ExportPlanFile(plan, dir, "plan.json"); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "plan.json")
	before := savedFile(t, path)
	plan.ImportedResource["svc"][0].Item["bad"] = make(chan int)
	if err := ExportPlanFile(plan, dir, "plan.json"); err == nil {
		t.Fatal("expected encoding failure")
	}
	if !bytes.Equal(before, savedFile(t, path)) {
		t.Fatal("encoding failure destroyed the previous plan")
	}
}
