// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"
	"testing"
)

func TestScopePaths(t *testing.T) {
	options := ImportOptions{PathOutput: t.TempDir()}
	path := func(target string) string { return "{output}/{provider}/" + target + "/{service}" }
	if _, err := scopePaths(options, "gitlab", []string{"org/subgroup"}, path); err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{"", ".", "../outside", `a\b`, "{service}", "a/./b", "x:y"} {
		if _, err := scopePaths(options, "gitlab", []string{"first", target}, path); err == nil {
			t.Errorf("accepted unsafe target %q", target)
		}
	}
	if _, err := scopePaths(options, "panos", []string{"one", "two"}, func(string) string { return "{output}" }); err == nil || !strings.Contains(err.Error(), "share an output path") {
		t.Fatalf("collapsed scope: %v", err)
	}
}

func TestOwnershipUsesEffectiveTargets(t *testing.T) {
	for _, tc := range []struct{ provider, defaultURL string }{
		{"github", "https://api.github.com/"},
		{"gitlab", "https://gitlab.com/api/v4/"},
	} {
		plan := ImportPlan{Provider: tc.provider, Args: []string{"team", "", ""}}
		defaultOwner := plan.outputOwner()
		plan.Args[1], plan.Args[2] = "rotated", tc.defaultURL
		if plan.outputOwner() != defaultOwner {
			t.Fatalf("%s default or credential rotation changed owner", tc.provider)
		}
		plan.Args[2] = "https://example.net/"
		if plan.outputOwner() == defaultOwner {
			t.Fatalf("%s custom host not isolated", tc.provider)
		}
	}
	for _, tc := range []struct{ provider, first, second string }{
		{"grafana", "1", "2"},
		{"keycloak", "/auth", "/tenant"},
		{"opsgenie", "", "api.eu.opsgenie.com"},
	} {
		plan := ImportPlan{Provider: tc.provider, Args: []string{"", tc.first}}
		owner := plan.outputOwner()
		plan.Args[1] = tc.second
		if plan.outputOwner() == owner {
			t.Fatalf("%s scope change was ignored", tc.provider)
		}
	}
}

func TestPublicTargetOwnership(t *testing.T) {
	t.Setenv("NEW_RELIC_ACCOUNT_ID", "999")
	t.Setenv("NEW_RELIC_REGION", "")
	t.Setenv("OCTOPUS_CLI_SERVER", "https://other.example")
	t.Setenv("KAFKA_BOOTSTRAP_SERVERS", "other:9092")
	t.Setenv("KAFKA_SASL_TOKEN_URL", "")
	t.Setenv("TOKEN_URL", "")
	for _, tc := range []struct {
		provider string
		first    []string
		same     []string
		other    [][]string
	}{
		{
			"ibm", []string{"group", "", "unused-cis", "vpc"}, []string{"group", "us-south", "vpc"},
			[][]string{{"other", "", "vpc"}, {"group", "eu-de", "vpc"}, {"group", "", "other"}, {"group", "", "unused-cis", "other"}},
		},
		{
			"kafka", []string{`{"BootstrapServers":["a:9092","b:9092"],"KafkaVersion":"2.7.0","Timeout":30,"SASLPassword":"old","ClientKey":"key"}`},
			[]string{`{"BootstrapServers":["b:9092","a:9092"],"KafkaVersion":"2.7.0","Timeout":30,"SASLPassword":"new","SASLUsername":"other"}`},
			[][]string{{`{"BootstrapServers":["a:9092","c:9092"],"KafkaVersion":"2.7.0","Timeout":30}`}},
		},
		{
			"newrelic", []string{"old", "123", ""}, []string{"new", "0123", "us"},
			[][]string{{"old", "456", ""}, {"old", "123", "EU"}},
		},
		{
			"octopusdeploy", []string{"https://one.example", "old"}, []string{"https://one.example", "new"},
			[][]string{{"https://two.example", "old"}},
		},
	} {
		t.Run(tc.provider, func(t *testing.T) {
			provider, plan, dir := replayFixture(t)
			provider.name = tc.provider
			plan.Provider, plan.Args = tc.provider, tc.first
			plan.ImportedResource["svc"][0].Provider = tc.provider
			owner := plan.outputOwner()
			if err := ExportPlanFile(plan, dir, "plan.json"); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(dir, "plan.json")
			saved, err := LoadPlanfile(path)
			if err != nil {
				t.Fatal(err)
			}
			plan.Args = tc.same
			if saved.outputOwner() != owner || plan.outputOwner() != owner {
				t.Fatal("saved replay or credential rotation changed the target")
			}
			if err := ImportFromPlan(provider, saved); err != nil {
				t.Fatal(err)
			}
			state := filepath.Join(plan.Options.PathOutput, tc.provider, "svc", "terraform.tfstate")
			before, stateBefore := savedFile(t, path), savedFile(t, state)
			plan.ImportedResource["svc"][0].InstanceState.ID = "second"
			for i, args := range tc.other {
				plan.Args = args
				if err := ExportPlanFile(plan, dir, "plan.json"); err == nil || !strings.Contains(err.Error(), "different import scope") {
					t.Errorf("target change %d: expected a scope conflict, got %v", i, err)
				}
				if err := ImportFromPlan(provider, plan); err == nil || !strings.Contains(err.Error(), "different import scope") {
					t.Errorf("target change %d: expected a module scope conflict, got %v", i, err)
				}
				if !bytes.Equal(before, savedFile(t, path)) || !bytes.Equal(stateBefore, savedFile(t, state)) {
					t.Fatal("same-sized replacement changed the saved inventory or state")
				}
			}
		})
	}
}

