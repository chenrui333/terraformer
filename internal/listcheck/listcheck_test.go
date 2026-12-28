// SPDX-License-Identifier: Apache-2.0

package listcheck

import (
	"fmt"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestFindings(t *testing.T) {
	for _, tc := range []struct {
		name   string
		errors bool
	}{{"demo", false}, {"errors", true}} {
		t.Run(tc.name, func(t *testing.T) {
			fset, packages, err := Load("testdata/fixture", "./"+tc.name)
			if err != nil {
				t.Fatal(err)
			}
			var want, got []string
			line := func(position token.Position, subject string) string {
				return fmt.Sprintf("line %d: %s", position.Line, subject)
			}
			for _, comments := range packages[0].Files[0].Comments {
				for _, comment := range comments.List {
					if _, subjects, ok := strings.Cut(comment.Text, "// want "); ok {
						for subject := range strings.FieldsSeq(subjects) {
							want = append(want, line(fset.Position(comment.Slash), subject))
						}
					}
				}
			}
			for _, finding := range Check(fset, packages) {
				subject, _, _ := strings.Cut(finding.Message, " ")
				if subject == "write" {
					subject = "reason"
				}
				// The other fixture drops errors to keep its calls short.
				if subject != swallowed || tc.errors {
					got = append(got, line(finding.Position, subject))
				}
			}
			slices.Sort(want)
			slices.Sort(got)
			if !slices.Equal(got, want) {
				t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
			}
		})
	}
}

// Every statement between a read and its check once doubled the work.
func TestManyBranches(t *testing.T) {
	directory := t.TempDir()
	source := "package many\n\nimport \"net/http\"\n\nfunc read(x []bool) error {\n\t_, err := http.Get(\"\")\n" +
		strings.Repeat("\tif x[0] {\n\t\tx = x[1:]\n\t}\n", 60) + "\treturn err\n}\n"
	for name, content := range map[string]string{"go.mod": "module many\n\ngo 1.27\n", "many.go": source} {
		if err := os.WriteFile(filepath.Join(directory, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	fset, packages, err := Load(directory, ".")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan []Finding, 1)
	go func() { done <- Check(fset, packages) }()
	select {
	case findings := <-done:
		if len(findings) != 0 {
			t.Errorf("got %v, want nothing", findings)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("the check does not finish")
	}
}
