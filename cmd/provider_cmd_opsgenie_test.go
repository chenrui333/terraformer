//go:build !tfm_select || tfm_opsgenie

// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"strings"
	"testing"
)

func TestOpsgeniePlanRejectsInlineKey(t *testing.T) {
	cmd := newCmdOpsgenieImporter(ImportOptions{Plan: true})
	cmd.SilenceErrors = true
	cmd.SilenceUsage = true
	cmd.SetArgs([]string{"--resources=team", "--api-key=inline-test-key"})
	err := cmd.Execute()
	if err == nil || !strings.Contains(err.Error(), "OPSGENIE_API_KEY") || strings.Contains(err.Error(), "inline-test-key") {
		t.Fatal("plan must reject inline credentials without reflecting them and direct users to the environment variable")
	}
}