func TestSavedEnvironmentTarget(t *testing.T) {
	for _, tc := range []struct {
		provider, key, first, second string
		args                         []string
		index                        int
	}{
		{"newrelic", "NEW_RELIC_ACCOUNT_ID", "123", "456", []string{"old", "", "EU"}, 1},
		{"newrelic", "NEW_RELIC_REGION", "EU", "US", []string{"old", "123", ""}, 2},
		{"octopusdeploy", "OCTOPUS_CLI_SERVER", "https://one.example", "https://two.example", []string{"", "old"}, 0},
	} {
		t.Run(tc.provider, func(t *testing.T) {
			t.Setenv(tc.key, tc.first)
			_, plan, dir := replayFixture(t)
			plan.Provider, plan.Args = tc.provider, tc.args
			plan.ImportedResource["svc"][0].Provider = tc.provider
			owner := plan.outputOwner()
			if err := ExportPlanFile(plan, dir, "plan.json"); err != nil {
				t.Fatal(err)
			}
			t.Setenv(tc.key, tc.second)
			saved, err := LoadPlanfile(filepath.Join(dir, "plan.json"))
			if err != nil {
				t.Fatal(err)
			}
			if saved.Args[tc.index] != tc.first || saved.outputOwner() != owner || plan.outputOwner() == owner {
				t.Fatal("environment change retargeted a saved inventory or failed to isolate fresh discovery")
			}
			provider := &replayArgsProvider{testProvider: testProvider{name: tc.provider}}
			err = initSavedProvider(provider, saved.Args)
			if tc.provider == "octopusdeploy" {
				if err == nil || !strings.Contains(err.Error(), tc.key) {
					t.Fatalf("untrusted server on replay: %v", err)
				}
			} else if err != nil || provider.args[tc.index] != tc.first {
				t.Fatalf("replay lost the discovery account: %v", err)
			}
			if err := ExportPlanFile(plan, dir, "plan.json"); err == nil || !strings.Contains(err.Error(), "different import scope") {
				t.Fatalf("changed environment replaced the plan: %v", err)
			}
			saved.Args[tc.index] = ""
			if _, err := LoadPlanfile(writeReplayPlan(t, *saved)); err == nil || !strings.Contains(err.Error(), "regenerate") {
				t.Fatalf("ambiguous legacy target: %v", err)
			}
		})
	}
}

func TestKafkaEnvironmentTarget(t *testing.T) {
	t.Setenv("KAFKA_BOOTSTRAP_SERVERS", "a:9092, b:9092")
	t.Setenv("KAFKA_SASL_TOKEN_URL", "")
	t.Setenv("TOKEN_URL", "")
	_, plan, dir := replayFixture(t)
	plan.Provider = "kafka"
	plan.ImportedResource["svc"][0].Provider = plan.Provider
	owner := plan.outputOwner()
	plan.Args = []string{`{"KafkaVersion":"2.7.0","Timeout":30}`}
	if err := ExportPlanFile(plan, dir, "plan.json"); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KAFKA_BOOTSTRAP_SERVERS", "a:9092, c:9092")
	saved, err := LoadPlanfile(filepath.Join(dir, "plan.json"))
	if err != nil {
		t.Fatal(err)
	}
	if saved.outputOwner() != owner || plan.outputOwner() == owner {
		t.Fatal("Kafka replay did not preserve discovery brokers")
	}
	if err := ExportPlanFile(plan, dir, "plan.json"); err == nil || !strings.Contains(err.Error(), "different import scope") {
		t.Fatalf("changed bootstrap servers replaced the plan: %v", err)
	}
}

