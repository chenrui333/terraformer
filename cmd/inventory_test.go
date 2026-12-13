// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"os/exec"
	"runtime/debug"
	"strings"
	"testing"
)

func TestProviderInventory(t *testing.T) {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		t.Fatal("missing Go build settings")
	}
	var tags string
	for _, setting := range info.Settings {
		if setting.Key == "-tags" {
			tags = setting.Value
		}
	}
	files, err := exec.Command("go", "list", "-tags", tags, "-f", `{{join .GoFiles " "}}`, ".").Output()
	if err != nil {
		t.Fatal(err)
	}
	registered := make(map[string]bool)
	for _, descriptor := range providers {
		command := descriptor.command(ImportOptions{})
		if command.Name() != descriptor.key {
			t.Errorf("provider %s has command %s", descriptor.key, command.Name())
		}
		registered[descriptor.key] = true
	}
	for _, file := range strings.Fields(string(files)) {
		if key, ok := strings.CutPrefix(file, "provider_cmd_"); ok {
			if !registered[strings.TrimSuffix(key, ".go")] {
				t.Errorf("missing registration for %s", file)
			}
		}
	}
}
