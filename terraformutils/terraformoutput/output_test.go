// SPDX-License-Identifier: Apache-2.0

package terraformoutput

import (
	"encoding/json"
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/zclconf/go-cty/cty"
)

func TestGetFileExtension(t *testing.T) {
	tests := []struct {
		name   string
		format string
		want   string
	}{
		{"json format", "json", "tf.json"},
		{"hcl format", "hcl", "tf"},
		{"empty format", "", "tf"},
		{"unknown format", "yaml", "tf"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := GetFileExtension(tc.format); got != tc.want {
				t.Errorf("GetFileExtension(%q) = %q, want %q", tc.format, got, tc.want)
			}
		})
	}
}

func TestBucketPrefix(t *testing.T) {
	tests := []struct {
		name string
		path string
		want string
	}{
		{"with trailing slash", "generated/aws/vpc/", "generated/aws/vpc"},
		{"without trailing slash", "generated/aws/vpc", "generated/aws/vpc"},
		{"single slash", "/", ""},
		{"empty", "", ""},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			b := BucketState{}
			if got := b.BucketPrefix(tc.path); got != tc.want {
				t.Errorf("BucketPrefix(%q) = %q, want %q", tc.path, got, tc.want)
			}
		})
	}
}

func TestBucketBackendLabel(t *testing.T) {
	bucket := BucketState{Name: "gs://my-bucket"}
	body, err := terraformutils.Print(bucket.BucketGetTfData("generated/network/"), nil, "hcl", true)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), `backend "gcs" {`) {
		t.Fatalf("missing GCS backend label:\n%s", body)
	}
}

func TestBucketGetTfData(t *testing.T) {
	tests := []struct {
		name       string
		bucketName string
		path       string
		wantBucket string
		wantPrefix string
	}{
		{"with gs prefix", "gs://my-bucket", "generated/aws/vpc/", "my-bucket", "generated/aws/vpc"},
		{"without gs prefix", "my-bucket", "state/", "my-bucket", "state"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			b := BucketState{Name: tc.bucketName}
			data := b.BucketGetTfData(tc.path)

			dataMap, ok := data.(map[string]interface{})
			if !ok {
				t.Fatalf("result is not map[string]interface{}, got %T", data)
			}
			terraform, ok := dataMap["terraform"].(map[string]interface{})
			if !ok {
				t.Fatal("missing terraform key")
			}
			backends, ok := terraform["backend"].(map[string]interface{})
			if !ok || len(backends) != 1 {
				t.Fatal("missing or invalid backend key")
			}
			gcs, ok := backends["gcs"].(map[string]interface{})
			if !ok {
				t.Fatal("missing gcs key")
			}
			if gcs["bucket"] != tc.wantBucket {
				t.Errorf("bucket = %v, want %q", gcs["bucket"], tc.wantBucket)
			}
			if gcs["prefix"] != tc.wantPrefix {
				t.Errorf("prefix = %v, want %q", gcs["prefix"], tc.wantPrefix)
			}
		})
	}
}

func TestPrintFileWritesData(t *testing.T) {
	path := filepath.Join(t.TempDir(), "provider.tf")
	want := []byte("terraform {}")

	if err := PrintFile(path, want); err != nil {
		t.Fatalf("PrintFile() error = %v", err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile() error = %v", err)
	}
	if string(got) != string(want) {
		t.Fatalf("PrintFile() wrote %q, want %q", got, want)
	}
}

func TestPrintFileReturnsWriteError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing", "provider.tf")
	if err := PrintFile(path, []byte("terraform {}")); err == nil {
		t.Fatal("PrintFile() error = nil, want write error")
	}
}

