//go:build !tfm_select || tfm_gitlab

// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"io"
	"strings"
	"testing"
)

func TestGitLabRefusesNestedGroups(t *testing.T) {
	for _, tc := range []struct{ groups, want string }{
		{"team,team/sub", "name only one"},
		{"team/sub/a,Team", "name only one"},
		{"team,teams", "token requirement"},
	} {
		t.Setenv("GITLAB_TOKEN", "")
		root := NewCmdRoot()
		root.SetErr(io.Discard)
		root.SetArgs([]string{"import", "gitlab", "--resources=groups", "--include-subgroups", "--group=" + tc.groups})
		if err := root.Execute(); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: got %v", tc.groups, err)
		}
	}
}
