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

// TestStateCompatibility checks one installed provider without configuring it.
// tests/providers/qualify.py runs it for every pin, without a network.
func TestStateCompatibility(t *testing.T) {
	path := os.Getenv("TERRAFORMER_STATE_PLUGIN")
	if path == "" {
		t.Skip("run tests/providers/qualify.py with --state")
	}
	name := os.Getenv("TERRAFORMER_STATE_PROVIDER")
	data, err := os.ReadFile(filepath.Clean(os.Getenv("TERRAFORMER_STATE_TYPES")))
	if err != nil {
		t.Fatal(err)
	}
	var kinds []string
	if err := json.Unmarshal(data, &kinds); err != nil {
		t.Fatal(err)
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
	results := make([]statecompat.Result, len(kinds))
	jobs := make(chan int)
	var wg sync.WaitGroup
	for range min(runtime.NumCPU(), len(kinds)) {
		plugin, err := statecompat.Start(path)
		if err != nil {
			t.Fatal(err)
		}
		defer plugin.Close()
		checker := &statecompat.Checker{Plugin: plugin, Provider: strings.TrimSuffix(name, "-beta"), Services: services}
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
		switch {
		case len(result.Findings) != 0:
			counts["invalid"]++
		case len(result.Untested) != 0:
			counts["partly tested"]++
		default:
			counts["valid"]++
		}
	}
	for _, status := range slices.Sorted(maps.Keys(counts)) {
		t.Logf("%s: %d %s", name, counts[status], status)
	}
	report, err := json.MarshalIndent(results, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(os.Getenv("TERRAFORMER_STATE_REPORT"), report, 0o600); err != nil {
		t.Fatal(err)
	}
}
