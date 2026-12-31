// SPDX-License-Identifier: Apache-2.0

package argumentdefaults

import (
	"go/build"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func TestFor(t *testing.T) {
	tables["canary"] = "2.1.0\ndisk name key.kind\ndisk@3.0.0 size\ndisk_type name"
	t.Cleanup(func() { delete(tables, "canary") })
	for typ, want := range map[string]map[string][]string{
		"canary_disk":      {"2.1.0": {"name", "key.kind"}, "3.0.0": {"size"}},
		"canary_disk_type": {"2.1.0": {"name"}},
		"canary_type":      {},
		"canary":           {},
		"other_disk":       {},
	} {
		if got := maps.Collect(For(typ)); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: got %v, want %v", typ, got, want)
		}
	}
}

func TestTables(t *testing.T) {
	version := regexp.MustCompile(`^\d+\.\d+\.\d+$`)
	line := regexp.MustCompile(`^[a-z0-9_]+(@\d+\.\d+\.\d+)?( [a-z0-9_]+(\.[a-z0-9_]+)*)+$`)
	for prefix, table := range tables {
		first, lines, _ := strings.Cut(table, "\n")
		if !version.MatchString(first) || lines == "" {
			t.Errorf("%s: no version or no types", prefix)
		}
		for text := range strings.SplitSeq(lines, "\n") {
			if !line.MatchString(text) {
				t.Errorf("%s: %q", prefix, text)
			}
		}
	}
}

// A missing table is not an error at run time, so each build has to have the
// right ones: all without a selection, and otherwise those of its providers.
func TestBuildsHaveTheirTables(t *testing.T) {
	for _, dir := range []string{".", "../upgrade/replacements"} {
		files, err := filepath.Glob(filepath.Join(dir, "*.go"))
		if err != nil {
			t.Fatal(err)
		}
		table := regexp.MustCompile(`tables\["(\w+)"\] = `)
		prefixes := make(map[string]string) // by file
		for _, file := range files {
			source, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			if match := table.FindSubmatch(source); match != nil && !strings.HasSuffix(file, "_test.go") {
				prefixes[filepath.Base(file)] = string(match[1])
			}
		}
		if len(prefixes) < 20 {
			t.Fatalf("%s: found only %d tables", dir, len(prefixes))
		}
		built := func(tags ...string) []string {
			context := build.Default
			context.BuildTags = tags
			var found []string
			for file, prefix := range prefixes {
				match, err := context.MatchFile(dir, file)
				if err != nil {
					t.Fatal(err)
				}
				if match {
					found = append(found, prefix)
				}
			}
			slices.Sort(found)
			return found
		}
		all := slices.Sorted(maps.Values(prefixes))
		if got := built(); !slices.Equal(got, all) {
			t.Errorf("%s: a build with every provider has only %v", dir, got)
		}
		for _, prefix := range all {
			tag := "tfm_" + prefix
			if prefix == "azurerm" { // the only command with another name than its types
				tag = "tfm_azure"
			}
			if got := built("tfm_select", tag); !slices.Equal(got, []string{prefix}) {
				t.Errorf("%s: a build with %s has %v", dir, tag, got)
			}
		}
		if got := built("tfm_select", "tfm_aws", "tfm_google"); !slices.Equal(got, []string{"aws", "google"}) {
			t.Errorf("%s: a build with two providers has %v", dir, got)
		}
		if got := built("tfm_select", "tfm_opal", "tfm_local"); slices.Contains(got, "aws") {
			t.Errorf("%s: a build without AWS has %v", dir, got)
		}
	}
}
