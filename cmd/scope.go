// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"
)

// Include the active target, not just the entire --regions or --projects list.
// Never use the complete argument vector: it may contain credentials.
func (plan *ImportPlan) scopeTarget() []string {
	arg := func(index int) string {
		if index < len(plan.Args) {
			return plan.Args[index]
		}
		return ""
	}
	switch plan.Provider {
	case "github", "gitlab":
		// Mirror the defaults without importing unselected provider SDKs.
		endpoint := strings.TrimSuffix(arg(2), "/")
		if (plan.Provider == "github" && endpoint == "https://api.github.com") ||
			(plan.Provider == "gitlab" && endpoint == "https://gitlab.com/api/v4") {
			endpoint = ""
		}
		return []string{arg(0), endpoint} // owner/group and API URL, not token
	case "grafana":
		return []string{arg(0), arg(1)} // endpoint and organization
	case "google", "google-beta":
		return []string{arg(0), arg(1)} // region and project
	case "panos", "yandex", "openstack", "tencentcloud":
		return []string{arg(0)}
	case "keycloak":
		return []string{arg(0), arg(1), arg(4), arg(9)} // server, base path, auth realm, target realm
	case "opsgenie":
		if host := arg(1); host != "" && host != "api.opsgenie.com" {
			return []string{host}
		}
	}
	return nil
}

// Plan the whole fan-out before importing the first scope. A custom pattern
// that discards the distinguishing component cannot safely serve two targets.
func scopePaths(options ImportOptions, provider string, targets []string, pattern func(string) string) ([]string, error) {
	if len(targets) == 0 {
		return nil, fmt.Errorf("%s: at least one import target is required", provider)
	}
	paths := make([]string, len(targets))
	seen := make(map[string]bool, len(targets))
	for i, target := range targets {
		if !fs.ValidPath(target) || target == "." || strings.TrimSpace(target) != target || strings.ContainsAny(target, `\{}:`) || (provider != "gitlab" && strings.Contains(target, "/")) {
			return nil, fmt.Errorf("%s: invalid import target at position %d", provider, i+1)
		}
		paths[i] = pattern(target)
		dir := filepath.Clean(Path(paths[i], provider, "terraformer", options.PathOutput))
		if seen[dir] {
			return nil, fmt.Errorf("%s: multiple targets share an output path; use separate destinations", provider)
		}
		seen[dir] = true
	}
	return paths, nil
}
