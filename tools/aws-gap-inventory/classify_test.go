// SPDX-License-Identifier: Apache-2.0

package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strings"
	"testing"
)

const classifyFixtureRegistry = `package example

func (p *servicePackage) FrameworkResources(ctx context.Context) []*inttypes.ServicePackageFrameworkResource {
	return []*inttypes.ServicePackageFrameworkResource{
		{Factory: newPolicyResource, TypeName: "aws_example_policy"},
		{Factory: newTokenResource, TypeName: "aws_example_token"},
		{
			Factory: newTermResource, TypeName: "aws_example_term",
			Identity: inttypes.RegionalParameterizedIdentity(inttypes.StringIdentityAttribute("domain", true)),
			Import: inttypes.FrameworkImport{WrappedImport: true, ImportID: termImportID{}},
		},
	}
}

func (p *servicePackage) SDKResources(ctx context.Context) []*inttypes.ServicePackageSDKResource {
	return []*inttypes.ServicePackageSDKResource{
		{Factory: resourceThing, TypeName: "aws_example_thing"},
		{Factory: resourceThing, TypeName: "aws_example_thing_alias"},
		{Factory: resourceAttachment, TypeName: "aws_example_attachment"},
		{Factory: resourceDatabase, TypeName: "aws_example_database"},
		{Factory: resourceSetting, TypeName: "aws_example_setting"},
		{Factory: resourceBuild, TypeName: "aws_example_build"},
	}
}
`

const classifyFixtureSDK = `package example

const attrSource = "source"

func resourceThing() *schema.Resource {
	return &schema.Resource{
		CreateWithoutTimeout: resourceThingCreate,
		ReadWithoutTimeout: resourceThingRead,
		Importer: &schema.ResourceImporter{StateContext: schema.ImportStatePassthroughContext},
	}
}

func resourceThingCreate(d *schema.ResourceData, meta any) { d.SetId(aws.ToString(output.Id)) }

func resourceThingRead(d *schema.ResourceData, meta any) { setThing(d, output) }

func setThing(d *schema.ResourceData, output *thing) { d.Set(names.AttrName, output.Name) }

func resourceAttachment() *schema.Resource {
	return &schema.Resource{CreateWithoutTimeout: create, ReadWithoutTimeout: read}
}

func resourceDatabase() *schema.Resource {
	return &schema.Resource{
		CreateWithoutTimeout: create,
		ReadWithoutTimeout: resourceDatabaseRead,
		Importer: &schema.ResourceImporter{StateContext: schema.ImportStatePassthroughContext},
	}
}

func resourceDatabaseRead(d *schema.ResourceData, meta any) {
	d.Set("password", d.Get("password").(string))
}

func resourceSetting() *schema.Resource {
	return &schema.Resource{
		CreateWithoutTimeout: resourceSettingPut,
		ReadWithoutTimeout: read,
		Importer: &schema.ResourceImporter{StateContext: schema.ImportStatePassthroughContext},
	}
}

func resourceSettingPut(d *schema.ResourceData, meta any) { d.SetId(meta.(*conns.AWSClient).AccountID(ctx)) }

func resourceBuild() *schema.Resource {
	return &schema.Resource{
		CreateWithoutTimeout: create,
		ReadWithoutTimeout: resourceBuildRead,
		Importer: &schema.ResourceImporter{StateContext: schema.ImportStatePassthroughContext},
	}
}

func resourceBuildRead(d *schema.ResourceData, meta any) { d.Set(names.AttrName, output.Name) }
`

const classifyFixtureFramework = `package example

func newPolicyResource(context.Context) (resource.ResourceWithConfigure, error) { return &policyResource{}, nil }

type policyResource struct{ framework.WithImportByID }

func (r *policyResource) Read(ctx context.Context) {}

func newTokenResource(context.Context) (resource.ResourceWithConfigure, error) { return &tokenResource{}, nil }

type tokenResource struct{ framework.WithImportByID }

func (r *tokenResource) Read(ctx context.Context) {}

func newTermResource(context.Context) (resource.ResourceWithConfigure, error) { return &termResource{}, nil }

type termResource struct{ framework.WithImportByIdentity }

type termImportID struct{}

func (termImportID) Parse(id string) (string, map[string]any, error) {
	domain, term, found := strings.Cut(id, intflex.ResourceIdSeparator)
}
`