func TestOctopusRejectsCredentialedEnvironmentTarget(t *testing.T) {
	t.Setenv("OCTOPUS_CLI_SERVER", "https://user:discovery-only@example.org")
	_, plan, dir := replayFixture(t)
	plan.Provider, plan.Args = "octopusdeploy", []string{"", ""}
	plan.ImportedResource["svc"][0].Provider = plan.Provider
	if err := ExportPlanFile(plan, dir, "plan.json"); err == nil || strings.Contains(err.Error(), "discovery-only") {
		t.Fatal("expected a redacted export error")
	}
}

func TestUnsafeDirectTargets(t *testing.T) {
	t.Setenv("OCTOPUS_CLI_SERVER", "https://user:discovery-only@example.org")
	t.Setenv("KAFKA_BOOTSTRAP_SERVERS", "user:discovery-only@broker:9092")
	t.Setenv("KAFKA_SASL_TOKEN_URL", "")
	t.Setenv("TOKEN_URL", "https://oauth.example#discovery-only")
	for _, tc := range []struct {
		provider string
		args     []string
	}{
		{"octopusdeploy", []string{"", ""}},
		{"octopusdeploy", []string{"https://example.org?token=discovery-only", ""}},
		{"octopusdeploy", []string{"https://example.org#discovery-only", ""}},
		{"kafka", nil},
		{"kafka", []string{`{"BootstrapServers":["public:9092","discovery-only@other:9092"],"SASLTokenURL":""}`}},
		{"kafka", []string{`{"BootstrapServers":["broker:9092"]}`}},
		{"kafka", []string{`{"BootstrapServers":["broker:9092"],"SASLTokenURL":"https://user:discovery-only@oauth.example"}`}},
		{"kafka", []string{`{"BootstrapServers":["broker:9092"],"SASLTokenURL":"https://oauth.example?key=discovery-only"}`}},
	} {
		t.Run(tc.provider, func(t *testing.T) {
			_, plan, _ := replayFixture(t)
			plan.Provider, plan.Args = tc.provider, tc.args
			plan.ImportedResource["svc"][0].Provider = tc.provider
			provider := &initializationTrackingProvider{testProvider: testProvider{name: tc.provider}}
			for _, err := range []error{Import(provider, plan.Options, plan.Args), ImportFromPlan(provider, plan)} {
				if err == nil || !strings.Contains(err.Error(), "public target") || strings.Contains(err.Error(), "discovery-only") {
					t.Fatal("expected a redacted target error before discovery and publication")
				}
			}
			if provider.initCalled {
				t.Fatal("unsafe target reached provider initialization")
			}
		})
	}
}

func TestImplicitPublicTargetProvider(t *testing.T) {
	t.Setenv("KAFKA_BOOTSTRAP_SERVERS", "")
	t.Setenv("KAFKA_SASL_TOKEN_URL", "https://oauth.example")
	t.Setenv("TOKEN_URL", "https://oauth.example?key=discovery-only")
	for _, tc := range []struct {
		provider      string
		first, second []string
	}{
		{"ibm", []string{"group", "", "one"}, []string{"group", "", "two"}},
		{"newrelic", []string{"", "123", "US"}, []string{"", "456", "US"}},
		{"octopusdeploy", []string{"https://one.example"}, []string{"https://two.example"}},
		{"kafka", []string{`{"BootstrapServers":["a:9092"]}`}, []string{`{"BootstrapServers":["b:9092"]}`}},
	} {
		t.Run(tc.provider, func(t *testing.T) {
			provider, plan, _ := replayFixture(t)
			provider.name = tc.provider
			plan.ImportedResource["svc"][0].Provider = tc.provider
			plan.Provider, plan.Args = "", tc.first
			if err := ImportFromPlan(provider, plan); err != nil {
				t.Fatal(err)
			}
			if plan.Provider != "" {
				t.Fatal("publication changed caller's provider")
			}
			plan.Provider = tc.provider
			if err := ImportFromPlan(provider, plan); err != nil {
				t.Fatalf("explicit provider changed owner: %v", err)
			}
			plan.Provider, plan.Args = "", tc.second
			if err := ImportFromPlan(provider, plan); err == nil || !strings.Contains(err.Error(), "different import scope") {
				t.Fatalf("implicit provider lost target isolation: %v", err)
			}
			plan.Provider = "sample"
			plan.ImportedResource["svc"][0].Provider = "sample"
			if err := ImportFromPlan(provider, plan); err == nil || !strings.Contains(err.Error(), "does not match") {
				t.Fatalf("provider mismatch: %v", err)
			}
		})
	}
}

