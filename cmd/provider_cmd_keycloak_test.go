//go:build !tfm_select || tfm_keycloak

// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"strings"
	"testing"
)

// The second realm would fail after the first one is published.
func TestKeycloakRealmsNeedTheirOwnOutput(t *testing.T) {
	t.Setenv("KEYCLOAK_URL", "http://127.0.0.1:1")
	cmd := newCmdKeycloakImporter(ImportOptions{})
	cmd.SilenceErrors = true
	cmd.SilenceUsage = true
	cmd.SetArgs([]string{"--resources=realms", "--targets=a,b", "--path-pattern={output}/{service}/", "--path-output=" + t.TempDir()})
	if err := cmd.Execute(); err == nil || !strings.Contains(err.Error(), "share an output path") {
		t.Fatalf("got %v", err)
	}
}
