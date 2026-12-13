package main

import (
	"go/build"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/build/internal/selection"
)

func TestEnumerateProvidersSkipsNonProviderFiles(t *testing.T) {
	cmdDir := filepath.Join(t.TempDir(), "cmd")
	mustMkdir(t, cmdDir)
	writeFile(t, filepath.Join(cmdDir, "provider_cmd_google.go"), "package cmd\n")
	writeFile(t, filepath.Join(cmdDir, "provider_cmd_aws.go"), "package cmd\n")
	writeFile(t, filepath.Join(cmdDir, "provider_cmd_aws_test.go"), "package cmd\n")
	writeFile(t, filepath.Join(cmdDir, "provider_cmd_notes.txt"), "not a Go file\n")
	mustMkdir(t, filepath.Join(cmdDir, "provider_cmd_directory.go"))
	writeFile(t, filepath.Join(cmdDir, "root.go"), "package cmd\n")

	providers, err := enumerateProviders(cmdDir)
	if err != nil {
		t.Fatalf("enumerateProviders() error = %v", err)
	}

	got := providerNames(providers)
	want := []string{"aws", "google"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("provider names = %#v, want %#v", got, want)
	}
}

func TestSelectProvidersRejectsUnknownFilter(t *testing.T) {
	providers := []providerCommand{{Name: "aws"}}

	_, err := selectProviders(providers, []string{"aws", "missing"})
	if err == nil {
		t.Fatal("selectProviders() error = nil, want missing provider error")
	}
	if !strings.Contains(err.Error(), "missing") {
		t.Fatalf("selectProviders() error = %q, want missing provider name", err)
	}
}

func TestBuildTargetArtifactNames(t *testing.T) {
	provider := providerCommand{Name: "aws"}
	outputDir := t.TempDir()

	tests := []struct {
		osName string
		arch   string
		goos   string
		name   string
	}{
		{osName: "linux", arch: "amd64", goos: "linux", name: "terraformer-aws-linux-amd64"},
		{osName: "windows", arch: "arm64", goos: "windows", name: "terraformer-aws-windows-arm64.exe"},
		{osName: "darwin", arch: "amd64", goos: "darwin", name: "terraformer-aws-darwin-amd64"},
		{osName: "mac", arch: "arm64", goos: "darwin", name: "terraformer-aws-darwin-arm64"},
	}

	for _, tt := range tests {
		t.Run(tt.osName+"/"+tt.arch, func(t *testing.T) {
			target, err := newBuildTarget(provider, tt.osName, tt.arch, outputDir)
			if err != nil {
				t.Fatalf("newBuildTarget() error = %v", err)
			}
			if target.GOOS != tt.goos {
				t.Fatalf("GOOS = %q, want %q", target.GOOS, tt.goos)
			}
			if target.BinaryName != tt.name {
				t.Fatalf("BinaryName = %q, want %q", target.BinaryName, tt.name)
			}
			if target.OutputPath != filepath.Join(outputDir, tt.name) {
				t.Fatalf("OutputPath = %q, want %q", target.OutputPath, filepath.Join(outputDir, tt.name))
			}
		})
	}
}

func providerNames(providers []providerCommand) []string {
	names := make([]string, 0, len(providers))
	for _, provider := range providers {
		names = append(names, provider.Name)
	}
	return names
}

func mustMkdir(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(path, os.ModePerm); err != nil {
		t.Fatalf("MkdirAll(%q) error = %v", path, err)
	}
}

func writeFile(t *testing.T, path string, content string) {
	t.Helper()
	mustMkdir(t, filepath.Dir(path))
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("WriteFile(%q) error = %v", path, err)
	}
}

func TestSelectedProfilesOnlyCompileRequestedCommands(t *testing.T) {
	root := filepath.Join("..", "..")
	dir := filepath.Join(root, "cmd")
	providers, err := enumerateProviders(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, provider := range providers {
		tags, _, err := selection.Profile(root, []string{provider.Name})
		if err != nil {
			t.Fatal(err)
		}
		ctx := build.Default
		ctx.BuildTags = strings.Split(tags, ",")
		for _, candidate := range providers {
			got, err := ctx.MatchFile(dir, filePrefix+candidate.Name+fileSuffix)
			if err != nil || got != (provider == candidate) {
				t.Fatalf("selection %s, command %s: selected=%t err=%v", provider.Name, candidate.Name, got, err)
			}
		}
	}
	for _, keys := range [][]string{nil, {""}, {"missing"}, {"aws", "aws"}, {"../cmd"}, {"aws", "unknown"}} {
		if _, _, err := selection.Profile(root, keys); err == nil {
			t.Errorf("accepted invalid selection %q", keys)
		}
	}
}
