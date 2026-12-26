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

// ReleaseTags is the profile of every published binary. Package builders must
// pass the same list; TestReleaseTagsAgree checks the copies outside Go.
//
// The GCS backend uses storage.NewClient (HTTP), not NewGRPCClient, so
// disable_grpc_modules drops only optional DirectPath and RLS registrations.
// grpcnotrace drops gRPC's debug pages, which are off by default.
// validator_novalidatefn drops the validateFn struct tag, which no dependency
// uses. Each looks up methods by a runtime name, so the linker would keep
// every exported SDK method.
const ReleaseTags = "disable_grpc_modules,grpcnotrace,validator_novalidatefn"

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
	tags := []string{"tfm_select", ReleaseTags}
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
	return build(root, names, output, ldflags, "", "GOOS="+goos, "GOARCH="+arch)
}

// BuildLocal builds a reproducible native binary without GCS publication or recovery.
func BuildLocal(root string, names []string, output string, awsCore bool) error {
	localTags := "tfm_local"
	if awsCore {
		localTags += ",tfm_aws_core"
	}
	return build(root, names, output, "-s -w", localTags, "CGO_ENABLED=0", "GOWORK=off")
}

func build(root string, names []string, output, ldflags, localTags string, env ...string) error {
	tags, localName, err := Profile(root, names)
	if err != nil {
		return err
	}
	if output == "" {
		output = localName
	}
	if localTags != "" {
		tags += "," + localTags
	}
	args := []string{"build", "-tags", tags, "-o", output}
	if ldflags != "" {
		args = append(args, "-ldflags", ldflags)
	}
	if localTags != "" {
		args = append(args, "-mod=readonly", "-trimpath", "-buildvcs=false")
	}
	cmd := exec.Command("go", args...)
	cmd.Dir = root
	cmd.Env = append(os.Environ(), env...)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	return cmd.Run()
}
