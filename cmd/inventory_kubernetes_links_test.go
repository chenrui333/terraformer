//go:build !tfm_select || tfm_kubernetes

// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/internal/inventory"
)

func TestOfflineClusterSecretReferences(t *testing.T) {
	const list = `{"apiVersion":"v1","kind":"List","items":[
 {"apiVersion":"external-secrets.io/v1","kind":"ExternalSecret","metadata":{"name":"credentials","namespace":"shop"},"spec":{"secretStoreRef":{"kind":"ClusterSecretStore","name":"shared"},"data":[{"secretKey":"fixture-canary","remoteRef":{"key":"fixture-canary"}}],"target":{"name":"web","template":{"data":{"key":"fixture-canary"}}}}},
 {"apiVersion":"external-secrets.io/v1","kind":"ClusterSecretStore","metadata":{"name":"shared"},"spec":{"provider":{"aws":{"auth":{"jwt":{"serviceAccountRef":{"name":"reader","namespace":"eso"}},"secretRef":{"accessKeyIDSecretRef":{"name":"fixture-canary"}}}}}}},
 {"apiVersion":"external-secrets.io/v1","kind":"SecretStore","metadata":{"namespace":"shop","name":"local"},"spec":{"provider":{"aws":{"auth":{"jwt":{"serviceAccountRef":{"name":"local"}}}}}}},
 {"apiVersion":"external-secrets.io/v1","kind":"ExternalSecret","metadata":{"namespace":"shop","name":"other"},"spec":{"secretStoreRef":{"name":"local"},"target":{"creationPolicy":"None"}}}
 ]}`
	path := filepath.Join(t.TempDir(), "list.json")
	if err := os.WriteFile(path, []byte(list), 0600); err != nil {
		t.Fatal(err)
	}
	out, err := runClusterInventory(t, "--file", path)
	if err != nil || strings.Contains(out, "fixture-canary") {
		t.Fatal("secret metadata failed or exposed payload")
	}
	var report clusterReport
	if err := json.Unmarshal([]byte(out), &report); err != nil {
		t.Fatal(err)
	}
	want := map[string][]string{"credentials": {"cluster-secret-store:shared", "external-secrets:ExternalSecret", "target-secret:shop:web"}, "shared": {"external-secrets:ClusterSecretStore", "service-account:eso:reader"}, "local": {"external-secrets:SecretStore", "service-account:shop:local"}, "other": {"external-secrets:ExternalSecret", "secret-store:shop:local"}}
	for _, row := range report.Resources {
		if row.Ownership != "unknown" || !row.Blocked || !row.MetadataOnly || !slices.Equal(row.Relationships, want[row.Name]) {
			t.Errorf("unexpected secret metadata: %+v", row)
		}
		delete(want, row.Name)
	}
	if len(want) != 0 {
		t.Fatalf("missing objects: %v", want)
	}
}

