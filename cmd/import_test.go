// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/spf13/pflag"
	"github.com/zclconf/go-cty/cty"
)

type testProvider struct {
	terraformutils.Provider
	name     string
	services map[string]terraformutils.ServiceGenerator
}

func (p *testProvider) Init(_ []string) error              { return nil }
func (p *testProvider) InitService(_ string, _ bool) error { return nil }
func (p *testProvider) GetName() string                    { return p.name }
func (p *testProvider) GetConfig() cty.Value               { return cty.EmptyObjectVal }
func (p *testProvider) GetBasicConfig() cty.Value          { return cty.EmptyObjectVal }
func (p *testProvider) GetSupportedService() map[string]terraformutils.ServiceGenerator {
	return p.services
}
func (p *testProvider) GenerateFiles()                                         {}
func (p *testProvider) GetProviderData(_ ...string) map[string]interface{}     { return nil }
func (p *testProvider) GenerateOutputPath() error                              { return nil }
func (p *testProvider) GetResourceConnections() map[string]map[string][]string { return nil }

type validatingTestProvider struct {
	testProvider
	err       error
	resources []string
}

type initializationTrackingProvider struct {
	testProvider
	initCalled bool
}

type providerFilterValidationTestProvider struct {
	testProvider
	filterErr          error
	validated          bool
	validatedInput     []string
	validatedResources []string
	initCalled         bool
}

func (p *providerFilterValidationTestProvider) ValidateFilters(filters, resources []string) error {
	p.validated = true
	p.validatedInput = append([]string(nil), filters...)
	p.validatedResources = append([]string(nil), resources...)
	return p.filterErr
}

func (p *providerFilterValidationTestProvider) Init(_ []string) error {
	p.initCalled = true
	return nil
}

func (p *initializationTrackingProvider) Init(_ []string) error {
	p.initCalled = true
	return nil
}

func (p *validatingTestProvider) ValidateImport(resources []string) error {
	p.resources = append([]string(nil), resources...)
	return p.err
}

func TestPath(t *testing.T) {
	tests := []struct {
		name    string
		pattern string
		prov    string
		svc     string
		output  string
		want    string
	}{
		{"default pattern", DefaultPathPattern, "aws", "vpc", "generated", "generated/aws/vpc/"},
		{"no service", "{output}/{provider}/", "gcp", "", "out", "out/gcp/"},
		{"custom pattern", "{provider}-{service}", "azure", "rg", "", "azure-rg"},
		{"empty all", "{output}/{provider}/{service}/", "", "", "", "///"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := Path(tc.pattern, tc.prov, tc.svc, tc.output); got != tc.want {
				t.Errorf("Path(%q, %q, %q, %q) = %q, want %q", tc.pattern, tc.prov, tc.svc, tc.output, got, tc.want)
			}
		})
	}
}

func TestProviderServices(t *testing.T) {
	tests := []struct {
		name     string
		services map[string]terraformutils.ServiceGenerator
		want     []string
	}{
		{"sorted services", map[string]terraformutils.ServiceGenerator{
			"vpc": &terraformutils.Service{},
			"ec2": &terraformutils.Service{},
			"s3":  &terraformutils.Service{},
		}, []string{"ec2", "s3", "vpc"}},
		{"empty", map[string]terraformutils.ServiceGenerator{}, nil},
		{"single", map[string]terraformutils.ServiceGenerator{
			"vpc": &terraformutils.Service{},
		}, []string{"vpc"}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			prov := &testProvider{name: "test", services: tc.services}
			got, err := discoverServices(prov)
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != len(tc.want) {
				t.Fatalf("providerServices() len = %d, want %d", len(got), len(tc.want))
			}
			for i, s := range tc.want {
				if got[i] != s {
					t.Errorf("providerServices()[%d] = %q, want %q", i, got[i], s)
				}
			}
		})
	}
}

func TestReplayFailureWritesReport(t *testing.T) {
	run := &importRun{}
	root := newCmdRoot(run)
	dir := t.TempDir()
	path := filepath.Join(dir, "report.json")
	root.SetArgs([]string{"import", "plan", filepath.Join(dir, "missing.json"), "--report", path})
	if err := root.Execute(); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("replay error = %v", err)
	}
	if err := run.finish(); err != nil {
		t.Fatal(err)
	}
	if run.report == nil || run.report.Summary().ServicesFailed != 1 {
		t.Fatal("missing replay failure")
	}
	assertMode(t, path, 0o600)
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 {
		t.Fatalf("unexpected report artifacts: %v, %v", entries, err)
	}
}

