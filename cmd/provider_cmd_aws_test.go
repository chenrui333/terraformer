//go:build !tfm_select || tfm_aws

// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
	"github.com/chenrui333/terraformer/terraformutils/terraformoutput"
)

func TestAWSWildcardMatchesExplicitScopes(t *testing.T) {
	options := ImportOptions{
		Resources:   []string{"iam", "*", "*"},
		Excludes:    []string{"cloudfront", "cloudfront", "sqs"},
		Regions:     []string{"us-east-1", "us-west-2", "us-east-1"},
		PathPattern: DefaultPathPattern,
		Plan:        true,
	}
	got, err := planAWSImports(options)
	if err != nil {
		t.Fatal(err)
	}

	options.Resources = providerServices(newAWSProvider())
	want, err := planAWSImports(options)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatal("wildcard and explicit catalog produced different import scopes")
	}

	byService := make(map[string][]string)
	for _, scope := range got {
		for _, service := range scope.options.Resources {
			byService[service] = append(byService[service], scope.args[0])
		}
	}
	_, restricted := newAWSProvider().(serviceSelectionValidator)
	for service, regions := range map[string][]string{
		"iam":            {"aws-global"},
		"notifications":  {"us-east-1"},
		"chatbot":        {"us-west-2"},
		"networkmanager": {"us-east-1"},
		"sns":            {"us-east-1", "us-west-2"},
		"cloudfront":     nil,
		"sqs":            nil,
		"*":              nil,
	} {
		if restricted && (service == "notifications" || service == "chatbot" || service == "networkmanager") {
			regions = nil
		}
		if !slices.Equal(byService[service], regions) {
			t.Errorf("%s routed to %q, want %q", service, byService[service], regions)
		}
	}
}

// An empty selection starts no scope. That is not a complete import.
func TestAWSChecksNeedASelection(t *testing.T) {
	report := filepath.Join(t.TempDir(), "outcome.json")
	for _, tc := range []struct {
		flags []string
		fails bool
	}{
		{nil, false},
		{[]string{"--report=" + report}, false},
		{[]string{"--strict"}, true},
		{[]string{"--report=" + report, "--report-format=outcome"}, true},
	} {
		for _, command := range []string{"import", "plan"} {
			run := &importRun{}
			root := newCmdRoot(run)
			root.SetArgs(append([]string{command, "aws", "--resources=vpc", "--excludes=vpc", "--regions=us-east-1"}, tc.flags...))
			if err := run.end(root.Execute()); (err != nil) != tc.fails || err != nil && !strings.Contains(err.Error(), "select no service") {
				t.Errorf("%s %v: %v", command, tc.flags, err)
			}
			_ = os.Remove(report) // A command refuses to replace a report.
		}
	}
	run := &importRun{strict: true}
	list, _, err := newCmdRoot(run).Find([]string{"import", "aws", "list"})
	if err != nil || list.Name() != "list" {
		t.Fatalf("found %v, %v", list, err)
	}
	if err := run.checkStarted(list); err != nil {
		t.Errorf("list: %v", err)
	}
}

func TestAWSRejectsRetiredSelectorsBeforeRouting(t *testing.T) {
	if _, err := planAWSImports(ImportOptions{Resources: []string{"*", "chimesdkvoice_voice_profile_domain"}}); err == nil || !strings.Contains(err.Error(), "aws_chimesdkvoice_voice_profile_domain") {
		t.Fatalf("wildcard hid retired Voice Analytics selector: %v", err)
	}
	for _, tc := range []struct {
		service, filter, want string
	}{
		{"connect", "aws_connect_bot_association=private-id", "aws_connect_bot_association"},
		{"*", "Type=connect_bot_association;Name=id;Value=private-id", "aws_connect_bot_association"},
		{"lexv2models", "lex_bot=private-id", "lex"},
		{"lex", "", "lex"},
		{"chimesdkvoice", "aws_chimesdkvoice_voice_profile_domain=private-id", "aws_chimesdkvoice_voice_profile_domain"},
		{"*", "Type=chimesdkvoice_voice_profile_domain;Name=id;Value=private-id", "aws_chimesdkvoice_voice_profile_domain"},
		{"aws_chimesdkvoice_voice_profile_domain", "", "aws_chimesdkvoice_voice_profile_domain"},
	} {
		options := ImportOptions{
			Resources: []string{"iam", tc.service}, Regions: []string{"us-west-2"}, PathPattern: DefaultPathPattern,
		}
		if tc.filter != "" {
			options.Filter = []string{tc.filter}
		}
		if scopes, err := planAWSImports(options); err == nil || !strings.Contains(err.Error(), tc.want) ||
			strings.Contains(err.Error(), "private-id") || len(scopes) != 0 {
			t.Errorf("expected safe retirement error before routing %s, got %d scopes and %v", tc.service, len(scopes), err)
		}
	}

	scopes, err := planAWSImports(ImportOptions{
		Resources: []string{"lex", "lexv2models"}, Excludes: []string{"lex"}, Filter: []string{"aws_lexv2models_bot=bot-id"},
	})
	if err != nil || len(scopes) != 1 || !slices.Equal(scopes[0].options.Resources, []string{"lexv2models"}) {
		t.Fatalf("expected only Lex V2 after exclusions, got %v, %v", scopes, err)
	}
}

