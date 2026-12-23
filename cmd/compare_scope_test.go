// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCompareGlobalRoleCoverage(t *testing.T) {
	// IAM uses the role name itself as the state ID. Neither the name nor an
	// identical provider ID makes this a cross-account match.
	const left = `{"version":1,"provider":"aws","account":"111111111111","region":"global","collections":[{"type":"aws_iam_role","status":"complete","resources":[{"id":"worker","name":"worker","ownership":"account","dependencies":["ec2.amazonaws.com"]}]}]}`
	const mapping = `{"left":{"account":"111111111111","region":"global"},"right":{"account":"222222222222","region":"global"},"pairs":[{"type":"aws_iam_role","logical_id":"job","left":"worker","right":"worker"}]}`
	dir := t.TempDir()
	write := func(name, data string) string {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	a := write("left.json", left)
	rules := write("mapping.json", mapping)
	right := strings.NewReplacer("111111111111", "222222222222", "ec2.amazonaws.com", "lambda.amazonaws.com").Replace(left)
	run := func(snapshot string, flags ...string) string {
		t.Helper()
		root := NewCmdRoot()
		var out bytes.Buffer
		root.SetOut(&out)
		root.SetArgs(append([]string{"compare", a, write("right.json", snapshot)}, flags...))
		if err := root.Execute(); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	if got := run(right); strings.Count(got, "ambiguous") != 2 || strings.Contains(got, "drift") {
		t.Fatalf("inferred role alias: %s", got)
	}
	if got := run(right, "--mapping", rules); !strings.Contains(got, "drift aws_iam_role job: trusted_principals") || strings.Contains(got, "amazonaws.com") {
		t.Fatalf("trust comparison: %s", got)
	}
	partial := strings.Replace(right, "complete", "incomplete", 1)
	partial = strings.ReplaceAll(partial, "worker", "other")
	if got := run(partial, "--mapping", rules); !strings.Contains(got, "right=incomplete") || strings.Contains(got, "drift") {
		t.Fatalf("inferred absence from a partial page: %s", got)
	}
}
