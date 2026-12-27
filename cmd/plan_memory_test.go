// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

func TestReplayReleasesStagedResources(t *testing.T) {
	for _, pattern := range []string{DefaultPathPattern, "{output}/{provider}/"} {
		publish := func(disposable bool) (*ImportPlan, []importreport.ResourceEvent, string) {
			provider, plan, _ := replayFixture(t)
			plan.Options.PathPattern = pattern
			plan.Options.Resources = []string{"svc", "other"}
			plan.ImportedResource["other"] = []terraformutils.Resource{replayResource("2", "two", "sample_record"), replayResource("3", "three", "sample_zone")}
			plan.ImportedResource["svc"][0].InstanceState.SetTypedAttributes([]byte(`{"id":"1"}`))
			plan.disposable = disposable
			if err := publishPlan(provider, plan); err != nil {
				t.Fatal(err)
			}
			report := importreport.New()
			plan.Options.run = &importRun{path: "report.json"}
			plan.recordPublished(report)
			slices.SortFunc(report.Events, func(a, b importreport.ResourceEvent) int { return strings.Compare(a.ResourceID, b.ResourceID) })
			return plan, report.Events, filepath.Join(plan.Options.PathOutput, "sample")
		}
		kept, wantEvents, want := publish(false)
		released, events, got := publish(true)
		if !reflect.DeepEqual(events, wantEvents) || len(events) != 3 {
			t.Errorf("%s: reported %v, want %v", pattern, events, wantEvents)
		}
		assertSameFiles(t, want, got)
		for service, rows := range released.ImportedResource {
			for i, r := range rows {
				if r.Item != nil || r.InstanceState != nil || r.Outputs != nil {
					t.Errorf("%s: kept %+v after publication", pattern, r)
				}
				// Go callers can publish or export the same plan again.
				if k := kept.ImportedResource[service][i]; k.Item == nil || k.InstanceState == nil || k.InstanceState.Attributes == nil {
					t.Errorf("%s: changed the resources of a caller: %+v", pattern, k)
				}
			}
		}
	}
}

func assertSameFiles(t *testing.T, want, got string) {
	t.Helper()
	list := func(root string) map[string]string {
		files := map[string]string{}
		for _, pattern := range []string{"*", "*/*", ".*", "*/.*"} {
			paths, err := filepath.Glob(filepath.Join(root, pattern))
			if err != nil {
				t.Fatal(err)
			}
			for _, path := range paths {
				if name := strings.TrimPrefix(path, root); strings.Contains(filepath.Base(path), ".tf") {
					files[name] = string(savedFile(t, path))
				}
			}
		}
		return files
	}
	if w, g := list(want), list(got); len(w) < 4 || !reflect.DeepEqual(w, g) {
		t.Errorf("released resources changed the output: got %v, want %v", g, w)
	}
}