func TestAWSSingleScopeSelection(t *testing.T) {
	for _, tt := range []struct {
		name      string
		resources []string
		regions   []string
		excludes  []string
		want      []string
		region    string
	}{
		{"implicit", []string{"iam", "sns", "iam"}, nil, nil, []string{"iam", "sns"}, ""},
		{"global", []string{"iam", "iam"}, []string{"us-west-2"}, nil, []string{"iam"}, "aws-global"},
		{"fixed", []string{"notifications"}, []string{"us-west-2"}, nil, []string{"notifications"}, "us-east-1"},
		{"excluded global", []string{"iam", "sns", "sns"}, []string{"us-west-2", "us-west-2"}, []string{"iam"}, []string{"sns"}, "us-west-2"},
		{"excluded all", []string{"iam"}, []string{"us-east-1"}, []string{"iam"}, nil, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			scopes, err := planAWSImports(ImportOptions{
				Resources: tt.resources, Regions: tt.regions, Excludes: tt.excludes,
				Profile: "prod", PathPattern: "{output}/shared",
			})
			if err != nil {
				t.Fatal(err)
			}
			if tt.want == nil {
				if len(scopes) != 0 {
					t.Fatalf("planned %d scopes after excluding all services", len(scopes))
				}
				return
			}
			if len(scopes) != 1 {
				t.Fatalf("planned %d scopes, want one", len(scopes))
			}
			assertStringSlice(t, scopes[0].args, []string{tt.region, "prod"})
			assertStringSlice(t, scopes[0].options.Resources, tt.want)
			if got := scopes[0].options.PathPattern; got != "{output}/shared" {
				t.Fatalf("single scope moved to %q", got)
			}
		})
	}
}

