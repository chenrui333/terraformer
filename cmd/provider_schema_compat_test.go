// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
)

// Use a schema exported by Terraform, not Registry doc slugs: the latter can
// describe removed resources, data sources, or several different IAM types.
func TestProviderSchemaCompatibility(t *testing.T) {
	filename := os.Getenv("TERRAFORMER_PROVIDER_SCHEMA")
	if filename == "" {
		t.Skip("set TERRAFORMER_PROVIDER_SCHEMA to the absolute path of a terraform providers schema -json export")
	}
	dir, err := os.OpenRoot(filepath.Dir(filename))
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	data, err := dir.ReadFile(filepath.Base(filename))
	if err != nil {
		t.Fatal(err)
	}
	if err := checkProviderSchemas(data, registryAuditProviderSources(), os.DirFS("../docs")); err != nil {
		t.Fatal(err)
	}
}

func checkProviderSchemas(data []byte, sources map[string]string, docs fs.FS) error {
	var schema struct {
		Providers map[string]struct {
			Resources map[string]struct {
				Block *struct{} `json:"block"`
			} `json:"resource_schemas"`
		} `json:"provider_schemas"`
	}
	if err := json.Unmarshal(data, &schema); err != nil {
		return fmt.Errorf("decode Terraform provider schemas: %w", err)
	}
	if len(schema.Providers) == 0 {
		return errors.New("no provider_schemas in Terraform export")
	}

	var problems []error
	for _, address := range slices.Sorted(maps.Keys(schema.Providers)) {
		name := strings.ToLower(path.Base(address))
		source, ok := sources[name]
		if !ok || !strings.EqualFold(address, "registry.terraform.io/"+source) {
			problems = append(problems, fmt.Errorf("%s is not a registered source in this build", address))
			continue
		}
		doc := providerGuide(name)
		markdown, err := fs.ReadFile(docs, doc+".md")
		if err != nil {
			problems = append(problems, err)
			continue
		}
		declared := documentedProviderResources(name, string(markdown))
		if len(declared) == 0 {
			problems = append(problems, fmt.Errorf("docs/%s.md: no managed resource declarations found", doc))
			continue
		}
		for _, resource := range declared {
			if schema.Providers[address].Resources[resource].Block == nil {
				problems = append(problems, fmt.Errorf("docs/%s.md: %s has no managed resource schema for %s", doc, address, resource))
			}
		}
	}
	return errors.Join(problems...)
}

var (
	// Service lists use nested bullets, flat lists, or a linked type after an arrow.
	resourceBullet = regexp.MustCompile("^([ \\t]*)(?:[*-]\\s+)+(?:`[^`]+` → )?\\[?`?([a-z][a-z0-9_]+)`?(?:$|\\]|\\s)")
	// Only the resource column of a service table, never the first column of a skip list.
	resourceColumn = regexp.MustCompile("^\\|\\s*`[^`]+`\\s*\\|\\s*([^|]+)\\|")
	resourceGroup  = regexp.MustCompile("^[*-] +[A-Za-z ]+: +(`.*)$")
	resourceList   = regexp.MustCompile("^`[a-z][a-z0-9_]+`(?:,\\s*`[a-z][a-z0-9_]+`)*$")
)

func providerGuide(name string) string {
	guide := map[string]string{
		"azurerm": "azure", "google": "gcp", "google-beta": "gcp", "ibm": "ibmcloud",
		"logzio": "logz", "newrelic": "relic", "octopusdeploy": "octopus", "xenorchestra": "xen",
	}[name]
	if guide == "" {
		return name
	}
	return guide
}

func documentedProviderResources(name, markdown string) []string {
	prefix := strings.TrimSuffix(name, "-beta") + "_"
	resources := map[string]struct{}{}
	var fence string
	var continued bool
	for line := range strings.Lines(markdown) {
		trimmed := strings.TrimSpace(line)
		continuation := continued && strings.HasPrefix(line, "  ")
		continued = false
		if fence != "" {
			if strings.HasPrefix(trimmed, fence) {
				fence = ""
			}
			continue
		}
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			fence = trimmed[:3]
			continue
		}
		// Only accept complete lists of code spans. Examples in explanatory
		// prose and the first (selector) column need not name managed types.
		var list string
		if match := resourceColumn.FindStringSubmatch(line); match != nil {
			list = strings.TrimSpace(match[1])
		} else if group := resourceGroup.FindStringSubmatch(trimmed); group != nil {
			list = group[1]
		} else if continuation {
			list = trimmed
		}
		if list != "" {
			values := strings.TrimSuffix(list, ",")
			if resourceList.MatchString(values) {
				continued = values != list
				for value := range strings.SplitSeq(values, ",") {
					name := strings.Trim(strings.TrimSpace(value), "`")
					if strings.HasPrefix(name, prefix) {
						resources[name] = struct{}{}
					}
				}
			}
			continue
		}
		var resource string
		if match := resourceBullet.FindStringSubmatch(line); match != nil {
			resource = match[2]
			nested := match[1] != ""
			switch {
			case name == "ibm" && !nested: // IBM service keys also start with ibm_.
				continue
			case name == "vault" && nested, name == "ionoscloud" && strings.HasPrefix(line, "* [`"), name == "helm" && resource == "release":
				resource = prefix + resource
			}
		}
		if strings.HasPrefix(resource, prefix) {
			resources[resource] = struct{}{}
		}
	}
	return slices.Sorted(maps.Keys(resources))
}

