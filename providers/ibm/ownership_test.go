// SPDX-License-Identifier: Apache-2.0

package ibm

import (
	"fmt"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"testing"

	"github.com/IBM/continuous-delivery-go-sdk/v2/cdtektonpipelinev2"
	"github.com/IBM/go-sdk-core/v5/core"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

func TestPolicyOwnershipAcrossSelectors(t *testing.T) {
	const ref = "${ibm_cd_toolchain.tfer--example.id}"
	var iam IAMGenerator
	var tools ToolchainGenerator
	var provider IBMProvider
	for _, other := range []bool{false, true} {
		iam.Resources = []terraformutils.Resource{iam.loadAuthPolicies("shared")}
		if other {
			iam.Resources = append(iam.Resources, iam.loadAuthPolicies("unrelated"))
		}
		if err := iam.finishInventory(); err != nil {
			t.Fatal(err)
		}
		got := provider.PostProcessImportResources(map[string][]terraformutils.Resource{
			"ibm_iam":          iam.Resources,
			"ibm_cd_toolchain": {tools.loadToolchain("example-id", "example"), tools.loadAuthPolicies("shared", ref)},
		})
		want := []importreport.Skip{{Reason: importreport.ReasonDuplicate, Type: "ibm_iam_authorization_policy", Objects: 1}}
		if dropped := provider.DroppedDuplicates(); len(dropped) != 1 || !slices.Equal(dropped["ibm_iam"], want) {
			t.Errorf("reported %v, want %v", dropped, want)
		}
		if policies, ok := got["ibm_iam"]; !ok || !other && len(policies) != 0 || other && (len(policies) != 1 || policies[0].InstanceState.ID != "unrelated") {
			t.Fatalf("duplicate policy ownership: IAM retained %v", resourceIDs(policies))
		}
		policies := got["ibm_cd_toolchain"]
		if len(policies) != 2 || policies[1].InstanceState.ID != "shared" || policies[1].AdditionalFields["source_resource_instance_id"] != ref {
			t.Fatalf("lost toolchain-specific policy: %v", policies)
		}
	}
}

func TestFilteredToolchainPolicyOwnership(t *testing.T) {
	var provider IBMProvider
	var iam IAMGenerator
	for _, includeIAM := range []bool{false, true} {
		var tools ToolchainGenerator
		tools.Resources = []terraformutils.Resource{
			tools.loadToolchain("A", "kept"),
			tools.loadToolchain("B", "removed"),
			tools.loadAuthPolicies("shared", "${ibm_cd_toolchain.tfer--removed.id}"),
		}
		if err := tools.ParseFilters([]string{"Type=cd_toolchain;Name=id;Value=A"}); err != nil {
			t.Fatal(err)
		}
		tools.InitialCleanup()
		tools.PostRefreshCleanup()
		requireResources(t, tools.Resources, "ibm_cd_toolchain A", "ibm_iam_authorization_policy shared")
		services := map[string][]terraformutils.Resource{"ibm_cd_toolchain": tools.Resources}
		if includeIAM {
			services["ibm_iam"] = []terraformutils.Resource{iam.loadAuthPolicies("shared")}
		}
		got := provider.PostProcessImportResources(services)
		requireResources(t, got["ibm_cd_toolchain"], "ibm_cd_toolchain A")
		// The filter excludes the policy with its toolchain. It is not lost.
		if filtered := provider.DroppedByFilters(); filtered["ibm_cd_toolchain"]["ibm_iam_authorization_policy"] != 1 || len(filtered) != 1 {
			t.Errorf("filtered %v", filtered)
		}
		if includeIAM {
			requireResources(t, got["ibm_iam"], "ibm_iam_authorization_policy shared")
			if _, linked := got["ibm_iam"][0].AdditionalFields["source_resource_instance_id"]; linked {
				t.Fatal("kept a reference to the removed toolchain")
			}
		} else if _, exists := got["ibm_iam"]; exists {
			t.Fatal("introduced an unselected IAM service")
		}
	}
}

func TestFilteredInstanceDependency(t *testing.T) {
	var cos COSGenerator
	var kp KPGenerator
	var provider IBMProvider
	kp.Resources = []terraformutils.Resource{
		kp.loadKP("kp-id", "shared"),
		kp.loadkPKeys("key-crn", "key", []string{parentID("ibm_resource_instance", "kp-id")}),
	}
	if err := kp.finishInventory(); err != nil {
		t.Fatal(err)
	}
	if err := kp.ParseFilters([]string{"Type=resource_instance;Name=id;Value=cos-id"}); err != nil {
		t.Fatal(err)
	}
	kp.InitialCleanup()
	kp.PostRefreshCleanup()
	requireResources(t, kp.Resources, "ibm_kms_key key-crn")
	kp.Resources[0].Item = map[string]interface{}{"instance_id": "kp-guid", "depends_on": kp.Resources[0].AdditionalFields["depends_on"]}
	got := provider.PostProcessImportResources(map[string][]terraformutils.Resource{
		"ibm_cos": {cos.loadCOS("cos-id", "shared")},
		"ibm_kp":  kp.Resources,
	})
	requireResources(t, got["ibm_kp"], "ibm_kms_key key-crn")
	key := got["ibm_kp"][0]
	for _, fields := range []map[string]interface{}{key.AdditionalFields, key.Item} {
		if deps, ok := fields["depends_on"]; ok {
			t.Fatalf("filtered key still depends on another selector: %v", deps)
		}
	}
	if key.Item["instance_id"] != "kp-guid" {
		t.Fatalf("lost literal Key Protect instance ID: %v", key.Item)
	}
}

func TestCatalogLogicalGroupCount(t *testing.T) {
	// The pinned Bluemix SDK's COS example counts distinct top-level groups,
	// but repeats a group wrapper for each matching service under it.
	server := newPageServer(t, map[string]http.HandlerFunc{
		"/api/v1/": jsonResponse(`{"count":1,"resource_count":1,"resources":[
			{"id":"object-storage-group","kind":"group","children":[{"kind":"iaas","name":"cloud-object-storage","id":"legacy"}]},
			{"id":"object-storage-group","kind":"group","children":[{"kind":"service","name":"cloud-object-storage","id":"modern"}]}
		]}`),
		"/v2/resource_instances": func(w http.ResponseWriter, r *http.Request) {
			jsonResponse(fmt.Sprintf(`{"resources":[{"id":%q}]}`, r.URL.Query().Get("resource_id")))(w, r)
		},
	})
	t.Setenv("IBMCLOUD_RESOURCE_CATALOG_API_ENDPOINT", server.URL)
	t.Setenv("IBMCLOUD_RESOURCE_CONTROLLER_API_ENDPOINT", server.URL)
	got, err := serviceInstances(newIAMSession(t, nil), "cloud-object-storage")
	if err != nil || len(got) != 2 || got[0].ID != "legacy" || got[1].ID != "modern" {
		t.Fatalf("logical group lost child services: %v, %v", got, err)
	}
}

// A definition can only be created after the tool that connects its repository.
func TestPipelineDefinitionDependsOnItsRepository(t *testing.T) {
	const repository = "https://github.com/example/service"
	var g ToolchainGenerator
	for _, toolchain := range []string{"other", "toolchain"} {
		tool := g.loadTool("ibm_cd_toolchain_tool_githubconsolidated", toolchain+"/repo", "github_"+toolchain, "")
		tool.InstanceState.Attributes["toolchain_id"] = toolchain
		tool.Item = map[string]interface{}{"parameters": []interface{}{map[string]interface{}{"repo_url": repository}}}
		g.Resources = append(g.Resources, tool)
	}
	ref := toolRef{id: "toolchain/pipeline"}
	definitions := g.loadDefinitions(ref, "${ibm_cd_toolchain_tool_pipeline.x.tool_id}", []cdtektonpipelinev2.Definition{{ID: core.StringPtr("a")}, {ID: core.StringPtr("b")}})
	for i, url := range []string{repository, "https://github.com/example/unknown"} {
		definitions[i].Item = maps.Clone(definitions[i].AdditionalFields)
		definitions[i].Item["source"] = []interface{}{map[string]interface{}{"properties": []interface{}{map[string]interface{}{"url": url}}}}
	}
	g.Resources = append(g.Resources, definitions...)
	if err := g.PostConvertHook(); err != nil {
		t.Fatal(err)
	}
	for i, want := range []any{[]string{"ibm_cd_toolchain_tool_githubconsolidated.tfer--github_toolchain"}, nil} {
		definition := g.Resources[2+i]
		if got := definition.Item["depends_on"]; !reflect.DeepEqual(got, want) {
			t.Errorf("definition %d depends on %v, want %v", i, got, want)
		}
		if _, leaked := definition.Item["toolchain_id_actual"]; leaked || definition.InstanceState.ID != []string{"pipeline/a", "pipeline/b"}[i] {
			t.Errorf("unexpected definition %+v", definition)
		}
	}
}
