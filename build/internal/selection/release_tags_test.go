// SPDX-License-Identifier: Apache-2.0

package selection

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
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

// These two cannot read the file.
func TestReleaseFlagsAgree(t *testing.T) {
	want := strings.Join(strings.Fields(ReleaseFlags), " ")
	for _, path := range []string{".goreleaser.yaml", "snap/snapcraft.yaml"} {
		data, err := os.ReadFile(filepath.Join("..", "..", "..", path))
		if err != nil {
			t.Fatal(err)
		}
		text := strings.Join(strings.Fields(strings.ReplaceAll(string(data), "\n      - ", " ")), " ")
		if !strings.Contains(text, " "+want+" ") {
			t.Errorf("%s does not compile with %q", path, want)
		}
	}
}

// The workflow can build an older tag than the one it belongs to. Run its build
// step with a fake Go tool, in a revision with and one without release flags.
func TestReleaseBuildsWithFlagsOfItsRevision(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil || runtime.GOOS == "windows" {
		t.Skip("needs bash")
	}
	data, err := os.ReadFile(filepath.Join("..", "..", "..", ".github", "workflows", "release.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	_, step, _ := strings.Cut(string(data), "    - name: Build target binaries\n")
	_, step, _ = strings.Cut(step, "      run: |\n")
	step, _, ok := strings.Cut(step, "\n    - ")
	step, _, _ = strings.Cut(step, "\n    # ")
	if !ok || !strings.Contains(step, "go build") {
		t.Fatal("cannot find the build step")
	}
	step = strings.ReplaceAll("\n"+step, "\n        ", "\n")
	for name, flags := range map[string]string{"with": ReleaseFlags, "without": ""} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			write := func(path, text string) {
				t.Helper()
				path = filepath.Join(dir, path)
				if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(text), 0o700); err != nil { //nolint:gosec // the fake tools must be executable
					t.Fatal(err)
				}
			}
			write("bin/go", "#!/bin/sh\necho \"$*\" >> calls\n")
			write("bin/git", "#!/bin/sh\necho revision\n")
			write("bin/sha256sum", "#!/bin/sh\n")
			write("out/terraformer-one", "")
			if flags != "" {
				write("build/internal/selection/release-flags", flags)
			}
			cmd := exec.Command(bash, "-euo", "pipefail", "-c", step) //nolint:gosec // our own workflow
			cmd.Dir = dir
			cmd.Env = []string{"PATH=" + filepath.Join(dir, "bin") + ":/usr/bin:/bin", "RELEASE_REF=v0.21.0", "REVIEW_BINARIES=false",
				"TERRAFORMER_BUILD_GOOS=linux", "TERRAFORMER_BUILD_GOARCH=amd64", "TERRAFORMER_BUILD_OUTPUT_DIR=out"}
			if out, err := cmd.CombinedOutput(); err != nil {
				// The fake build creates no file for the checksum pattern.
				t.Fatalf("%v: %s", err, out)
			}
			calls, err := os.ReadFile(filepath.Join(dir, "calls"))
			if err != nil {
				t.Fatal(err)
			}
			build, _, _ := strings.Cut(string(calls), "\n")
			want := strings.Join(append(append([]string{"build", "-tags=" + ReleaseTags}, strings.Fields(flags)...), "-ldflags -s"), " ")
			if !strings.HasPrefix(build, want) {
				t.Errorf("built with %q, want %q", build, want)
			}
		})
	}
}