func TestOfflineClusterGraph(t *testing.T) {
	const arn = "arn:aws:eks:us-east-1:123456789012:cluster/shop"
	const tg = "arn:aws:elasticloadbalancing:us-east-1:123456789012:targetgroup/site/0123456789abcdef"
	const list = `{"apiVersion":"v1","kind":"List","items":[
 {"apiVersion":"v1","kind":"ServiceAccount","metadata":{"namespace":"shop","name":"reader","annotations":{"eks.amazonaws.com/role-arn":"arn:aws:iam::123456789012:role/apps/web"}}},
 {"apiVersion":"v1","kind":"ServiceAccount","metadata":{"namespace":"other","name":"reader","annotations":{"eks.amazonaws.com/role-arn":"arn:aws:iam::123456789012:role/web"}}},
 {"apiVersion":"elbv2.k8s.aws/v1beta1","kind":"TargetGroupBinding","metadata":{"namespace":"shop","name":"site"},"spec":{"serviceRef":{"name":"api"},"targetGroupARN":"` + tg + `"}},
 {"apiVersion":"apps/v1","kind":"Deployment","metadata":{"namespace":"shop","name":"api"},"spec":{"template":{"spec":{"serviceAccountName":"reader","containers":[{"env":[{"value":"fixture-canary"}]}]}}}}
 ]}`
	path := filepath.Join(t.TempDir(), "list.json")
	if err := os.WriteFile(path, []byte(list), 0600); err != nil {
		t.Fatal(err)
	}
	observation := func(kind, id string, config map[string]string) inventory.Collection {
		return inventory.Collection{Type: kind, Status: inventory.Complete, Resources: []inventory.Resource{{ID: id, Ownership: "account", Evidence: []string{"caller-account"}, Config: config}}}
	}
	aws := []inventory.Snapshot{{Version: 1, Provider: "aws", Region: "us-east-1", Account: "123456789012", Collections: []inventory.Collection{
		observation("aws_eks_cluster", "shop", nil),
		observation("aws_eks_pod_identity_association", "shop,a-123", map[string]string{"cluster_name": "shop", "namespace": "shop", "service_account": "reader"}),
		observation("aws_lb_target_group", tg, nil),
	}}, {Version: 1, Provider: "aws", Region: "global", Account: "123456789012", Collections: []inventory.Collection{observation("aws_iam_role", "web", map[string]string{"path": "/apps/"})}}}
	check := func(want map[string][]inventory.Link) {
		t.Helper()
		got, err := readKubernetesGraph(path, arn, aws)
		if err != nil {
			t.Fatal(err)
		}
		encoded, err := json.Marshal(got)
		if err != nil || strings.Contains(string(encoded), "fixture-canary") || got.Account != arn || got.Region != "us-east-1" || got.Provider != "kubernetes" {
			t.Fatal("unsafe graph projection")
		}
		for _, c := range got.Collections {
			for _, r := range c.Resources {
				expected, ok := want[r.ID]
				if !ok || c.Status != inventory.Incomplete || r.Ownership != "unknown" || !slices.Equal(r.Links, expected) {
					t.Errorf("unexpected graph observation: %+v", r)
				}
				delete(want, r.ID)
			}
		}
		if len(want) != 0 {
			t.Fatalf("missing graph observations: %v", want)
		}
	}
	local := inventory.Link{Relation: "service", Type: "Service", ID: "shop/api"}
	sa := inventory.Link{Relation: "service-account", Type: "ServiceAccount", ID: "shop/reader"}
	target := inventory.Link{Relation: "target-group", Type: "aws_lb_target_group", ID: tg, Region: "us-east-1", Account: "123456789012"}
	role := inventory.Link{Relation: "irsa", Type: "aws_iam_role", ID: "web", Region: "global", Account: "123456789012"}
	wrongPath := role
	wrongPath.ID = "arn:aws:iam::123456789012:role/web"
	aws[0].Collections[0].Resources[0].Ownership = "unknown"
	aws[0].Collections[0].Resources[0].Evidence = []string{"not-active"}
	aws[0].Collections[1].Resources[0].Ownership = "external"
	aws[0].Collections[1].Resources[0].Evidence = []string{"eks-addon-owned"}
	aws[0].Collections[2].Resources[0].Ownership = "external"
	aws[0].Collections[2].Resources[0].Evidence = []string{"kubernetes-controller-tag"}
	check(map[string][]inventory.Link{"shop/api": {sa}, "shop/site": {local, target}, "shop/reader": {role, {Relation: "pod-identity", Type: "aws_eks_pod_identity_association", ID: "shop,a-123", Region: "us-east-1", Account: "123456789012"}}, "other/reader": {wrongPath}})
	aws[1].Account = "222222222222"
	aws[0].Collections[1].Resources[0].Config["cluster_name"] = "other"
	aws[0].Collections[2].Status = inventory.Incomplete
	check(map[string][]inventory.Link{"shop/api": {sa}, "shop/site": {local, target}, "shop/reader": {role}, "other/reader": {role}})
	for _, bad := range []string{"shop", strings.Replace(arn, "us-east-1", "us-west-2", 1), strings.Replace(arn, "shop", "another", 1), strings.Replace(arn, "123456789012", "222222222222", 1)} {
		if _, err := readKubernetesGraph(path, bad, aws); err == nil {
			t.Errorf("accepted unrelated scope %q", bad)
		}
	}
	aws[0].Collections[0].Resources = nil
	if _, err := readKubernetesGraph(path, arn, aws); err == nil {
		t.Error("accepted cluster without an observation")
	}
}
