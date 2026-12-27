// SPDX-License-Identifier: Apache-2.0

package selection

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Qualification, budgets and documentation must describe the binary we ship.
func TestReleaseTagsAgree(t *testing.T) {
	root := filepath.Join("..", "..", "..")
	first, _, _ := strings.Cut(ReleaseTags, ",")
	usage := regexp.MustCompile(`(?:[a-z_]+,)*` + first + `(?:,[a-z_]+)*`)
	yamlItem := regexp.MustCompile(`\n\s+- ([a-z_]+)`)
	found := map[string]bool{}
	check := func(path string) {
		data, err := os.ReadFile(filepath.Join(root, path))
		if err != nil {
			t.Fatal(err)
		}
		text := string(data)
		if path == ".goreleaser.yaml" {
			text = yamlItem.ReplaceAllString(text, ",$1")
		}
		for _, tags := range usage.FindAllString(text, -1) {
			found[path] = true
			if !strings.Contains(","+tags+",", ","+ReleaseTags+",") {
				t.Errorf("%s uses tags %q, want %q", path, tags, ReleaseTags)
			}
		}
	}
	for _, dir := range []string{".github", "docs", "snap", "tests/providers"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, _ fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			switch filepath.Ext(path) {
			case ".md", ".sh", ".yaml", ".yml":
				rel, err := filepath.Rel(root, path)
				if err != nil {
					return err
				}
				check(filepath.ToSlash(rel))
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	check(".goreleaser.yaml")
	check("README.md")
	for _, path := range []string{
		".goreleaser.yaml", ".github/workflows/release.yaml", ".github/scripts/check-aws-readers.sh",
		"README.md", "snap/snapcraft.yaml", "tests/providers/functional.sh",
	} {
		if !found[path] {
			t.Errorf("%s does not set the release tags", path)
		}
	}
}

// The workflow that compares two revisions reads its flags from release.yaml.
func TestReleaseFlagsAgree(t *testing.T) {
	for _, path := range []string{".goreleaser.yaml", ".github/workflows/release.yaml", "snap/snapcraft.yaml"} {
		data, err := os.ReadFile(filepath.Join("..", "..", "..", path))
		if err != nil {
			t.Fatal(err)
		}
		text := strings.Join(strings.Fields(strings.ReplaceAll(string(data), "\n      - ", " ")), " ")
		if !strings.Contains(text, " "+ReleaseFlags+" ") {
			t.Errorf("%s does not compile with %q", path, ReleaseFlags)
		}
	}
}
