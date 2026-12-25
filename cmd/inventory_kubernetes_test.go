//go:build !tfm_select || tfm_kubernetes

// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func runClusterInventory(t *testing.T, args ...string) (string, error) {
	t.Helper()
	cmd := NewCmdRoot()
	var out, stderr bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&stderr)
	cmd.SetArgs(append([]string{"inventory", "kubernetes"}, args...))
	err := cmd.Execute()
	if stderr.Len() != 0 || err != nil && strings.Contains(err.Error(), "fixture-canary") {
		t.Fatal("unexpected diagnostics or snapshot contents in error")
	}
	return out.String(), err
}

//go:embed testdata/inventory/kubernetes.json
var clusterInventoryFixture []byte

func TestOfflineClusterInventory(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("KUBECONFIG", filepath.Join(t.TempDir(), "missing"))
	if err := os.WriteFile("list.json", clusterInventoryFixture, 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := runClusterInventory(t, "--file=list.json")
	if err != nil {
		t.Fatal(err)
	}
	const want = `{"version":1,"provider":"kubernetes","scope":"snapshot","resources":[` +
		`{"apiVersion":"v1","kind":"Secret","namespace":"shop","name":"web","ownership":"external","owners":["ownerReference:external-secrets.io/v1:ExternalSecret/web"],"relationships":["generated-by:shop:web"],"blocked":true,"metadata_only":true},` +
		`{"apiVersion":"v1","kind":"ServiceAccount","namespace":"shop","name":"api","ownership":"unknown","relationships":["irsa:arn:aws:iam::123456789012:role/api"],"blocked":false,"metadata_only":false},` +
		`{"apiVersion":"v1","kind":"ServiceAccount","namespace":"test","name":"api","ownership":"hint","hints":["helm:label"],"blocked":false,"metadata_only":false},` +
		`{"apiVersion":"apps/v1","kind":"Deployment","namespace":"shop","name":"web","ownership":"external","owners":["argocd:store","managedFields:argocd-controller"],"blocked":true,"metadata_only":false},` +
		`{"apiVersion":"external-secrets.io/v1","kind":"ExternalSecret","namespace":"shop","name":"web","ownership":"unknown","relationships":["external-secrets:ExternalSecret","target-secret:shop:web"],"blocked":true,"metadata_only":true},` +
		`{"apiVersion":"gateway.networking.k8s.io/v1","kind":"HTTPRoute","namespace":"shop","name":"web","ownership":"unknown","relationships":["gateway:edge:public","service:shop:web"],"blocked":false,"metadata_only":false},` +
		`{"apiVersion":"karpenter.sh/v1","kind":"NodePool","name":"web","ownership":"unknown","relationships":["ec2-node-class:workers"],"blocked":false,"metadata_only":false}]}` + "\n"
	if got != want {
		if strings.Contains(got, "fixture-canary") || strings.Contains(got, "Y2FuYXJ5") {
			t.Fatal("inventory exposed snapshot contents")
		}
		t.Fatalf("unexpected inventory: %s", got)
	}
	var list struct {
		APIVersion string            `json:"apiVersion"`
		Kind       string            `json:"kind"`
		Items      []json.RawMessage `json:"items"`
	}
	if err := json.Unmarshal(clusterInventoryFixture, &list); err != nil {
		t.Fatal(err)
	}
	slices.Reverse(list.Items)
	reversed, err := json.Marshal(list)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("list.json", reversed, 0o600); err != nil {
		t.Fatal(err)
	}
	if again, err := runClusterInventory(t, "--file", "list.json"); err != nil || again != got {
		t.Fatalf("inventory changed with list ordering: %v", err)
	}
	if entries, err := os.ReadDir("."); err != nil || len(entries) != 1 || entries[0].Name() != "list.json" {
		t.Fatalf("unexpected output files: %v, %v", entries, err)
	}
}

func TestOfflineClusterTypedLists(t *testing.T) {
	t.Chdir(t.TempDir())
	const typed = `{"apiVersion":"apps/v1","kind":"DeploymentList","items":[{"metadata":{"namespace":"team","name":"api","labels":{"app.kubernetes.io/managed-by":"Helm"},"annotations":{"meta.helm.sh/release-namespace":"team","meta.helm.sh/release-name":"web"}}}]}`
	if err := os.WriteFile("typed.json", []byte(typed), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := runClusterInventory(t, "--file=typed.json")
	if err != nil || !strings.Contains(out, `"apiVersion":"apps/v1","kind":"Deployment"`) || !strings.Contains(out, `"owners":["helm:team/web"],"blocked":true`) {
		t.Fatalf("missing typed list identity or Helm owner: %s, %v", out, err)
	}
	for _, args := range [][]string{nil, {"--file=typed.json", "--report=ignored"}, {"--file=typed.json", "--region=us-east-1"}} {
		if out, err := runClusterInventory(t, args...); err == nil || out != "" {
			t.Errorf("accepted incompatible arguments %v", args)
		}
	}
}

func TestOfflineClusterPathSegmentNames(t *testing.T) {
	t.Chdir(t.TempDir())
	const list = `{"apiVersion":"v1","kind":"List","items":[
		{"apiVersion":"rbac.authorization.k8s.io/v1","kind":"RoleBinding","metadata":{"namespace":"team","name":"alice+ci@example.com","ownerReferences":[{"apiVersion":"rbac.authorization.k8s.io/v1","kind":"Role","name":"team=alice@example.com"}]}},
		{"apiVersion":"policy.example.org/v1","kind":"AllowList","metadata":{"name":"office"}}]}`
	if err := os.WriteFile("rbac.json", []byte(list), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := runClusterInventory(t, "--file=rbac.json")
	if err != nil || !strings.Contains(out, `"name":"alice+ci@example.com"`) || !strings.Contains(out, `Role/team=alice@example.com`) || !strings.Contains(out, `"kind":"AllowList"`) {
		t.Fatalf("lost legal resource identity: %s, %v", out, err)
	}
}

func TestOfflineClusterRejectsPartialOrAmbiguousInput(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, input := range []string{
		`{"apiVersion":"v1","kind":"List","items":[]} {"fixture-canary":true}`,
		`{"apiVersion":"v1","kind":"List","metadata":{"continue":"fixture-canary"},"items":[]}`,
		`{"apiVersion":"v1","kind":"List","items":null}`,
		`{"apiVersion":"v1","kind":"List","items":[],"items":[]}`,
		`{"apiVersion":"v1","kind":"ServiceAccountList","items":[{"metadata":{"name":"reader"}}]}`,
		`{"apiVersion":"v1","kind":"ServiceAccountList","items":[{"metadata":{"name":"reader","namespace":"one","namespace":"two"}}]}`,
		`{"apiVersion":"v1","kind":"ServiceAccountList","items":[{"metadata":{"name":"reader","namespace":"bad:team"}}]}`,
		`{"apiVersion":"external-secrets.io/v1","kind":"ClusterSecretStoreList","items":[{"metadata":{"name":"shared","namespace":"team"}}]}`,
		`{"apiVersion":"external-secrets.io/v1","kind":"ExternalSecretList","items":[{"metadata":{"name":"db","namespace":"team"},"spec":{"target":{"name":"one","name":"two"}}}]}`,
		`{"apiVersion":"v1","kind":"List","items":[{"apiVersion":"v1","kind":"List","metadata":{"name":"nested"},"items":[]}]}`,
		`{"apiVersion":"v1","kind":"ConfigMapList","items":[{"metadata":{"name":"invalid/name"}}]}`,
		`{"apiVersion":"v1","kind":"Secret","metadata":{"name":"fixture-canary"}}`,
		`{"apiVersion":"v1","kind":"List","items":[{"metadata":{"name":"api"}}]}`,
		`{"apiVersion":"v1","kind":"ServiceList","items":[{"kind":"Secret","metadata":{"name":"api"}}]}`,
		`{"apiVersion":"v1","kind":"ServiceList","items":[{"metadata":{"name":"api"}},{"metadata":{"managedFields":["fixture-canary"]}}]}`,
		`{"apiVersion":"v1","kind":"List","items":[{"apiVersion":"example.org/v1","kind":"Widget","metadata":{"name":"same"}},{"apiVersion":"example.org/v2","kind":"Widget","metadata":{"name":"same"}}]}`,
	} {
		if err := os.WriteFile("invalid.json", []byte(input), 0o600); err != nil {
			t.Fatal(err)
		}
		if out, err := runClusterInventory(t, "--file=invalid.json"); err == nil || out != "" {
			t.Fatal("partial, malformed or ambiguous snapshot produced inventory")
		}
	}
}
