// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"errors"
	"io"
	"testing"
)

type brokenReportWriter struct{}

func (brokenReportWriter) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

func TestAdoptUncollectedTypeNeedsDiscovery(t *testing.T) {
	subnets := adoptFile(t, `{"version":1,"provider":"aws","account":"111111111111","region":"us-east-1","collections":[{"type":"aws_subnet","status":"complete","resources":[]}]}`)
	args := []string{"--inventory", subnets, "--state", "../tests/cli/fixtures/network.json", "--format", "json"}
	report, err := runAdopt(t, args...)
	if err != nil {
		t.Fatal(err)
	}
	detailed, err := runAdopt(t, append(args, "--detailed-exitcode")...)
	code, diagnostic := ExitStatus(err)
	if code != 3 || diagnostic != nil || detailed != report {
		t.Fatalf("valid VPC state without a VPC scan: got %d, %v, report %s; want incomplete discovery and unchanged output", code, diagnostic, detailed)
	}
}

func TestDetailedReviewPriority(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		code int
	}{
		{"drift with denied coverage", []string{"compare", "testdata/compare/left.json", "testdata/compare/right.json", "--mapping", "testdata/compare/mapping.json"}, 3},
		{"ambiguity with denied coverage", []string{"compare", "testdata/compare/left.json", "testdata/compare/right.json", "--json"}, 3},
		{"duplicate owners with incomplete collection", []string{"adopt", "--inventory", adoptFixtures + "inventory.json", "--state", adoptFixtures + "network.json", "--bind", networkScope, "--state", adoptFixtures + "other.json"}, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, out := range []io.Writer{io.Discard, brokenReportWriter{}} {
				root := NewCmdRoot()
				root.SetOut(out)
				root.SetArgs(append(tc.args, "--detailed-exitcode"))
				code, diagnostic := ExitStatus(root.Execute())
				if out == io.Discard {
					if code != tc.code || diagnostic != nil {
						t.Fatalf("completed report: got %d, %v; want %d and no diagnostic", code, diagnostic, tc.code)
					}
				} else if code != 1 || !errors.Is(diagnostic, io.ErrClosedPipe) {
					t.Fatalf("write failure hidden by findings: got %d, %v", code, diagnostic)
				}
			}
		})
	}
}
