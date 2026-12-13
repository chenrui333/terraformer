// SPDX-License-Identifier: Apache-2.0

// Package selection validates provider keys shared by the local and release builders.
package selection

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

var keyPattern = regexp.MustCompile(`^[a-z][a-z0-9]*$`)

// Profile derives compile tags and the local filename from validated keys.
func Profile(root string, names []string) (string, string, error) {
	if len(names) == 0 {
		return "", "", fmt.Errorf("select at least one provider")
	}
	files, err := os.ReadDir(filepath.Join(root, "cmd"))
	if err != nil {
		return "", "", err
	}
	available := make(map[string]string)
	for _, file := range files {
		key, ok := strings.CutPrefix(file.Name(), "provider_cmd_")
		if !ok || !file.Type().IsRegular() {
			continue
		}
		if key, ok = strings.CutSuffix(key, ".go"); ok && keyPattern.MatchString(key) {
			available[key] = key
		}
	}
	// The GCS backend uses storage.NewClient (HTTP), not NewGRPCClient.
	// Exclude the optional DirectPath and RLS registrations, not GCS or
	// the Terraform plugin RPC transport.
	tags := []string{"tfm_select", "disable_grpc_modules"}
	var selected []string
	for _, name := range names {
		key, ok := available[name]
		if !ok {
			return "", "", fmt.Errorf("unknown or duplicate provider %q", name)
		}
		delete(available, name)
		selected = append(selected, key)
		tags = append(tags, "tfm_"+key)
	}
	return strings.Join(tags, ","), "terraformer-" + strings.Join(selected, "-"), nil
}

// Build invokes the Go tool directly with the same selection for local and release builds.
func Build(root string, names []string, goos, arch, output, ldflags string) error {
	tags, localName, err := Profile(root, names)
	if err != nil {
		return err
	}
	if output == "" {
		output = localName
	}
	args := []string{"build", "-tags", tags, "-o", output}
	if ldflags != "" {
		args = append(args, "-ldflags", ldflags)
	}
	cmd := exec.Command("go", args...)
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "GOOS="+goos, "GOARCH="+arch)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	return cmd.Run()
}