type verifiedTestProvider struct {
	*outputTestProvider
	scope string
}

func (p verifiedTestProvider) VerifiedImportScope(context.Context) (string, error) {
	return p.scope, nil
}

func TestUnboundReplay(t *testing.T) {
	for _, name := range []string{"aws", "kubernetes", "helm"} {
		t.Run(name, func(t *testing.T) {
			_, plan, _ := replayFixture(t)
			plan.Provider = name
			plan.ImportedResource["svc"][0].Provider = name
			for _, value := range []string{"", strings.Repeat("x", 64), "short"} {
				plan.VerifiedScope = value
				if err := ExportPlanFile(plan, t.TempDir(), "plan.json"); err == nil || !strings.Contains(err.Error(), "fresh destination") {
					t.Fatalf("accepted unbound inventory: %v", err)
				}
			}
		})
	}
}

func TestUnboundSelectorReplayRefusesAdoption(t *testing.T) {
	base, plan, _ := replayFixture(t)
	provider := verifiedTestProvider{base, strings.Repeat("a", 64)}
	plan.decoded = true
	if err := publishPlan(provider, plan); err == nil || !strings.Contains(err.Error(), "fresh destination") {
		t.Fatalf("unbound plan adopted today's target: %v", err)
	}
	plan.VerifiedScope = strings.Repeat("b", 64)
	if err := publishPlan(provider, plan); err != nil {
		t.Fatal(err)
	}
	if plan.VerifiedScope != strings.Repeat("b", 64) {
		t.Fatal("replay replaced the saved target")
	}
}

func TestEffectiveAccountReplacement(t *testing.T) {
	base, plan, _ := replayFixture(t)
	base.name, plan.Provider = "aws", "aws"
	plan.Options.Profile = "same"
	plan.Options.Regions = []string{"us-east-1"}
	plan.Args = []string{"us-east-1", "same"}
	plan.ImportedResource["svc"][0].Provider = "aws"
	account := verifiedTestProvider{base, strings.Repeat("a", 64)}
	if err := ImportFromPlan(account, plan); err != nil {
		t.Fatal(err)
	}
	state := filepath.Join(plan.Options.PathOutput, "aws", "svc", "terraform.tfstate")
	before := savedFile(t, state)
	account.scope = strings.Repeat("b", 64)
	plan.ImportedResource["svc"][0].InstanceState.ID = "other"
	if err := ImportFromPlan(account, plan); err == nil || !strings.Contains(err.Error(), "different import scope") {
		t.Fatalf("same profile allowed a different account: %v", err)
	}
	if !bytes.Equal(before, savedFile(t, state)) {
		t.Fatal("account changed existing state")
	}
}

func TestCrossOwnerReplacement(t *testing.T) {
	provider, plan, _ := replayFixture(t)
	provider.name = "github"
	plan.Provider = "github"
	plan.ImportedResource["svc"][0].Provider = "github"
	plan.Args = []string{"first", "", "https://github.example/"}
	dir := filepath.Join(plan.Options.PathOutput, "github", "svc")
	if err := ImportFromPlan(provider, plan); err != nil {
		t.Fatal(err)
	}
	state := filepath.Join(dir, "terraform.tfstate")
	before := savedFile(t, state)
	plan.Args[0] = "second"
	plan.ImportedResource["svc"][0].InstanceState.ID = "second-id"
	if err := ImportFromPlan(provider, plan); err == nil || !strings.Contains(err.Error(), "different import scope") {
		t.Fatalf("different owner replaced existing module: %v", err)
	}
	if !bytes.Equal(before, savedFile(t, state)) {
		t.Fatal("different owner changed state")
	}
}
