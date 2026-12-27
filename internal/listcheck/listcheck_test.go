// SPDX-License-Identifier: Apache-2.0

package listcheck

import (
	"fmt"
	"go/token"
	"slices"
	"strings"
	"testing"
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
