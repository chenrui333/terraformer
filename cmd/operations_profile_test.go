//go:build tfm_select && tfm_local

// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	terraformerVersion "github.com/chenrui333/terraformer/version"
)

// build/check-profiles.sh supplies the independent expected set and uses the
// tags embedded in the executable, including any unintended registrations.
func TestOperationsProfile(t *testing.T) {
	providers := os.Getenv("TERRAFORMER_TEST_PROVIDERS")
	if providers == "" {
		t.Skip("run build/check-profiles.sh for the named profiles")
	}
	want := strings.Split(providers, ",")
	if got := slices.Sorted(maps.Keys(providerGenerators())); !slices.Equal(got, want) {
		t.Errorf("plan replay providers = %v, want %v", got, want)
	}
	root := NewCmdRoot()
	for _, verb := range []string{"import", "plan"} {
		cmd, _, err := root.Find([]string{verb})
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, sub := range cmd.Commands() {
			if verb == "import" && (sub.Name() == "plan" || sub.Name() == "no-sort") {
				continue
			}
			got = append(got, sub.Name())
		}
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Errorf("%s commands = %v, want %v", verb, got, want)
		}
	}
}

func TestLocalOnlyRejectsBucketBeforeReport(t *testing.T) {
	_, plan, _ := replayFixture(t)
	plan.Version = terraformerVersion.Version
	plan.Options.State, plan.Options.Bucket = "bucket", "demo"
	data, err := json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "plan.json")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	commands := [][]string{{"import", "plan", path}, {"recover", plan.Options.PathOutput, "--bucket=demo"}}
	if _, ok := providerGenerators()["github"]; ok {
		commands = append(commands,
			[]string{"import", "github", "--resources=repositories", "--state=bucket"},
			[]string{"plan", "github", "--state=bucket", "--bucket=demo"},
			[]string{"plan", "github", "--bucket=demo"})
	}
	for _, args := range commands {
		t.Run(strings.Join(args[:2], "-"), func(t *testing.T) {
			run := &importRun{}
			root := newCmdRoot(run)
			root.SetArgs(append(args, "--report="+filepath.Join(plan.Options.PathOutput, "report.json")))
			if err := root.Execute(); err == nil || !strings.Contains(err.Error(), "without tfm_local") {
				t.Fatalf("wanted local-only guidance, got %v", err)
			}
			if err := run.finish(); err != nil {
				t.Fatal(err)
			}
			if files, err := os.ReadDir(plan.Options.PathOutput); err != nil || len(files) != 0 {
				t.Fatalf("unexpected output %v: %v", files, err)
			}
		})
	}
}