func TestDocumentedProviderResources(t *testing.T) {
	for _, tt := range []struct {
		name     string
		markdown string
		want     []string
	}{
		{
			name:     "okta",
			markdown: "* Apps: `okta_a`, `okta_b`,\n  `okta_c`\n| `okta_selector` | `okta_d`, `okta_e` |\n* Note: `okta_removed` is unsupported\n",
			want:     []string{"okta_a", "okta_b", "okta_c", "okta_d", "okta_e"},
		},
		{
			name:     "vault",
			markdown: "* `policy`\n    * `policy`\n* `generic_secret`\n    * `generic_secret`\n",
			want:     []string{"vault_generic_secret", "vault_policy"},
		},
		{
			name:     "ionoscloud",
			markdown: "* [`mongo_cluster`](https://example.org/resources/dbaas_mongo_cluster)\n",
			want:     []string{"ionoscloud_mongo_cluster"},
		},
		{
			name:     "helm",
			markdown: "* `release`\n\nFilter fields:\n* `name`\n* `namespace`\n",
			want:     []string{"helm_release"},
		},
		{
			name:     "ibm",
			markdown: "*   `ibm_cos`\n    * `ibm_cos_bucket`\n",
			want:     []string{"ibm_cos_bucket"},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := documentedProviderResources(tt.name, tt.markdown); !slices.Equal(got, tt.want) {
				t.Fatalf("documented resources = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestProviderSchemaDrift(t *testing.T) {
	docs := fstest.MapFS{
		"gcp.md": {Data: []byte("* `buckets`\n    * `google_storage_bucket`\n")},
		"xen.md": {Data: []byte("* `acl` → [`xenorchestra_acl`](example)\n")},
		"octopus.md": {Data: []byte("| `projects` | `octopusdeploy_project` | note |\n" +
			"| `octopusdeploy_feed` | removed |\n```\n* `octopusdeploy_account`\n```\n")},
		"aws.md": {Data: []byte("No resources listed.")},
	}
	sources := map[string]string{
		"google-beta": "hashicorp/google-beta", "octopusdeploy": "OctopusDeploy/octopusdeploy",
		"xenorchestra": "vatesfr/xenorchestra", "aws": "hashicorp/aws",
	}
	for _, tt := range []struct{ name, schema, want string }{
		{"published table and linked types", `{
			"registry.terraform.io/octopusdeploy/octopusdeploy":{"resource_schemas":{"octopusdeploy_project":{"block":{}}}},
			"registry.terraform.io/vatesfr/xenorchestra":{"resource_schemas":{"xenorchestra_acl":{"block":{}}}}
		}`, ""},
		{"wrong publisher", `{"registry.terraform.io/terra-farm/xenorchestra":{"resource_schemas":{"xenorchestra_acl":{"block":{}}}}}`, "not a registered source"},
		{"beta data source only", `{"registry.terraform.io/hashicorp/google-beta":{"data_source_schemas":{"google_storage_bucket":{"block":{}}}}}`, "no managed resource schema for google_storage_bucket"},
		{"null schema", `{"registry.terraform.io/vatesfr/xenorchestra":{"resource_schemas":{"xenorchestra_acl":null}}}`, "no managed resource schema for xenorchestra_acl"},
		{"empty inventory", `{"registry.terraform.io/hashicorp/aws":{}}`, "no managed resource declarations"},
		{"empty export", `{}`, "no provider_schemas"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			err := checkProviderSchemas([]byte(`{"provider_schemas":`+tt.schema+`}`), sources, docs)
			if tt.want == "" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("schema audit error = %v, want %q", err, tt.want)
			}
		})
	}
}