func TestImportReportScope(t *testing.T) {
	first, second := &importRun{}, &importRun{}
	dir := t.TempDir()
	for _, tc := range []struct {
		run  *importRun
		file string
	}{{first, "first.json"}, {second, "second.json"}} {
		root := newCmdRoot(tc.run)
		if err := root.PersistentFlags().Set("report", filepath.Join(dir, tc.file)); err != nil {
			t.Fatal(err)
		}
	}
	failure := errors.New("rejected selection")
	for _, run := range []*importRun{first, first, second} {
		provider := &providerFilterValidationTestProvider{filterErr: failure}
		err := Import(provider, ImportOptions{run: run, Filter: []string{"bad"}, Resources: []string{"example"}}, nil)
		if !errors.Is(err, failure) {
			t.Fatalf("expected filter error: %v", err)
		}
	}
	if first.report.EventCount() != 2 || second.report.EventCount() != 1 {
		t.Fatal("reports did not isolate command scopes")
	}
	if err := first.finish(); err != nil {
		t.Fatal(err)
	}
	assertMode(t, filepath.Join(dir, "first.json"), 0o600)
	path := filepath.Join(dir, "second.json")
	if err := os.WriteFile(path, []byte("prior state"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := second.finish(); !errors.Is(err, os.ErrExist) {
		t.Fatalf("expected existing destination error: %v", err)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "prior state" {
		t.Fatalf("report modified existing file: %v", err)
	}
}

func TestValidateImport(t *testing.T) {
	resources := []string{"service"}
	if err := validateImport(&testProvider{}, resources); err != nil {
		t.Fatalf("expected provider without validator to pass, got %v", err)
	}

	wantErr := errors.New("validation failed")
	provider := &validatingTestProvider{err: wantErr}
	if err := validateImport(provider, resources); !errors.Is(err, wantErr) {
		t.Fatalf("expected validation error %v, got %v", wantErr, err)
	}
	if !reflect.DeepEqual(provider.resources, resources) {
		t.Fatalf("expected validator resources %v, got %v", resources, provider.resources)
	}
}

func TestImportRejectsInvalidFilterBeforeProviderInitialization(t *testing.T) {
	provider := &initializationTrackingProvider{
		testProvider: testProvider{name: "filter-validation-test"},
	}

	err := Import(provider, ImportOptions{
		Resources: []string{"service"},
		Filter:    []string{"valid=id", "Type=service;Name=id;Value="},
	}, nil)
	if err == nil {
		t.Fatal("Import() error = nil, want invalid filter error")
	}
	if provider.initCalled {
		t.Fatal("provider.Init() called for invalid filters")
	}
}

func TestImportUsesProviderFilterValidationBeforeInitialization(t *testing.T) {
	wantErr := errors.New("provider-specific filter validation failed")
	filter := "acls=User:O'Connor|*|Write|Allow|Topic|orders;archive|Literal"
	provider := &providerFilterValidationTestProvider{
		testProvider: testProvider{name: "provider-filter-validation-test"},
		filterErr:    wantErr,
	}

	resources := []string{"acls"}
	err := Import(provider, ImportOptions{Resources: resources, Filter: []string{filter}}, nil)
	if !errors.Is(err, wantErr) {
		t.Fatalf("Import() error = %v, want %v", err, wantErr)
	}
	if !provider.validated {
		t.Fatal("provider-specific filter validator was not called")
	}
	if !reflect.DeepEqual(provider.validatedInput, []string{filter}) {
		t.Fatalf("validated filters = %#v, want %#v", provider.validatedInput, []string{filter})
	}
	if !reflect.DeepEqual(provider.validatedResources, resources) {
		t.Fatalf("validated resources = %#v, want %#v", provider.validatedResources, resources)
	}
	if provider.initCalled {
		t.Fatal("provider.Init() called after provider-specific filter validation failed")
	}
}

func TestImportAppliesExclusionsBeforeProviderFilterValidation(t *testing.T) {
	wantErr := errors.New("stop after validation")
	provider := &providerFilterValidationTestProvider{
		testProvider: testProvider{
			name: "provider-filter-validation-test",
			services: map[string]terraformutils.ServiceGenerator{
				"acls":   &terraformutils.Service{},
				"topics": &terraformutils.Service{},
			},
		},
		filterErr: wantErr,
	}

	err := Import(provider, ImportOptions{
		Resources: []string{"*"},
		Excludes:  []string{"acls"},
		Filter:    []string{"Name=id;Value=orders"},
	}, nil)
	if !errors.Is(err, wantErr) {
		t.Fatalf("Import() error = %v, want %v", err, wantErr)
	}
	if !reflect.DeepEqual(provider.validatedResources, []string{"topics"}) {
		t.Fatalf("validated resources = %#v, want %#v", provider.validatedResources, []string{"topics"})
	}
	if provider.initCalled {
		t.Fatal("provider.Init() called after provider-specific filter validation failed")
	}
}

func TestBaseProviderFlags(t *testing.T) {
	flags := pflag.NewFlagSet("test", pflag.ContinueOnError)
	options := &ImportOptions{}
	baseProviderFlags(flags, options, "", "")

	wantFlags := []struct {
		name     string
		short    string
		defValue string
	}{
		{"connect", "c", "true"},
		{"compact", "C", "false"},
		{"resources", "r", "[]"},
		{"excludes", "x", "[]"},
		{"path-pattern", "p", DefaultPathPattern},
		{"path-output", "o", DefaultPathOutput},
		{"state", "s", DefaultState},
		{"bucket", "b", ""},
		{"filter", "f", "[]"},
		{"verbose", "v", "false"},
		{"no-sort", "S", "false"},
		{"output", "O", "hcl"},
		{"retry-number", "n", "5"},
		{"retry-sleep-ms", "m", "300"},
	}

	for _, wf := range wantFlags {
		t.Run(wf.name, func(t *testing.T) {
			f := flags.Lookup(wf.name)
			if f == nil {
				t.Fatalf("flag %q not registered", wf.name)
			}
			if f.Shorthand != wf.short {
				t.Errorf("flag %q shorthand = %q, want %q", wf.name, f.Shorthand, wf.short)
			}
			if f.DefValue != wf.defValue {
				t.Errorf("flag %q default = %q, want %q", wf.name, f.DefValue, wf.defValue)
			}
		})
	}
}

type failingCatalogProvider struct {
	providerFilterValidationTestProvider
	err error
}

func (p *failingCatalogProvider) SupportedServiceNames() ([]string, error) {
	return nil, p.err
}

func TestDiscoveryFailureIsNotAnEmptyCatalog(t *testing.T) {
	provider := &failingCatalogProvider{err: errors.New("discovery unavailable")}
	cmd := listCmd(provider)
	cmd.SetArgs([]string{})
	if err := cmd.Execute(); !errors.Is(err, provider.err) {
		t.Fatalf("list error = %v, want discovery error", err)
	}
	options := ImportOptions{Resources: []string{"*"}}
	if _, _, err := initOptionsAndWrapper(provider, options, nil); !errors.Is(err, provider.err) {
		t.Fatalf("wildcard import error = %v, want discovery error", err)
	}
	if err := validateImportFilters(provider, nil, options.Resources, nil); !errors.Is(err, provider.err) || provider.validated {
		t.Fatalf("filter validation error = %v, validated = %t, want discovery error before validation", err, provider.validated)
	}
}

func TestListCmd(t *testing.T) {
	prov := &testProvider{
		name: "test",
		services: map[string]terraformutils.ServiceGenerator{
			"vpc": &terraformutils.Service{},
			"ec2": &terraformutils.Service{},
		},
	}
	cmd := listCmd(prov)

	if cmd.Use != "list" {
		t.Errorf("Use = %q, want %q", cmd.Use, "list")
	}
	cmd.SetArgs([]string{})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("listCmd.Execute() error: %v", err)
	}
}

func TestPlanReplayCoversAllImportProviders(t *testing.T) {
	generators := providerGenerators()
	if len(generators) == 0 {
		t.Fatal("providerGenerators() is empty")
	}

	importers := providerImporterSubcommands()
	if len(generators) != len(importers) {
		t.Errorf("providerGenerators has %d entries but providerImporterSubcommands has %d; "+
			"every importer needs a matching generator for plan replay",
			len(generators), len(importers))
	}

	importerNames := map[string]bool{}
	matchedGenerators := map[string]bool{}
	for name, genFn := range generators {
		t.Run("generator/"+name, func(t *testing.T) {
			prov := genFn()
			if got := prov.GetName(); got != name {
				t.Errorf("generator map key %q does not match GetName() %q", name, got)
			}
		})
	}

	for _, fn := range importers {
		options := ImportOptions{}
		cmd := fn(options)
		name := cmd.Use
		t.Run("importer/"+name, func(t *testing.T) {
			if importerNames[name] {
				t.Errorf("duplicate import subcommand %q", name)
			}
			importerNames[name] = true
			providerName := planReplayProviderName(name)
			if _, ok := generators[providerName]; !ok {
				t.Errorf("import subcommand %q maps to missing provider generator %q for plan replay", name, providerName)
			}
			matchedGenerators[providerName] = true
		})
	}
	for name := range generators {
		if !matchedGenerators[name] {
			t.Errorf("provider generator %q has no import subcommand", name)
		}
	}
}

func planReplayProviderName(importCommand string) string {
	switch importCommand {
	case "azure":
		return "azurerm"
	default:
		return importCommand
	}
}