func TestAWSPlansReplayWithoutOverwriting(t *testing.T) {
	for _, key := range []string{"AWS_SDK_LOAD_CONFIG", "AWS_REGION", "AWS_DEFAULT_REGION", "AWS_PROFILE", "AWS_DEFAULT_PROFILE"} {
		t.Setenv(key, "")
	}
	for _, pattern := range []string{DefaultPathPattern, "{output}/{provider}", "{output}/custom/"} {
		t.Run(pattern, func(t *testing.T) {
			options := ImportOptions{
				Resources: []string{"iam", "notifications", "chatbot", "networkmanager", "sns"},
				Regions:   []string{"us-west-2"}, Profile: "prod", Plan: true,
				PathPattern: pattern, PathOutput: t.TempDir(), Output: "hcl",
			}
			scopes, err := planAWSImports(options)
			if err != nil {
				t.Fatal(err)
			}
			if len(scopes) != len(options.Resources) {
				t.Fatalf("got %d scopes, want one per routing group", len(scopes))
			}
			for _, scope := range scopes {
				base := &outputTestProvider{testProvider{name: "aws"}}
				mapping := terraformutils.NewProvidersMapping(verifiedTestProvider{base, strings.Repeat("a", 64)})
				mapping.AddService(scope.options.Resources[0], &terraformutils.Service{})
				if err := importFromPlan(mapping, scope.options, scope.args, importreport.New(), 0); err != nil {
					t.Fatal(err)
				}
			}

			// Load only after all writes, so truncating an earlier plan fails the test.
			states := make(map[string]bool)
			for _, scope := range scopes {
				dir := Path(scope.options.PathPattern, "aws", "terraformer", options.PathOutput)
				plan, err := LoadPlanfile(filepath.Join(dir, "plan.json"))
				if err != nil {
					t.Fatal(err)
				}
				assertStringSlice(t, plan.Args, scope.args)
				if plan.VerifiedScope != strings.Repeat("a", 64) {
					t.Fatal("lost verified discovery scope")
				}
				assertStringSlice(t, plan.Options.Regions, scope.args[:1])
				assertStringSlice(t, plan.Options.Resources, scope.options.Resources)
				provider := newAWSProvider()
				if err := provider.Init(plan.Args); err != nil {
					t.Fatal(err)
				}
				if validator, ok := provider.(serviceSelectionValidator); ok && validator.ValidateServiceSelection(plan.Options.Resources[0]) != nil {
					if err := ImportFromPlan(provider, plan); err == nil || !strings.Contains(err.Error(), "-aws-core") {
						t.Fatalf("expected unsupported saved service refusal, got %v", err)
					}
					continue
				}
				if err := ImportFromPlan(provider, plan); err != nil {
					t.Fatal(err)
				}
				dir = Path(plan.Options.PathPattern, "aws", plan.Options.Resources[0], options.PathOutput)
				state := filepath.Join(dir, "terraform.tfstate")
				if states[state] {
					t.Fatalf("replay overwrote %s", state)
				}
				states[state] = true
				if _, err := os.Stat(state); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

func TestAWSBucketKeysSeparateScopes(t *testing.T) {
	options := ImportOptions{
		Resources: []string{"iam", "notifications", "chatbot", "networkmanager", "vpc", "subnet"},
		Regions:   []string{"us-east-1", "us-west-2"}, PathPattern: "shared",
		State: "bucket", Bucket: "gs://test",
	}
	scopes, err := planAWSImports(options)
	if err != nil {
		t.Fatal(err)
	}
	keys := make(map[string]bool)
	for _, scope := range scopes {
		dir := Path(scope.options.PathPattern, "aws", scope.options.Resources[0], "")
		key := terraformoutput.BucketState{Name: options.Bucket}.BucketPrefix(dir) + "/default.tfstate"
		if keys[key] {
			t.Fatalf("overlapping bucket key %q", key)
		}
		keys[key] = true
	}
	if len(keys) != 6 || !keys["shared/us-east-1/default.tfstate"] || !keys["shared/us-west-2/default.tfstate"] {
		t.Fatalf("unexpected state destinations: %v", keys)
	}
}

func TestAWSRejectsCollidingServicePathsBeforeInit(t *testing.T) {
	// Replaying this plan would write both global services to the same state.
	t.Setenv("AWS_SDK_LOAD_CONFIG", "must-not-initialize")
	cmd := newCmdAwsImporter(ImportOptions{Plan: true})
	cmd.SilenceErrors, cmd.SilenceUsage = true, true
	cmd.SetArgs([]string{
		"--resources=iam,cloudfront", "--regions=us-west-2",
		"--path-output=" + t.TempDir(), "--path-pattern={output}/{service}/../shared/",
	})
	if err := cmd.Execute(); err == nil || !strings.Contains(err.Error(), "collision") {
		t.Fatalf("expected an output collision before AWS initialization, got %v", err)
	}
}

func TestParseAndGroupResourcesIncludesChatbot(t *testing.T) {
	global, eastOnly, chatbot, regionalOnce, regional := parseAndGroupResources([]string{"iam", "notifications", "chatbot", "sns"})
	assertStringSlice(t, global, []string{"iam"})
	assertStringSlice(t, eastOnly, []string{"notifications"})
	assertStringSlice(t, chatbot, []string{"chatbot"})
	assertStringSlice(t, regionalOnce, nil)
	assertStringSlice(t, regional, []string{"sns"})
}

func TestParseAndGroupResourcesTreatsNetworkManagerAsRegionalOnce(t *testing.T) {
	global, eastOnly, chatbot, regionalOnce, regional := parseAndGroupResources([]string{"networkmanager", "sns"})
	assertStringSlice(t, global, nil)
	assertStringSlice(t, eastOnly, nil)
	assertStringSlice(t, chatbot, nil)
	assertStringSlice(t, regionalOnce, []string{"networkmanager"})
	assertStringSlice(t, regional, []string{"sns"})
}

func TestChatbotImportRegionsDeduplicatesEffectiveRegions(t *testing.T) {
	got := chatbotImportRegions([]string{
		"us-east-1",
		"eu-central-1",
		"us-west-2",
		"eu-west-1",
		"ap-southeast-1",
		"us-east-2",
		"ap-south-1",
	})
	want := []string{"us-west-2", "eu-west-1", "ap-southeast-1", "us-east-2"}
	assertStringSlice(t, got, want)
}

func TestChatbotPathPattern(t *testing.T) {
	tests := []struct {
		name string
		path string
		want string
	}{
		{name: "shared provider path", path: "{output}/{provider}/", want: "{output}/{provider}/{service}/"},
		{name: "service path unchanged", path: "{output}/{provider}/{service}/", want: "{output}/{provider}/{service}/"},
		{name: "no provider trailing slash", path: "{output}/aws/", want: "{output}/aws/{service}/"},
		{name: "no provider no trailing slash", path: "{output}/aws", want: "{output}/aws/{service}/"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := chatbotPathPattern(tt.path); got != tt.want {
				t.Fatalf("chatbotPathPattern(%q) = %q, want %q", tt.path, got, tt.want)
			}
		})
	}
}

func assertStringSlice(t *testing.T, got, want []string) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("slice = %#v, want %#v", got, want)
	}
}
