// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
)

func TestScopePaths(t *testing.T) {
	options := ImportOptions{PathOutput: t.TempDir()}
	path := func(target string) string { return "{output}/{provider}/" + target + "/{service}" }
	if _, err := scopePaths(options, "gitlab", []string{"org/subgroup"}, path); err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{"", ".", "../outside", `a\b`, "{service}", "a/./b", "x:y"} {
		if _, err := scopePaths(options, "gitlab", []string{"first", target}, path); err == nil {
			t.Errorf("accepted unsafe target %q", target)
		}
	}
	if _, err := scopePaths(options, "panos", []string{"one", "two"}, func(string) string { return "{output}" }); err == nil || !strings.Contains(err.Error(), "share an output path") {
		t.Fatalf("collapsed scope: %v", err)
	}
}

func TestCrossOwnerReplacement(t *testing.T) {
	provider, plan, _ := replayFixture(t)
	provider.name = "github"
	plan.Provider = "github"
	plan.ImportedResource["svc"][0].Provider = "github"
	plan.Args = []string{"first", "", "https://github.example/"}
	dir := filepath.Join(plan.Options.PathOutput, "github", "svc")
	if err := ImportFromPlan(provider, plan); err != nil {
		t.Fatal(err)
	}
	state := filepath.Join(dir, "terraform.tfstate")
	before := savedFile(t, state)
	plan.Args[0] = "second"
	plan.ImportedResource["svc"][0].InstanceState.ID = "second-id"
	if err := ImportFromPlan(provider, plan); err == nil || !strings.Contains(err.Error(), "different import scope") {
		t.Fatalf("different owner replaced existing module: %v", err)
	}
	if !bytes.Equal(before, savedFile(t, state)) {
		t.Fatal("different owner changed state")
	}
}
