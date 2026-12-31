//go:build !tfm_select

// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"bytes"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/internal/credentials"
	"github.com/chenrui333/terraformer/internal/statecompat"
)

type providerPin struct {
	Source    string            `json:"source"`
	Version   string            `json:"version"`
	Protocol  string            `json:"protocol"`
	Families  map[string]string `json:"families,omitempty"`
	Lifecycle string            `json:"lifecycle,omitempty"`
	Legacy    *struct {
		Version string   `json:"version"`
		Types   []string `json:"types"`
	} `json:"legacy,omitempty"`
	OptIn *struct {
		Version     string            `json:"version"`
		Protocol    string            `json:"protocol"`
		Fixture     string            `json:"fixture"`
		Types       []string          `json:"types"`
		SharedTypes []string          `json:"shared_types,omitempty"`
		Families    map[string]string `json:"families,omitempty"`
	} `json:"opt_in,omitempty"`
}

// Derive the resource inventory from the guide parser rather than maintaining
// a second hand-edited list of every supported resource.
func TestProviderQualificationInventory(t *testing.T) {
	data, err := os.ReadFile("../tests/providers/pins.json")
	if err != nil {
		t.Fatal(err)
	}
	var pins map[string]providerPin
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&pins); err != nil {
		t.Fatal(err)
	}
	registered := registryAuditProviderSources()
	if len(pins) != len(registered) {
		t.Errorf("have %d pins for %d identities", len(pins), len(registered))
	}
	release := regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+$`)
	inventory := make(map[string]map[string]string, len(registered))
	for name, source := range registered {
		pin := pins[name]
		if !strings.EqualFold(pin.Source, source) || !release.MatchString(pin.Version) || (pin.Protocol != "5.0" && pin.Protocol != "6.0") {
			t.Errorf("%s: expected %s, an exact release and a supported protocol", name, source)
		}
		guide, err := os.ReadFile(filepath.Join("..", "docs", providerGuide(name)+".md"))
		if err != nil {
			t.Fatal(err)
		}
		types := documentedProviderResources(name, string(guide))
		if len(types) == 0 {
			t.Errorf("%s: missing managed resource list", name)
		}
		versions := make(map[string]string, len(types))
		for _, kind := range types {
			versions[kind] = pin.Version
		}
		if legacy := pin.Legacy; legacy != nil {
			if !release.MatchString(legacy.Version) || legacy.Version == pin.Version || pin.Lifecycle == "" || len(legacy.Types) == 0 {
				t.Errorf("%s: legacy types require a separate pin and lifecycle note", name)
			}
			for _, kind := range legacy.Types {
				if versions[kind] != pin.Version {
					t.Errorf("%s: duplicate or undocumented legacy resource %s", name, kind)
				}
				versions[kind] = legacy.Version
			}
		}
		if opt := pin.OptIn; opt != nil {
			if !release.MatchString(opt.Version) || opt.Version == pin.Version || pin.Lifecycle == "" || len(opt.Types) == 0 ||
				(opt.Protocol != "5.0" && opt.Protocol != "6.0") || !strings.HasPrefix(opt.Fixture, name+"_") {
				t.Errorf("%s: opt-in resources require an independent version, protocol, fixture and lifecycle note", name)
			}
			for _, kind := range opt.Types {
				if versions[kind] != pin.Version {
					t.Errorf("%s: duplicate or undocumented opt-in resource %s", name, kind)
				}
				versions[kind] = opt.Version
			}
			// Shared names retain their primary version in the inventory.
			// qualify.py also checks them against the opt-in schema.
			for i, kind := range opt.SharedTypes {
				if versions[kind] != pin.Version || slices.Contains(opt.SharedTypes[:i], kind) {
					t.Errorf("%s: duplicate or non-primary shared resource %s", name, kind)
				}
			}
			for kind, level := range opt.Families {
				if (!slices.Contains(opt.SharedTypes, kind) && versions[kind] != opt.Version) || !slices.Contains([]string{"I", "P", "L"}, level) {
					t.Errorf("%s: invalid opt-in qualification %s=%s", name, kind, level)
				}
			}
		}
		for kind, level := range pin.Families {
			if versions[kind] == "" || !slices.Contains([]string{"I", "P", "L"}, level) {
				t.Errorf("%s: invalid qualification %s=%s", name, kind, level)
			}
		}
		inventory[name] = versions
	}
	// A rule for a misspelled type or argument would never match. This test
	// checks the types, and qualify.py the arguments.
	conditions := credentials.ConditionPaths()
	delete(conditions, "kubernetes_secret") // only older providers have it
	for kind := range conditions {
		if !slices.ContainsFunc(slices.Collect(maps.Values(inventory)), func(types map[string]string) bool { return types[kind] != "" }) {
			t.Errorf("%s: credential rule for an unsupported type", kind)
		}
	}
	if os.Getenv("TERRAFORMER_EXPORT_INVENTORY") == "1" && !t.Failed() {
		for name, data := range map[string]any{"inventory.json": inventory, "conditions.json": conditions, "discovery.json": discoveryRules(t, inventory)} {
			file, err := os.OpenFile(filepath.Join("..", name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
			if err != nil {
				t.Fatal(err)
			}
			encoder := json.NewEncoder(file)
			encoder.SetIndent("", "  ")
			if err := errors.Join(encoder.Encode(data), file.Close()); err != nil {
				t.Fatal(err)
			}
		}
	}
}

// discovery is what the offline check has to know about code that it does not run.
type discovery struct {
	// Seeded types get arguments from discovery that the source does not show.
	Seeded []string `json:"seeded"`
	// Empty has the rules for empty values of the other types.
	Empty map[string][]string `json:"empty"`
}

func discoveryRules(t *testing.T, inventory map[string]map[string]string) discovery {
	t.Helper()
	kinds := make(map[string]bool)
	for _, types := range inventory {
		for kind := range types {
			kinds[kind] = true
		}
	}
	entries, err := os.ReadDir(filepath.Join("..", "providers"))
	if err != nil {
		t.Fatal(err)
	}
	names := slices.Sorted(maps.Keys(kinds))
	seeded, empty := make(map[string]bool), make(map[string][]string)
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		directory := filepath.Join("..", "providers", entry.Name())
		changed, err := statecompat.Seeded(directory, names)
		if err != nil {
			t.Fatal(err)
		}
		rules, unclear, err := statecompat.EmptyRules(directory, names)
		if err != nil {
			t.Fatal(err)
		}
		for _, kind := range append(changed, unclear...) {
			seeded[kind] = true
		}
		maps.Copy(empty, rules)
	}
	for kind := range kinds {
		if _, ok := empty[kind]; !ok {
			seeded[kind] = true
		}
	}
	for kind := range seeded {
		delete(empty, kind)
	}
	if len(seeded) == 0 || len(empty) == 0 {
		t.Fatal("the source of the providers has no resources")
	}
	return discovery{slices.Sorted(maps.Keys(seeded)), empty}
}