const classifyFixtureTests = `package example

func TestAccPolicy(t *testing.T) {
	resourceName := "aws_example_policy.test"
	step := resource.TestStep{
		ResourceName: resourceName, ImportState: true, ImportStateVerify: true,
		ImportStateVerifyIgnore: []string{names.AttrPolicy},
	}
}

func TestAccToken(t *testing.T) {
	resourceName := "aws_example_token.test"
	step := resource.TestStep{
		ResourceName: resourceName, ImportState: true, ImportStateVerify: true,
		ImportStateVerifyIgnore: []string{"trust_password"},
	}
}

func TestAccBuild(t *testing.T) {
	resourceName := "aws_example_build.test"
	step := resource.TestStep{
		ResourceName: resourceName, ImportState: true, ImportStateVerify: true,
		ImportStateVerifyIgnore: []string{"source.0.key"},
	}
}
`

const classifyFixtureSchema = `{"provider_schemas": {"registry.terraform.io/hashicorp/aws": {"resource_schemas": {
	"aws_example_policy": {"block": {"attributes": {"policy": {"required": true}}}},
	"aws_example_token": {"block": {"attributes": {"trust_password": {"required": true}}}},
	"aws_example_term": {"block": {"attributes": {"domain": {"required": true}}}},
	"aws_example_thing": {"block": {"attributes": {"name": {"required": true}}}},
	"aws_example_thing_alias": {"block": {"attributes": {"name": {"required": true}}}},
	"aws_example_attachment": {"block": {}},
	"aws_example_database": {"block": {"attributes": {"password": {"required": true, "sensitive": true}}}},
	"aws_example_setting": {"block": {}},
	"aws_example_build": {"block": {
		"attributes": {"name": {"required": true}},
		"block_types": {
			"source": {"min_items": 1, "block": {"attributes": {"key": {"required": true}}}},
			"optional": {"block": {"attributes": {"secret": {"required": true, "sensitive": true}}}}
		}
	}}
}}}}`

func classifyFixture(t *testing.T, implemented ...string) *classifier {
	t.Helper()
	root := t.TempDir()
	service := filepath.Join(root, "internal", "service", "example")
	writeFile(t, filepath.Join(root, "names", "attr_consts_gen.go"), "package names\n\nconst (\n\tAttrName = \"name\"\n\tAttrPolicy = \"policy\"\n)\n")
	writeFile(t, filepath.Join(service, "service_package_gen.go"), classifyFixtureRegistry)
	writeFile(t, filepath.Join(service, "sdk.go"), classifyFixtureSDK)
	writeFile(t, filepath.Join(service, "framework.go"), classifyFixtureFramework)
	writeFile(t, filepath.Join(service, "example_test.go"), classifyFixtureTests)
	writeFile(t, filepath.Join(root, "website", "docs", "r", "example_term.html.markdown"), "% terraform import aws_example_term.example domain,term,glossary\n")
	schema := filepath.Join(root, "schema.json")
	writeFile(t, schema, classifyFixtureSchema)
	owned := map[string]bool{}
	for _, resource := range implemented {
		owned[resource] = true
	}
	c, err := newClassifier(root, schema, owned)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestClassifyUsesProviderSourceFacts(t *testing.T) {
	c := classifyFixture(t, "aws_example_thing")
	tests := map[string]struct{ class, evidence string }{
		"aws_example_attachment":  {classNoImporter, "sdk.go:"},
		"aws_example_term":        {classImportFormat, "splits 2 components, documentation shows 3"},
		"aws_example_database":    {classSecret, "Read does not recover required password"},
		"aws_example_token":       {classSecret, "example_test.go:"},
		"aws_example_build":       {classUnreadable, "import test ignores required source.key"},
		"aws_example_setting":     {classSingleton, "account or region"},
		"aws_example_thing_alias": {classDuplicateOwner, "also implements aws_example_thing"},
		// A policy document is only ignored because AWS reorders its JSON.
		"aws_example_policy": {classLongTail, "import verified"},
	}
	for resource, want := range tests {
		t.Run(resource, func(t *testing.T) {
			got, err := c.classify(resource)
			if err != nil {
				t.Fatal(err)
			}
			if got.Class != want.class || !strings.Contains(got.Evidence, want.evidence) {
				t.Fatalf("classify() = %q %q, want %q containing %q", got.Class, got.Evidence, want.class, want.evidence)
			}
		})
	}
}

func TestClassifyReportsUntestedImporterWithLowConfidence(t *testing.T) {
	got, err := classifyFixture(t).classify("aws_example_thing")
	if err != nil {
		t.Fatal(err)
	}
	if got.Class != classLongTail || got.Confidence != confidenceLow {
		t.Fatalf("classify() = %#v, want a low-confidence candidate", got)
	}
}

func TestCommaPartsCountsImportIDComponents(t *testing.T) {
	tests := map[string]struct {
		body string
		want int
	}{
		"single cut":  {`a, b, found := strings.Cut(id, ",")`, 2},
		"chained cut": {`a, rest, _ := strings.Cut(id, ","); b, c, _ := strings.Cut(rest, ",")`, 3},
		"reused remainder": {
			`a, rest, _ := strings.Cut(id, ","); b, rest, _ := strings.Cut(rest, ","); c, d, _ := strings.Cut(rest, ",")`, 4,
		},
		"alternative branches": {`if x { a, b, _ = strings.Cut(id, ",") } else { c, d, _ = strings.Cut(id, ",") }`, 2},
		"other separator":      {`a, b, _ := strings.Cut(id, "/")`, 0},
		"loop":                 {`for rest != "" { a, rest, _ = strings.Cut(id, ",") }`, 0},
		"mixed split":          {`a, rest, _ := strings.Cut(id, ","); parts := strings.Split(rest, ",")`, 0},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			file, err := parser.ParseFile(token.NewFileSet(), "id.go", "package p\nfunc Parse(id string) { "+test.body+" }", 0)
			if err != nil {
				t.Fatal(err)
			}
			if got := (&sourcePackage{}).commaParts(file.Decls[0].(*ast.FuncDecl)); got != test.want {
				t.Fatalf("commaParts() = %d, want %d", got, test.want)
			}
		})
	}
}

