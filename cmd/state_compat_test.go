//go:build !tfm_select

// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"encoding/json"
	"io"
	"log"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chenrui333/terraformer/internal/statecompat"
	"github.com/chenrui333/terraformer/providers/panos"
	"github.com/chenrui333/terraformer/terraformutils"
)

// TestStateCompatibility checks one installed provider with synthetic settings.
// tests/providers/qualify.py runs it for every pin, without a network.
func TestStateCompatibility(t *testing.T) {
	path := os.Getenv("TERRAFORMER_STATE_PLUGIN")
	if path == "" {
		t.Skip("run tests/providers/qualify.py with --state")
	}
	name := os.Getenv("TERRAFORMER_STATE_PROVIDER")
	load := func(variable string, target any) {
		data, err := os.ReadFile(filepath.Clean(os.Getenv(variable))) //nolint:gosec // qualify.py sets this path
		if err == nil {
			err = json.Unmarshal(data, target)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	var kinds []string
	var found discovery
	load("TERRAFORMER_STATE_TYPES", &kinds)
	load("TERRAFORMER_STATE_DISCOVERY", &found)
	seeded := make(map[string]bool)
	for _, kind := range found.Seeded {
		seeded[kind] = true
	}
	log.SetOutput(io.Discard) // Hooks name each resource that they skip.
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	newProvider := providerGenerators()[strings.TrimSuffix(name, "-beta")]
	if newProvider == nil {
		t.Fatalf("provider %q is not registered", name)
	}
	if name == "panos" && strings.Contains(filepath.Base(path), "_v2.") {
		newProvider = func() terraformutils.ProviderGenerator { return &panos.PanosProvider{V2: true} }
	}
	services := func() (services map[string]terraformutils.ServiceGenerator) {
		defer func() { _ = recover() }() // Some list their services from an API.
		return newProvider().GetSupportedService()
	}
	guide, err := os.ReadFile(filepath.Join(os.Getenv("TERRAFORMER_STATE_DOCS"), providerGuide(name)+".md")) //nolint:gosec // qualify.py sets this path
	if err != nil {
		t.Fatal(err)
	}
	owners := documentedServices(name, string(guide), slices.Collect(maps.Keys(services())))
	settings := os.Getenv("TERRAFORMER_STATE_SETTINGS")
	var connection string // why the provider does not take the settings
	results := make([]statecompat.Result, len(kinds))
	jobs := make(chan int)
	var wg sync.WaitGroup
	for range min(runtime.NumCPU(), len(kinds)) {
		plugin, err := statecompat.Start(path, os.Getenv("TERRAFORMER_STATE_VERSION"))
		if err != nil {
			t.Fatal(err)
		}
		defer plugin.Close()
		if connection == "" {
			if connection, err = plugin.Configure([]byte(settings)); err != nil {
				t.Fatal(err)
			}
			if connection != "" {
				t.Logf("%s: not configured: %s", name, connection)
			}
		}
		checker := &statecompat.Checker{Plugin: plugin, Provider: strings.TrimSuffix(name, "-beta"), Services: services, Owners: owners, AllowEmpty: found.Empty, Seeded: seeded}
		wg.Go(func() {
			for i := range jobs {
				start := time.Now()
				results[i] = checker.Check(kinds[i])
				if spent := time.Since(start); spent > 20*time.Second {
					t.Logf("%s took %s", kinds[i], spent.Round(time.Second))
				}
			}
		})
	}
	for i := range kinds {
		jobs <- i
	}
	close(jobs)
	wg.Wait()
	counts := map[string]int{}
	for _, result := range results {
		if len(result.Findings) != 0 {
			counts["with findings"]++
		}
		if len(result.Untested) != 0 {
			counts["partly tested"]++
		}
		for stage, reason := range result.Stages {
			counts["not "+stage+": "+reason]++
		}
	}
	t.Logf("%s: %d types", name, len(results))
	for _, status := range slices.Sorted(maps.Keys(counts)) {
		t.Logf("%s: %d %s", name, counts[status], status)
	}
	report, err := json.MarshalIndent(map[string]any{"connection": connection, "types": results}, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(os.Getenv("TERRAFORMER_STATE_REPORT"), report, 0o600); err != nil { //nolint:gosec // qualify.py sets this path
		t.Fatal(err)
	}
}

var guideEntry = regexp.MustCompile("^(?:[*-] +|\\| *)\\[?`([^`]+)`")

// documentedServices finds the services that import each type. Guides list the
// types below or next to their service, or name the service after its only type.
func documentedServices(provider, guide string, services []string) map[string][]string {
	owners := make(map[string][]string)
	var service string
	for line := range strings.Lines(guide) {
		if match := guideEntry.FindStringSubmatch(line); match != nil {
			service = match[1]
		} else if strings.HasPrefix(line, "#") {
			service = ""
		}
		for _, kind := range documentedProviderResources(provider, line) {
			short := strings.TrimPrefix(kind, strings.TrimSuffix(provider, "-beta")+"_")
			for _, name := range []string{service, kind, short} {
				if slices.Contains(services, name) && !slices.Contains(owners[kind], name) {
					owners[kind] = append(owners[kind], name)
					break
				}
			}
		}
	}
	for _, kind := range documentedProviderResources(provider, guide) {
		short := strings.TrimPrefix(kind, strings.TrimSuffix(provider, "-beta")+"_")
		for _, name := range []string{kind, short} { // A list without services.
			if owners[kind] == nil && slices.Contains(services, name) {
				owners[kind] = []string{name}
			}
		}
	}
	return owners
}

func TestDocumentedServices(t *testing.T) {
	guide := "*   `network`\n    * `test_vpc`\n    * `test_subnet`\n\n| Service | Types |\n| `disks` | `test_disk`, `test_snapshot` |\n\n## Names\n* `test_role`\n* `test_other`\n"
	got := documentedServices("test", guide, []string{"network", "disks", "test_role"})
	want := map[string][]string{"test_vpc": {"network"}, "test_subnet": {"network"}, "test_disk": {"disks"}, "test_snapshot": {"disks"}, "test_role": {"test_role"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}
