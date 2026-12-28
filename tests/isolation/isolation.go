// SPDX-License-Identifier: Apache-2.0

// Package isolation keeps tests from starting Terraform, OpenTofu or a provider
// plugin on a machine that can reach a network. Only tests import it.
package isolation

import (
	_ "embed"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
)

//go:embed variables.txt
var variables string

// Require fails unless run.py started this process. Nothing switches it off.
func Require() error {
	interfaces, err := net.Interfaces()
	if err == nil {
		err = check(interfaces, os.Environ(), hasRoute)
	}
	if err != nil {
		return fmt.Errorf("not isolated: %w; see docs/provider-architecture.md#isolation", err)
	}
	return nil
}

func check(interfaces []net.Interface, environment []string, route func(address string) bool) error {
	for _, i := range interfaces {
		if i.Flags&net.FlagLoopback == 0 {
			return fmt.Errorf("interface %s could reach a network", i.Name)
		}
	}
	allowed := strings.Fields(variables)
	for _, entry := range environment {
		if name, _, _ := strings.Cut(entry, "="); !slices.Contains(allowed, name) {
			return fmt.Errorf("unexpected environment variable %s", name)
		}
	}
	for _, address := range []string{"198.51.100.1:9", "[2001:db8::1]:9"} {
		if route(address) {
			return errors.New("there is a route to " + address)
		}
	}
	return nil
}

// hasRoute sends nothing: to connect UDP only looks up a route.
func hasRoute(address string) bool {
	conn, err := net.Dial("udp", address)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

// Tools returns the interpreters that the harness names in these variables, and
// skips the test without them. It never uses the ones in PATH.
func Tools(t testing.TB, names ...string) (tools []string) {
	t.Helper()
	for _, name := range names {
		if tool := os.Getenv(name); tool != "" {
			tools = append(tools, tool)
		}
	}
	if len(tools) == 0 {
		t.Skip("run .github/scripts/terraform-state-compat.sh")
	}
	if err := Require(); err != nil {
		t.Fatal(err)
	}
	return tools
}

// Command runs an interpreter from Tools with an empty home and these variables.
func Command(t testing.TB, directory, tool string, args ...string) *exec.Cmd {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), tool, args...) //nolint:gosec // the harness installed this tool
	cmd.Dir = directory
	cmd.Env = []string{"HOME=" + t.TempDir(), "PATH=/usr/bin:/bin", "CHECKPOINT_DISABLE=1", "TF_IN_AUTOMATION=1"}
	return cmd
}
