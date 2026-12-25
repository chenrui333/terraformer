//go:build !tfm_select || tfm_kubernetes

// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/chenrui333/terraformer/internal/relationships"
)

const graphClusterARN = "arn:aws:eks:us-east-1:123456789012:cluster/shop"
const graphClusterSnapshot = `{"version":1,"provider":"aws","region":"us-east-1","account":"123456789012","collections":[
 {"type":"aws_eks_cluster","status":"complete","resources":[{"id":"shop","ownership":"unknown","config":{"status":"UPDATING"},"evidence":["not-active"]}]},
 {"type":"aws_subnet","status":"complete","resources":[{"id":"subnet-12345678","ownership":"external","owner_account":"333333333333","evidence":["foreign-account"]}]},
 {"type":"aws_security_group","status":"complete","resources":[{"id":"sg-12345678","ownership":"external","evidence":["provider-managed"]}]}
]}`
const graphOtherIAM = `{"version":1,"provider":"aws","region":"global","account":"222222222222","collections":[{"type":"aws_iam_role","status":"complete","resources":[{"id":"reader","ownership":"external","config":{"path":"/apps/"}}]}]}`

func graphClusterNode(kind, id string) string {
	return (relationships.Identity{Provider: "kubernetes", Account: graphClusterARN, Region: "us-east-1", Type: kind, ID: id}).Key()
}

