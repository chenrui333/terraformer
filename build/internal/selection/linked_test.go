// SPDX-License-Identifier: Apache-2.0

package selection

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// One import of these packages, at any depth, adds megabytes to every binary
// that has it. The providers read the few fields that they need instead.
var unlinked = map[string]string{
	"k8s.io/api":   "all types of all Kubernetes API versions, 15 MiB; use providers/kubernetes/cluster",
	"helm.sh/helm": "Helm's SDK imports every Kubernetes client; use decodeReleaseMetadata in providers/helm",
	"github.com/Azure/azure-sdk-for-go/sdk/resourcemanager/datafactory":            "5 MiB of activity and connector types; use listItems in providers/azure/data_factory.go",
	"github.com/Azure/azure-sdk-for-go/sdk/storage/azblob":                         "Apache Arrow and a second JSON library, 2 MiB; use blobClient in providers/azure",
	"github.com/aws/aws-sdk-go-v2/service/neptune":                                 "1 MiB with the other two; its API is the one of RDS",
	"github.com/aws/aws-sdk-go-v2/service/docdb":                                   "1 MiB with the other two; its API is the one of RDS",
	"github.com/aws/aws-sdk-go-v2/service/elasticsearchservice":                    "1 MiB with the other two; the OpenSearch client lists its domains",
	"github.com/hashicorp/hcl/v2/json":                                             "0.15 MiB in every binary; use jsonBlocks in terraformutils/terraformoutput",
	"github.com/chenrui333/terraformer/terraformutils/tfcompat/internal/tfplugin5": "0.1 MiB in every binary; tfplugin6 reads both protocols, see pluginClient in providerproto",
}

func TestLargePackagesStayUnlinked(t *testing.T) {
	for _, platform := range []string{"darwin/amd64", "darwin/arm64", "linux/amd64", "linux/arm64", "windows/amd64", "windows/arm64"} {
		t.Run(platform, func(t *testing.T) {
			t.Parallel()
			system, arch, _ := strings.Cut(platform, "/")
			checkUnlinked(t, "GOOS="+system, "GOARCH="+arch, "CGO_ENABLED=0")
		})
	}
}

func checkUnlinked(t *testing.T, platform ...string) {
	t.Helper()
	list := exec.Command("go", "list", "-deps", "-tags="+ReleaseTags, ".")
	list.Dir = filepath.Join("..", "..", "..")
	list.Env = append(os.Environ(), platform...)
	var problems strings.Builder
	list.Stderr = &problems
	out, err := list.Output()
	if err != nil {
		t.Fatalf("%v: %s", err, problems.String())
	}
	packages := strings.Fields(string(out))
	if len(packages) < 1000 {
		t.Fatalf("the binary with all providers has only %d packages", len(packages))
	}
	for tree, reason := range unlinked {
		for _, name := range packages {
			if within(name, tree) {
				t.Errorf("%s is linked again: %s. Find the importer with go list -deps -f '{{.ImportPath}}: {{.Imports}}' .", name, reason)
				break
			}
		}
	}
}

// The HCL module has the same scanner, and every full binary links it anyway.
func TestReleaseTagsLeaveOutTheScannerCopy(t *testing.T) {
	list := exec.Command("go", "list", "-tags="+ReleaseTags, "-f", "{{.GoFiles}}", "./internal/hcltoken")
	list.Dir = filepath.Join("..", "..", "..")
	out, err := list.Output()
	if err != nil {
		t.Fatal(err)
	}
	if files := string(out); strings.Contains(files, "scan_tokens.go") || !strings.Contains(files, "module.go") {
		t.Errorf("a release links %s", files)
	}
}

// within reports a package, or one in a directory below it.
func within(name, tree string) bool { return name == tree || strings.HasPrefix(name, tree+"/") }

func TestUnlinkedPackagesMatchWholeNames(t *testing.T) {
	const services = "github.com/aws/aws-sdk-go-v2/service/"
	for name, want := range map[string]bool{
		services + "neptune": true, services + "neptune/types": true, services + "docdb/internal/endpoints": true,
		services + "neptunegraph": false, services + "neptunedata/types": false, services + "docdbelastic": false,
		"k8s.io/api/core/v1": true, "k8s.io/apimachinery/pkg/api/errors": false, "helm.sh/helm/v4/pkg/release/v1": true,
	} {
		found := false
		for tree := range unlinked {
			found = found || within(name, tree)
		}
		if found != want {
			t.Errorf("%s: rejected = %t, want %t", name, found, want)
		}
	}
}
