//go:build !tfm_select

// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"encoding/base64"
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
	"github.com/chenrui333/terraformer/providers/kubernetes"
	"github.com/chenrui333/terraformer/providers/panos"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat/configschema"
)

// TestStateCompatibility checks one installed provider with synthetic settings.
// tests/providers/qualify.py runs it for every pin, without a network.
func TestStateCompatibility(t *testing.T) {
	path := os.Getenv("TERRAFORMER_STATE_PLUGIN")
	if path == "" {
		t.Skip("run the Provider qualification workflow")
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
	var found statecompat.Discovery
	load("TERRAFORMER_STATE_TYPES", &kinds)
	load("TERRAFORMER_STATE_DISCOVERY", &found)
	log.SetOutput(io.Discard) // Hooks name each resource that they skip.
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	newProvider := providerGenerators()[strings.TrimSuffix(name, "-beta")]
	if newProvider == nil {
		t.Fatalf("provider %q is not registered", name)
	}
	if name == "panos" && strings.Contains(filepath.Base(path), "_v2.") {
		newProvider = func() terraformutils.ProviderGenerator { return &panos.PanosProvider{V2: true} }
	}
	var importID func(string, []byte) string
	if name == "panos" && strings.Contains(filepath.Base(path), "_v2.") {
		importID = panosImportID
	}
	services := func() (services map[string]terraformutils.ServiceGenerator) {
		if name == "kubernetes" {
			return kubernetesServices(kinds)
		}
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
	var sizes map[string]int
	var wg sync.WaitGroup
	for range min(runtime.NumCPU(), len(kinds)) {
		plugin, err := statecompat.Start(path, os.Getenv("TERRAFORMER_STATE_VERSION"))
		if err != nil {
			t.Fatal(err)
		}
		defer plugin.Close()
		if sizes == nil {
			sizes = make(map[string]int)
			for kind, schema := range plugin.Schema().ResourceTypes {
				sizes[kind] = blockSize(schema.Block)
			}
		}
		if connection == "" {
			if connection, err = plugin.Configure([]byte(settings)); err != nil {
				t.Fatal(err)
			}
			if connection != "" {
				t.Logf("%s: not configured: %s", name, connection)
			}
		}
		checker := &statecompat.Checker{Plugin: plugin, Provider: name, Services: services, Owners: owners, Discovery: found, ImportID: importID}
		wg.Go(func() {
			for i := range jobs {
				start, calls := time.Now(), plugin.Calls()
				results[i] = checker.Check(kinds[i])
				if spent := time.Since(start); spent > 20*time.Second {
					t.Logf("%s took %s: %d calls, %d arguments", kinds[i], spent.Round(time.Second), plugin.Calls()-calls, sizes[kinds[i]])
				}
			}
		})
	}
	// Start with the largest types, which can take longer than all others together.
	order := make([]int, len(kinds))
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(a, b int) int { return sizes[kinds[b]] - sizes[kinds[a]] })
	for _, i := range order {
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

// kubernetesServices has a generator for each type. The real list depends on the
// APIs of a cluster, but only Kind changes what the shared code writes.
func kubernetesServices(kinds []string) map[string]terraformutils.ServiceGenerator {
	services := make(map[string]terraformutils.ServiceGenerator)
	for _, kind := range kinds {
		switch kind {
		case "kubernetes_annotations", "kubernetes_labels":
			services[kind] = &kubernetes.MetadataPatch{TerraformType: kind}
		case "kubernetes_config_map_v1_data":
			services[kind] = &kubernetes.ConfigMapData{}
		case "kubernetes_default_service_account_v1":
			services[kind] = &kubernetes.DefaultServiceAccount{}
		case "kubernetes_env":
			services[kind] = &kubernetes.Env{}
		case "kubernetes_node_taint":
			services[kind] = &kubernetes.NodeTaint{}
		case "kubernetes_secret_v1_data":
			services[kind] = &kubernetes.SecretData{}
		default:
			services[kind] = &kubernetes.Kind{TerraformType: kind}
		}
	}
	return services
}

// panosImportID is the ID that the importers of the panos 2.x provider take:
// the location and the name of an object as base64 text of JSON.
func panosImportID(_ string, attributes []byte) string {
	var object struct {
		Location      map[string]any `json:"location"`
		Name          string         `json:"name"`
		VirtualRouter string         `json:"virtual_router,omitempty"`
	}
	if err := json.Unmarshal(attributes, &object); err != nil || object.Name == "" {
		return ""
	}
	maps.DeleteFunc(object.Location, func(_ string, value any) bool { return value == nil })
	id, err := json.Marshal(object)
	if err != nil {
		return ""
	}
	return base64.StdEncoding.EncodeToString(id)
}

// blockSize counts the arguments of a type.
func blockSize(block *configschema.Block) int {
	if block == nil {
		return 0
	}
	size := len(block.Attributes)
	for _, attr := range block.Attributes {
		if attr.NestedType != nil {
			size += blockSize(&configschema.Block{Attributes: attr.NestedType.Attributes})
		}
	}
	for _, nested := range block.BlockTypes {
		size += blockSize(&nested.Block)
	}
	return size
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