func runClusterGraph(t *testing.T, items, iam string, flags ...string) relationships.Report {
	t.Helper()
	dir := t.TempDir()
	file := func(name, body string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	args := []string{"graph", "--inventory", file("regional.json", graphClusterSnapshot), "--cluster-arn", graphClusterARN, "--kubernetes-file", file("list.json", `{"apiVersion":"v1","kind":"List","items":[`+items+`]}`)}
	if iam != "" {
		args = append(args, "--inventory", file("iam.json", iam))
	}
	root := NewCmdRoot()
	var out, stderr bytes.Buffer
	root.SetArgs(append(args, flags...))
	root.SetOut(&out)
	root.SetErr(&stderr)
	if err := root.Execute(); err != nil || stderr.Len() != 0 || strings.Contains(out.String(), "canary") {
		t.Fatalf("unexpected graph error, diagnostics or sensitive data: %v", err)
	}
	var got relationships.Report
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	return got
}

func TestOfflineClusterGeneratedSecretTraversal(t *testing.T) {
	const resources = `{"apiVersion":"apps/v1","kind":"Deployment","metadata":{"name":"api","namespace":"team"},"spec":{"template":{"spec":{"volumes":[{"secret":{"secretName":"db"}}]}}}},
 {"apiVersion":"external-secrets.io/v1","kind":"ExternalSecret","metadata":{"name":"sync","namespace":"team"},"spec":{"target":{"name":"db"},"data":[{"sourceRef":{"storeRef":{"kind":"ClusterSecretStore","name":"central"}},"remoteRef":{"key":"canary"}}],"dataFrom":[{"sourceRef":{"storeRef":{"name":"local"}},"extract":{"key":"canary"}}]}},
 {"apiVersion":"external-secrets.io/v1","kind":"ClusterSecretStore","metadata":{"name":"central"},"spec":{"provider":{"aws":{"auth":{"jwt":{"serviceAccountRef":{"namespace":"eso","name":"sync"}}}}}}},
 {"apiVersion":"v1","kind":"ServiceAccount","metadata":{"name":"sync","namespace":"eso","annotations":{"eks.amazonaws.com/role-arn":"arn:aws:iam::222222222222:role/apps/reader"}}}`
	const observed = `,{"apiVersion":"v1","kind":"Secret","metadata":{"name":"db","namespace":"team"},"stringData":{"value":"canary"}}`
	const role = "aws/222222222222/global/aws_iam_role/reader"
	deployment := graphClusterNode("Deployment.apps", "team/api")
	secret := graphClusterNode("Secret", "team/db")
	sync := graphClusterNode("ExternalSecret.external-secrets.io", "team/sync")
	store := graphClusterNode("ClusterSecretStore.external-secrets.io", "central")
	sa := graphClusterNode("ServiceAccount", "eso/sync")
	for _, extra := range []string{observed, ""} {
		for _, reverse := range []bool{false, true} {
			args := []string{"--root", deployment}
			if reverse {
				args = []string{"--root", role, "--reverse"}
			}
			got := runClusterGraph(t, resources+extra, graphOtherIAM, args...)
			if !slices.Contains(got.Edges, relationships.Reference{From: sa, To: role, Relation: "irsa", CrossAccount: true}) || !slices.Contains(got.Edges, relationships.Reference{From: secret, To: sync, Relation: "generated-by", Inferred: extra == ""}) {
				t.Fatalf("incorrect scoped or generated edge: %v", got.Edges)
			}
			if !reverse && !slices.Contains(got.Edges, relationships.Reference{From: sync, To: graphClusterNode("SecretStore.external-secrets.io", "team/local"), Relation: "secret-store"}) {
				t.Fatalf("missing per-entry store: %v", got.Edges)
			}
			order := []string{role, sa, store, sync, secret, deployment}
			if extra == "" {
				order = slices.Delete(order, 4, 5)
				if !slices.Contains(got.Nodes, relationships.Node{Key: secret, Unresolved: true, Dependents: 1}) {
					t.Fatal("unobserved Secret became an observation")
				}
			}
			if len(got.MigrationOrder) != len(order) {
				t.Fatalf("unexpected migration steps: %v", got.MigrationOrder)
			}
			for i, g := range got.MigrationOrder {
				if g.Cycle || !slices.Equal(g.Members, order[i:i+1]) {
					t.Fatalf("wrong dependency order: %v", got.MigrationOrder)
				}
			}
		}
	}
}

func TestOfflineClusterSecretProducerBoundaries(t *testing.T) {
	const items = `{"apiVersion":"v1","kind":"ServiceAccount","metadata":{"namespace":"team","name":"app"},"imagePullSecrets":[{"name":"pull"}]},
 {"apiVersion":"v1","kind":"Secret","metadata":{"namespace":"team","name":"pull","ownerReferences":[{"apiVersion":"external-secrets.io/v1beta1","kind":"ExternalSecret","name":"registry","controller":true}]}},
 {"apiVersion":"external-secrets.io/v1","kind":"ExternalSecret","metadata":{"namespace":"other","name":"registry"},"spec":{"target":{"name":"pull","manifest":{"apiVersion":"v1","kind":"ConfigMap"}},"secretStoreRef":{"name":"shared","kind":"ClusterSecretStore"}}},
 {"apiVersion":"v1","kind":"Secret","metadata":{"namespace":"other","name":"pull"}}`
	sa := graphClusterNode("ServiceAccount", "team/app")
	pull := graphClusterNode("Secret", "team/pull")
	producer := graphClusterNode("ExternalSecret.external-secrets.io", "team/registry")
	got := runClusterGraph(t, items, "")
	want := []relationships.Reference{
		{From: sa, To: pull, Relation: "secret"},
		{From: pull, To: producer, Relation: "generated-by"},
		{From: graphClusterNode("ExternalSecret.external-secrets.io", "other/registry"), To: graphClusterNode("ClusterSecretStore.external-secrets.io", "shared"), Relation: "cluster-secret-store"},
	}
	if len(got.Edges) != len(want) || !slices.Contains(got.Nodes, relationships.Node{Key: producer, Unresolved: true, Dependents: 1}) {
		t.Fatalf("lost missing producer or linked unrelated Secret: %+v", got)
	}
	for _, edge := range want {
		if !slices.Contains(got.Edges, edge) {
			t.Errorf("missing %v", edge)
		}
	}
}

func TestOfflineClusterMissingAndDeniedARNs(t *testing.T) {
	const items = `{"apiVersion":"v1","kind":"ServiceAccount","metadata":{"name":"sync","namespace":"eso","annotations":{"eks.amazonaws.com/role-arn":"arn:aws:iam::222222222222:role/apps/reader"}}},
 {"apiVersion":"elbv2.k8s.aws/v1beta1","kind":"TargetGroupBinding","metadata":{"name":"web","namespace":"team"},"spec":{"targetGroupARN":"arn:aws:elasticloadbalancing:us-west-2:222222222222:targetgroup/site/0123456789abcdef"}}`
	for _, iam := range []string{"", `{"version":1,"provider":"aws","region":"global","account":"222222222222","collections":[{"type":"aws_iam_role","status":"denied","resources":[]}]}`} {
		got := runClusterGraph(t, items, iam)
		for _, key := range []string{"aws/222222222222/global/aws_iam_role/reader", "aws/222222222222/us-west-2/aws_lb_target_group/arn%3Aaws%3Aelasticloadbalancing%3Aus-west-2%3A222222222222%3Atargetgroup%2Fsite%2F0123456789abcdef"} {
			if !slices.Contains(got.Nodes, relationships.Node{Key: key, Unresolved: true, Dependents: 1}) {
				t.Fatalf("lost unresolved reference: %v", got.Nodes)
			}
		}
	}
}

func TestOfflineClusterReferenceBoundaries(t *testing.T) {
	const items = `{"apiVersion":"argoproj.io/v1alpha1","kind":"Application","metadata":{"name":"app","namespace":"tenant"},"spec":{"project":"main"}},
 {"apiVersion":"networking.k8s.io/v1","kind":"Ingress","metadata":{"name":"app","namespace":"tenant","annotations":{"kubernetes.io/ingress.class":"alb"}}},
 {"apiVersion":"external-secrets.io/v1","kind":"ExternalSecret","metadata":{"name":"sync","namespace":"team"},"spec":{"target":{"name":"shared","creationPolicy":"Merge"}}},
 {"apiVersion":"external-secrets.io/v1","kind":"ExternalSecret","metadata":{"name":"other","namespace":"team"},"spec":{"target":{"creationPolicy":"Orphan"}}},
 {"apiVersion":"karpenter.k8s.aws/v1","kind":"EC2NodeClass","metadata":{"name":"workers"},"spec":{"instanceProfile":"nodes","subnetSelectorTerms":[{"id":"subnet-12345678"}],"securityGroupSelectorTerms":[{"id":"sg-12345678"}]}}`
	got := runClusterGraph(t, items, `{"version":1,"provider":"aws","region":"global","account":"123456789012","collections":[{"type":"aws_iam_instance_profile","status":"complete","resources":[{"id":"nodes","ownership":"account"}]}]}`)
	workers := graphClusterNode("EC2NodeClass.karpenter.k8s.aws", "workers")
	expected := []relationships.Reference{
		{From: graphClusterNode("ExternalSecret.external-secrets.io", "team/sync"), To: graphClusterNode("Secret", "team/shared"), Relation: "merge-secret"},
		{From: graphClusterNode("Secret", "team/other"), To: graphClusterNode("ExternalSecret.external-secrets.io", "team/other"), Relation: "generated-by", Inferred: true},
		{From: workers, To: "aws/123456789012/global/aws_iam_instance_profile/nodes", Relation: "instance-profile", Inferred: true},
		{From: workers, To: "aws/333333333333/us-east-1/aws_subnet/subnet-12345678", Relation: "subnet", Inferred: true, CrossAccount: true},
		{From: workers, To: "aws/123456789012/us-east-1/aws_security_group/sg-12345678", Relation: "security-group", Inferred: true},
	}
	if len(got.Edges) != len(expected) {
		t.Fatalf("unexpected references: %v", got.Edges)
	}
	for _, edge := range expected {
		if !slices.Contains(got.Edges, edge) {
			t.Errorf("missing %v", edge)
		}
	}
}
