// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/version"
)

func TestIonosCloudPlanSelectors(t *testing.T) {
	for _, tc := range []struct{ name, selected, group, resource, filter, want string }{
		{"removed selection", "dataplatform_cluster", "", "", "", "6.7.14 removed dataplatform_cluster"},
		{"old wildcard", "*", "dataplatform_node_pool", "", "", "6.7.14 removed dataplatform_node_pool"},
		{"renamed cluster group", "mongo_cluster", "mongo_cluster", "ionoscloud_dataplatform_cluster", "", "6.7.14 removed dataplatform_cluster"},
		{"renamed pool group", "k8s_node_pool", "k8s_node_pool", "ionoscloud_dataplatform_node_pool", "", "6.7.14 removed dataplatform_node_pool"},
		{"hidden user", "mongo_cluster", "mongo_cluster", "ionoscloud_mongo_user", "", "required MongoDB user password"},
		{"v2 row", "mongo_cluster", "mongo_cluster", "ionoscloud_mongo_cluster_v2", "", "initial password"},
		{"short filter", "mongo_cluster", "mongo_cluster", "", "mongo_user=private-value", "required MongoDB user password"},
		{"typed filter", "k8s_cluster", "k8s_cluster", "", "Type=ionoscloud_dataplatform_cluster;Name=id;Value=private-value", "6.7.14 removed dataplatform_cluster"},
		{"current cluster", "mongo_cluster", "mongo_cluster", "ionoscloud_mongo_cluster", "Type=ionoscloud_mongo_cluster;Name=location;Value=de/fra", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			plan := ImportPlan{
				Provider:         "ionoscloud",
				Options:          ImportOptions{Resources: []string{tc.selected}},
				ImportedResource: map[string][]terraformutils.Resource{tc.group: nil},
			}
			if tc.resource != "" {
				plan.ImportedResource[tc.group] = []terraformutils.Resource{terraformutils.NewSimpleResource("id", "item", tc.resource, plan.Provider, nil)}
			}
			if tc.filter != "" {
				plan.Options.Filter = []string{tc.filter}
			}
			for _, revision := range []string{"0.13.20", version.Version} {
				plan.Version = revision
				_, err := LoadPlanfile(writeReplayPlan(t, plan))
				if tc.want == "" && revision == version.Version {
					if err != nil {
						t.Fatal(err)
					}
					continue
				}
				want := tc.want
				if want == "" {
					want = "version did not match"
				}
				if err == nil || !strings.Contains(err.Error(), want) || !strings.Contains(err.Error(), "regenerate") || strings.Contains(err.Error(), "private-value") {
					t.Fatalf("%s: expected migration guidance mentioning %q without filter values, got %v", revision, want, err)
				}
			}
		})
	}
}
