//go:build !tfm_select || tfm_newrelic

// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"strings"
	"testing"
)

// A flag default would hide the environment that the Terraform provider reads.
func TestNewRelicCommandReadsRegionEnvironment(t *testing.T) {
	t.Setenv("NEW_RELIC_REGION", "from-environment")
	for _, tc := range []struct {
		args []string
		want string
	}{
		{nil, "from-environment"},
		{[]string{"--region=from-flag"}, "from-flag"},
	} {
		cmd := newCmdNewRelicImporter(ImportOptions{})
		cmd.SilenceUsage, cmd.SilenceErrors = true, true
		cmd.SetArgs(append([]string{"--resources=synthetics", "--api-key=key", "--account-id=123"}, tc.args...))
		if err := cmd.Execute(); err == nil || !strings.Contains(err.Error(), `unsupported region "`+tc.want+`"`) {
			t.Errorf("%v: want region %q rejected before discovery, got %v", tc.args, tc.want, err)
		}
	}
}
