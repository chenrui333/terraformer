// SPDX-License-Identifier: Apache-2.0

package terraformoutput

import (
	"os"
	"path/filepath"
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