func TestOutputHclFilesResolvesConnectionTargets(t *testing.T) {
	path := t.TempDir()
	resource := terraformutils.NewResource("internal", "parent", "example_parent", "example",
		map[string]string{"id": "short", "self_link": "full", "name": "network"}, nil, nil)
	resource.Item = map[string]interface{}{}
	resources := []terraformutils.Resource{resource}
	provider := &testProvider{name: "example", connections: map[string]map[string][]string{
		"child": {"parents": {"parent_id", "id", "parent_name", "name"}},
	}}
	if err := OutputHclFiles(resources, provider, path, "parents", true, "hcl", true); err != nil {
		t.Fatal(err)
	}
	got := terraformutils.NewTfState(resources).Outputs
	if len(got) != 2 || got["example_parent_tfer--parent_self_link"].Value != "full" || got["example_parent_tfer--parent_name"].Value != "network" {
		t.Fatalf("state outputs do not match resolved self_link and name: %+v", got)
	}
	data, err := os.ReadFile(filepath.Join(path, "outputs.tf"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "${example_parent.tfer--parent.name}") {
		t.Fatalf("missing name reference in outputs.tf:\n%s", data)
	}
}

func TestOutputHclFilesSkipsManifestIDOutput(t *testing.T) {
	path := t.TempDir()
	resource := terraformutils.NewSimpleResource(
		"apiVersion=example.com/v1,kind=Widget,name=sample",
		"example.com/v1/Widget/sample",
		"kubernetes_manifest",
		"kubernetes",
		nil,
	)
	resource.Item = map[string]interface{}{
		"manifest": map[string]interface{}{
			"apiVersion": "example.com/v1",
			"kind":       "Widget",
		},
	}

	if err := OutputHclFiles([]terraformutils.Resource{resource}, &testProvider{name: "kubernetes"}, path, "example.com/v1/widgets", false, "hcl", true); err != nil {
		t.Fatalf("OutputHclFiles() error = %v", err)
	}

	outputsPath := filepath.Join(path, "outputs.tf")
	if _, err := os.Stat(outputsPath); !os.IsNotExist(err) {
		t.Fatalf("outputs.tf exists for manifest resource, stat err = %v", err)
	}
}

func TestOutputHclFilesKeepsNativeIDOutput(t *testing.T) {
	path := t.TempDir()
	resource := terraformutils.NewResource(
		"svc-123",
		"sample",
		"kubernetes_service_v1",
		"kubernetes",
		map[string]string{"id": "svc-123"},
		nil,
		nil,
	)
	resource.Item = map[string]interface{}{"metadata": map[string]interface{}{"name": "sample"}}

	if err := OutputHclFiles([]terraformutils.Resource{resource}, &testProvider{name: "kubernetes"}, path, "services", false, "hcl", true); err != nil {
		t.Fatalf("OutputHclFiles() error = %v", err)
	}

	data, err := os.ReadFile(filepath.Join(path, "outputs.tf"))
	if err != nil {
		t.Fatalf("ReadFile(outputs.tf) error = %v", err)
	}
	if !strings.Contains(string(data), "kubernetes_service_v1."+resource.ResourceName+".id") {
		t.Fatalf("outputs.tf missing native id reference:\n%s", data)
	}
}

type testProvider struct {
	terraformutils.Provider
	name        string
	connections map[string]map[string][]string
}

func (p testProvider) GetName() string { return p.name }

func (p testProvider) InitService(_ string, _ bool) error { return nil }

func (p testProvider) GetConfig() cty.Value { return cty.EmptyObjectVal }

func (p testProvider) GetBasicConfig() cty.Value { return cty.EmptyObjectVal }

func (p testProvider) GetProviderData(_ ...string) map[string]interface{} {
	return map[string]interface{}{}
}

func (p testProvider) GetResourceConnections() map[string]map[string][]string {
	return p.connections
}

func TestOutputHclFilesSortsAndReferencesOutputs(t *testing.T) {
	row := func(typ, name string) terraformutils.Resource {
		return terraformutils.Resource{
			ResourceName: name, Provider: "example", Item: map[string]any{},
			InstanceInfo:  &tfcompat.InstanceInfo{Type: typ},
			InstanceState: &tfcompat.InstanceState{ID: name, Attributes: map[string]string{"id": name}},
		}
	}
	provider := &testProvider{name: "example"}
	want := map[string]string{
		"hcl": "output \"example_a_x_id\" {\n  value = \"${example_a.x.id}\"\n}\n" +
			"output \"example_a_é_id\" {\n  value = \"${example_a.é.id}\"\n}\n" +
			"output \"example_b_x_id\" {\n  value = \"${example_b.x.id}\"\n}\n",
		"json": `{
  "output": {
    "example_a_x_id": {
      "value": "${example_a.x.id}"
    },
    "example_a_é_id": {
      "value": "${example_a.é.id}"
    },
    "example_b_x_id": {
      "value": "${example_b.x.id}"
    }
  }
}`,
	}
	for format, content := range want {
		path := t.TempDir()
		rows := []terraformutils.Resource{row("example_b", "x"), row("example_a", "é"), row("example_a", "x")}
		if err := OutputHclFiles(rows, provider, path, "svc", false, format, true); err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(filepath.Join(path, "outputs."+GetFileExtension(format)))
		if err != nil || string(got) != content {
			t.Errorf("unexpected %s outputs: %v\n%s", format, err, got)
		}
		// Two addresses can flatten to the same output name.
		rows = []terraformutils.Resource{row("example_a", "b_c"), row("example_a_b", "c")}
		path = t.TempDir()
		if err := OutputHclFiles(rows, provider, path, "svc", false, format, true); err == nil || !strings.Contains(err.Error(), "conflicting output key") {
			t.Errorf("accepted colliding %s outputs: %v", format, err)
		}
	}
}

func TestValidIdentifierMatchesHCL(t *testing.T) {
	names := []string{"", "tfer--item", "é", "a\n", "a b", "a.b", "\xff", "a\xff"}
	for c := range 128 {
		names = append(names, string(rune(c)), "a"+string(rune(c)))
	}
	for _, name := range names {
		if got, want := validIdentifier(name), hclsyntax.ValidIdentifier(name); got != want {
			t.Errorf("validIdentifier(%q) = %t, HCL reports %t", name, got, want)
		}
	}
}

func TestUnsortedOutputsKeepInputOrder(t *testing.T) {
	row := func(name string) terraformutils.Resource {
		r := terraformutils.NewSimpleResource(name, name, "example_item", "example", nil)
		r.InstanceState.Attributes = map[string]string{"id": name, "b": "x", "a": "x"}
		r.Item = map[string]any{}
		return r
	}
	provider := &testProvider{name: "example", connections: map[string]map[string][]string{"child": {"svc": {"p", "b", "q", "a"}}}}
	for _, sorted := range []bool{false, true} {
		path := t.TempDir()
		if err := OutputHclFiles([]terraformutils.Resource{row("z"), row("a")}, provider, path, "svc", false, "hcl", sorted); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(filepath.Join(path, "outputs.tf"))
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for line := range strings.Lines(string(data)) {
			if name, ok := strings.CutPrefix(line, `output "example_item_tfer--`); ok {
				got = append(got, strings.TrimSuffix(name, "\" {\n"))
			}
		}
		// Names of a single resource have no input order.
		want := []string{"z_a", "z_b", "z_id", "a_a", "a_b", "a_id"}
		if sorted {
			want = []string{"a_a", "a_b", "a_id", "z_a", "z_b", "z_id"}
		}
		if !slices.Equal(got, want) {
			t.Errorf("sorted=%t: got outputs %q, want %q", sorted, got, want)
		}
	}
}

type panickingValue struct{}

func (panickingValue) MarshalJSON() ([]byte, error) { panic("late rendering panic") }

func lateFailure(value any) []terraformutils.Resource {
	first := terraformutils.NewSimpleResource("a", "a", "test_item", "test", nil)
	first.Item = map[string]any{"text": strings.Repeat("x", 40<<10)} // Flushed before the next block fails.
	last := terraformutils.NewSimpleResource("b", "b", "test_item", "test", nil)
	last.Item = map[string]any{"value": value}
	return []terraformutils.Resource{first, last}
}

func TestOutputHclFilesRemovesIncompleteFile(t *testing.T) {
	provider := &testProvider{name: "test"}
	dir := t.TempDir()
	err := OutputHclFiles(lateFailure(math.NaN()), provider, dir, "items", true, "hcl", true)
	if _, ok := errors.AsType[*json.UnsupportedValueError](err); !ok {
		t.Errorf("lost the rendering error: %v", err)
	}
	assertAbsent(t, dir, "resources.tf")

	dir = t.TempDir()
	func() {
		defer func() {
			if recover() == nil {
				t.Error("rendering panic was swallowed")
			}
		}()
		_ = OutputHclFiles(lateFailure(panickingValue{}), provider, dir, "items", true, "hcl", true)
	}()
	assertAbsent(t, dir, "resources.tf")
}

func TestStagedFileFailures(t *testing.T) {
	for _, sync := range []bool{false, true} { // Close fails alone, or after Sync.
		path := filepath.Join(t.TempDir(), "item.tf")
		err := createFile(path, func(dst io.Writer) error {
			_, err := io.WriteString(dst, "partial")
			return errors.Join(err, dst.(*os.File).Close())
		}, sync)
		if !errors.Is(err, os.ErrClosed) {
			t.Errorf("sync=%t: lost failure to finish the file: %v", sync, err)
		}
		assertAbsent(t, filepath.Dir(path), "item.tf")
	}
	if runtime.GOOS == "windows" {
		return // An open file cannot be replaced.
	}
	path := filepath.Join(t.TempDir(), "item.tf")
	if err := createFile(path, func(io.Writer) error {
		return errors.Join(os.Remove(path), os.WriteFile(path, []byte("other"), 0o600), io.ErrClosedPipe)
	}, false); !errors.Is(err, io.ErrClosedPipe) {
		t.Errorf("lost rendering failure: %v", err)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "other" {
		t.Errorf("removed a file that another writer created: %v", err)
	}
}

func TestPublicationLateRenderingFailure(t *testing.T) {
	dir := t.TempDir()
	provider := &testProvider{name: "test"}
	publish := func(value any) error {
		rows := lateFailure(value)
		return Publish(t.Context(), []Generation{{Path: dir, Owner: "scope", Counts: map[string]int{"items": 2},
			RenderResources: func(stage string) ([]terraformutils.Resource, error) {
				return rows, StageHclFiles(rows, provider, stage, "items", true, "hcl", true, "")
			}}}, nil)
	}
	if err := publish("valid"); err != nil {
		t.Fatal(err)
	}
	check := captureFiles(t, dir, "resources.tf", "provider.tf", stateName, manifestName)
	if err := publish(math.NaN()); err == nil {
		t.Fatal("published a configuration that failed to render")
	}
	check()
	assertAbsent(t, dir, journal)
	if err := publish("changed"); err != nil {
		t.Errorf("failed rendering blocked the next publication: %v", err)
	}
}
