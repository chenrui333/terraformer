// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils"
)

type registryProviderVersion struct {
	Version   string                     `json:"version"`
	Protocols []string                   `json:"protocols"`
	Platforms []registryProviderPlatform `json:"platforms"`
}

type registryProviderPlatform struct {
	OS   string `json:"os"`
	Arch string `json:"arch"`
}

// TestProviderRegistryCompatibility reads what tests/isolation/fetch.py downloaded.
func TestProviderRegistryCompatibility(t *testing.T) {
	path := os.Getenv("TERRAFORMER_REGISTRY_VERSIONS")
	if path == "" {
		t.Skip("only the preflight workflows run this, in isolation")
	}
	data, err := os.ReadFile(path) //nolint:gosec // the script sets this path
	if err != nil {
		t.Fatal(err)
	}
	published := map[string][]registryProviderVersion{}
	if err := json.Unmarshal(data, &published); err != nil {
		t.Fatal(err)
	}
	platforms, err := requiredRegistryPlatforms(os.Getenv("TERRAFORMER_PROVIDER_COMPAT_PLATFORMS"))
	if err != nil {
		t.Fatal(err)
	}
	for name, source := range registryAuditProviderSources() {
		t.Run(name, func(t *testing.T) {
			version, ok := latestStableRegistryProviderVersion(published[strings.ToLower(source)])
			if !ok {
				t.Fatalf("registry.terraform.io/%s has no stable semver versions", source)
			}
			if !supportsTerraform1ProviderProtocol(version.Protocols) {
				t.Fatalf("registry.terraform.io/%s latest stable version %s protocols = %v, want protocol 5.x or 6.x", source, version.Version, version.Protocols)
			}
			if missing := missingRegistryPlatforms(version.Platforms, platforms); len(missing) > 0 {
				t.Fatalf("registry.terraform.io/%s latest stable version %s missing platforms %v", source, version.Version, missing)
			}
			t.Logf("registry.terraform.io/%s version %s protocols=%v platforms=%v", source, version.Version, version.Protocols, platforms)
		})
	}
}

func registryAuditProviderSources() map[string]string {
	sources := map[string]string{}
	for name := range providerGenerators() {
		sources[name] = terraformutils.ProviderSource(name)
	}
	// Google selects a second plugin at import time, not a separate command.
	if _, ok := sources["google"]; ok {
		sources["google-beta"] = terraformutils.ProviderSource("google-beta")
	}
	return sources
}

func latestStableRegistryProviderVersion(versions []registryProviderVersion) (registryProviderVersion, bool) {
	var latest registryProviderVersion
	latestParts := parsedRegistryProviderVersion{}
	found := false
	for _, version := range versions {
		parts, ok := parseRegistryProviderVersion(version.Version)
		if !ok || parts.prerelease {
			continue
		}
		if !found || parts.compare(latestParts) > 0 {
			latest = version
			latestParts = parts
			found = true
		}
	}
	return latest, found
}

type parsedRegistryProviderVersion struct {
	major      int
	minor      int
	patch      int
	prerelease bool
}

func parseRegistryProviderVersion(version string) (parsedRegistryProviderVersion, bool) {
	version, prerelease, _ := strings.Cut(version, "-")
	parts := strings.Split(version, ".")
	if len(parts) != 3 {
		return parsedRegistryProviderVersion{}, false
	}
	major, err := strconv.Atoi(parts[0])
	if err != nil {
		return parsedRegistryProviderVersion{}, false
	}
	minor, err := strconv.Atoi(parts[1])
	if err != nil {
		return parsedRegistryProviderVersion{}, false
	}
	patch, err := strconv.Atoi(parts[2])
	if err != nil {
		return parsedRegistryProviderVersion{}, false
	}
	return parsedRegistryProviderVersion{major: major, minor: minor, patch: patch, prerelease: prerelease != ""}, true
}

func (v parsedRegistryProviderVersion) compare(other parsedRegistryProviderVersion) int {
	for _, pair := range [][2]int{{v.major, other.major}, {v.minor, other.minor}, {v.patch, other.patch}} {
		if pair[0] > pair[1] {
			return 1
		}
		if pair[0] < pair[1] {
			return -1
		}
	}
	return 0
}

func supportsTerraform1ProviderProtocol(protocols []string) bool {
	for _, protocol := range protocols {
		if strings.HasPrefix(protocol, "5.") || strings.HasPrefix(protocol, "6.") {
			return true
		}
	}
	return false
}

var registryPlatform = regexp.MustCompile(`^[a-z0-9]+_[a-z0-9]+$`)

func requiredRegistryPlatforms(list string) ([]string, error) {
	platforms := strings.FieldsFunc(list, func(r rune) bool {
		return r == ',' || r == ' ' || r == '\n' || r == '\t'
	})
	for _, platform := range platforms {
		if !registryPlatform.MatchString(platform) {
			return nil, fmt.Errorf("TERRAFORMER_PROVIDER_COMPAT_PLATFORMS: %q is not a platform such as windows_amd64", platform)
		}
	}
	if len(platforms) == 0 {
		return []string{"linux_amd64", "darwin_arm64"}, nil
	}
	return platforms, nil
}

func TestRequiredRegistryPlatforms(t *testing.T) {
	for list, want := range map[string][]string{
		"": {"linux_amd64", "darwin_arm64"}, "windows_amd64, linux_arm64\n": {"windows_amd64", "linux_arm64"},
		"windows": nil, "linux_amd64;x": nil,
	} {
		if got, err := requiredRegistryPlatforms(list); !slices.Equal(got, want) || (err == nil) != (want != nil) {
			t.Errorf("%q: got %v, %v", list, got, err)
		}
	}
}

func missingRegistryPlatforms(platforms []registryProviderPlatform, requiredPlatforms []string) []string {
	available := map[string]bool{}
	for _, platform := range platforms {
		available[platform.OS+"_"+platform.Arch] = true
	}
	var missing []string
	for _, platform := range requiredPlatforms {
		if !available[platform] {
			missing = append(missing, platform)
		}
	}
	return missing
}
