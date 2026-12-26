// SPDX-License-Identifier: Apache-2.0

package inventory

import (
	"go/parser"
	"go/token"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Every command initializes these packages, and one bounded repetition such as
// {1,255} costs hundreds of kilobytes to compile.
func TestPatternsCompileOnFirstUse(t *testing.T) {
	for _, pattern := range []string{
		"../adoption/*.go", "../assurance/*.go", "../comparison/*.go", "../inventory/*.go", "../migration/*.go",
		"../../providers/aws/inventory*.go",
	} {
		files, err := filepath.Glob(pattern)
		if err != nil {
			t.Fatal(err)
		}
		files = slices.DeleteFunc(files, func(name string) bool { return strings.HasSuffix(name, "_test.go") })
		if len(files) == 0 {
			t.Errorf("no source files match %s", pattern)
		}
		for _, name := range files {
			file, err := parser.ParseFile(token.NewFileSet(), name, nil, parser.ImportsOnly)
			if err != nil {
				t.Fatal(err)
			}
			for _, spec := range file.Imports {
				if spec.Path.Value == `"regexp"` {
					t.Errorf("%s imports regexp; declare patterns with internal/lazyregexp", name)
				}
			}
		}
	}
}