func TestAuditReportsStaleExclusionsAndLimitedImports(t *testing.T) {
	findings, err := classifyFixture(t, "aws_example_build", "aws_example_policy").audit([]skipListEntry{
		{Resource: "aws_example_attachment", Status: "not-importable"},
		{Resource: "aws_example_thing", Status: "not-importable"},
		{Resource: "aws_example_database", Status: "secret-required"},
		{Resource: "aws_example_removed", Status: "unsupported"},
	})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, finding := range findings {
		got = append(got, finding.Resource+" "+finding.Class)
	}
	assertStrings(t, got, []string{
		"aws_example_build " + classUnreadable,
		"aws_example_thing stale-exclusion",
		"aws_example_removed stale-exclusion",
	})
}

func TestReviewedClassesDoNotConflict(t *testing.T) {
	entries := 0
	for _, group := range reviewedGroups {
		entries += len(strings.Fields(group.resources))
	}
	for _, names := range duplicateOwners {
		entries += len(strings.Fields(names))
	}
	if classes := reviewedClasses(); len(classes) != entries {
		t.Fatalf("reviewed %d types in %d entries; a type is listed twice", len(classes), entries)
	}
}

func TestRepositoryDocsMatchDetectedResources(t *testing.T) {
	root := filepath.Join("..", "..")
	inv, err := buildInventory(options{
		awsDir:       filepath.Join(root, "providers", "aws"),
		docsPath:     filepath.Join(root, "docs", "aws.md"),
		skipListPath: filepath.Join(root, "providers", "aws", "unsupported_resources.json"),
	})
	if err != nil {
		t.Fatal(err)
	}
	assertRecords(t, inv.DocsAudit.DocumentedButNotDetected, nil)
	assertRecords(t, inv.DocsAudit.DetectedButNotDocumented, nil)
	implemented := map[string]bool{}
	for _, record := range inv.TerraformerResources {
		implemented[record.Resource] = true
	}
	for _, skipped := range inv.SkippedResources {
		if implemented[skipped.Resource] {
			t.Errorf("%s is both implemented and excluded", skipped.Resource)
		}
	}
}
