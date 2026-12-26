// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"cmp"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// The discovery adapters accept these public targets from the environment.
// Saved plans must carry the original value, not resolve it again on replay.
func (plan *ImportPlan) missingTarget() (int, string) {
	switch plan.Provider {
	case "newrelic":
		if len(plan.Args) < 2 || plan.Args[1] == "" {
			return 1, "NEW_RELIC_ACCOUNT_ID"
		}
		if len(plan.Args) < 3 || plan.Args[2] == "" {
			return 2, "NEW_RELIC_REGION"
		}
	case "octopusdeploy":
		if len(plan.Args) == 0 || plan.Args[0] == "" {
			return 0, "OCTOPUS_CLI_SERVER"
		}
	}
	return -1, ""
}

func (plan *ImportPlan) pinDiscoveryTarget() {
	if plan.Provider == "newrelic" {
		// Unlike the account, the region has a default.
		plan.setArg(2, plan.newRelicRegion())
	}
	if index, key := plan.missingTarget(); key != "" {
		plan.setArg(index, os.Getenv(key))
	}
}

// setArg replaces the slice, which the caller's inventory still shares.
func (plan *ImportPlan) setArg(index int, value string) {
	args := make([]string, max(len(plan.Args), index+1))
	copy(args, plan.Args)
	args[index] = value
	plan.Args = args
}

// newRelicRegion mirrors the adapter's default, case folding and alias without
// importing its SDK. The adapter has already rejected unknown regions.
func (plan *ImportPlan) newRelicRegion() string {
	region := ""
	if len(plan.Args) > 2 {
		region = plan.Args[2]
	}
	if region == "" && plan.Version == "" {
		region = os.Getenv("NEW_RELIC_REGION")
	}
	region = strings.ToUpper(cmp.Or(region, "US"))
	if region == "FEDRAMP" {
		return "GOV"
	}
	return region
}

// Direct imports bypass savedPlanArgs. Reject unsafe destinations before
// discovery and before publishing an inventory supplied by a Go caller.
func (plan *ImportPlan) withPublicTarget(provider string) (*ImportPlan, error) {
	switch provider {
	case "ibm", "kafka", "newrelic", "octopusdeploy":
		// In-memory inventories can omit the enclosing provider. Use the
		// adapter for both validation and ownership without changing the caller.
		if plan.Provider == "" && plan.Version == "" {
			scoped := *plan
			scoped.Provider = provider
			plan = &scoped
		}
		if plan.Provider != provider {
			return nil, fmt.Errorf("inventory provider does not match the initialized provider %q", provider)
		}
		if (provider == "kafka" || provider == "octopusdeploy") && len(plan.scopeTarget()) == 0 {
			return nil, fmt.Errorf("%s: specify a public target without userinfo, queries or fragments", provider)
		}
	}
	return plan, nil
}

// Include the active target, not just the entire --regions or --projects list.
// Never use the complete argument vector: it may contain credentials.
func (plan *ImportPlan) scopeTarget() []string {
	arg := func(index int) string {
		if index < len(plan.Args) && plan.Args[index] != "" {
			return plan.Args[index]
		}
		if i, key := plan.missingTarget(); i == index && plan.Version == "" {
			return os.Getenv(key)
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
	case "panos":
		// A vsys name repeats on every firewall, so v1 adds a hashed endpoint.
		// V2 combines the endpoint and location in a single argument.
		if endpoint := arg(1); endpoint != "" {
			return []string{arg(0), endpoint}
		}
		return []string{arg(0)}
	case "yandex", "openstack", "tencentcloud":
		return []string{arg(0)}
	case "ibm":
		vpc := 2
		if len(plan.Args) == 4 {
			vpc = 3 // legacy commands had a CIS argument before VPC
		}
		return []string{arg(0), cmp.Or(arg(1), "us-south"), arg(vpc)}
	case "kafka":
		// The CLI encodes environment defaults and flags into a single JSON
		// argument. Direct callers can also use the adapter's env defaults.
		var config struct {
			BootstrapServers []string
			SASLTokenURL     string
		}
		if plan.Version == "" {
			config.BootstrapServers = kafkaEnvBrokers()
			config.SASLTokenURL = cmp.Or(os.Getenv("KAFKA_SASL_TOKEN_URL"), os.Getenv("TOKEN_URL"))
		}
		if raw := arg(0); raw != "" && json.Unmarshal([]byte(raw), &config) != nil {
			return nil
		}
		if validateKafkaEndpoints(config.BootstrapServers, config.SASLTokenURL) != nil {
			return nil
		}
		slices.Sort(config.BootstrapServers)
		return slices.Compact(config.BootstrapServers)
	case "keycloak":
		return []string{arg(0), arg(1), arg(4), arg(9)} // server, base path, auth realm, target realm
	case "newrelic":
		account := arg(1)
		if id, err := strconv.Atoi(account); err == nil {
			account = strconv.Itoa(id)
		}
		return []string{account, plan.newRelicRegion()}
	case "octopusdeploy":
		if server := arg(0); strings.TrimSpace(server) != "" && !strings.ContainsAny(server, "@?#") {
			return []string{server}
		}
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
