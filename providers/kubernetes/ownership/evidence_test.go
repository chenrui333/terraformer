// SPDX-License-Identifier: Apache-2.0

package ownership

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func inspectJSON(t *testing.T, input string) Evidence {
	t.Helper()
	var object map[string]any
	if err := json.Unmarshal([]byte(input), &object); err != nil {
		t.Fatal(err)
	}
	e := Inspect(object)
	out, err := json.Marshal(e)
	if err != nil || strings.Contains(string(out), "canary") {
		t.Fatal("evidence included sensitive values or could not be encoded")
	}
	return e
}

func TestWriters(t *testing.T) {
	for _, tc := range []struct {
		metadata string
		owner    string
		hint     string
	}{
		{`"labels":{"app.kubernetes.io/managed-by":"Helm","argocd.argoproj.io/instance":"demo"}`, "", "helm:label"},
		{`"annotations":{"argocd.argoproj.io/tracking-id":"app:apps/Deployment:other/api"}`, "", "argocd:non-self-tracking"},
		{`"annotations":{"argocd.argoproj.io/tracking-id":"app:apps/Deployment:team/api"}`, "argocd:app", ""},
		{`"ownerReferences":[{"apiVersion":"apps/v1","kind":"StatefulSet","name":"db"}]`, "ownerReference:apps/v1:StatefulSet/db", ""},
		{`"managedFields":[{"manager":"argocd-controller","operation":"Apply","fieldsV1":{"f:spec":{"f:template":{}}}}]`, "managedFields:argocd-controller", ""},
		{`"managedFields":[{"manager":"karpenter","fieldsV1":{"f:metadata":{"f:finalizers":{}}}}]`, "", "managedFields:karpenter"},
		{`"managedFields":[{"manager":"aws-load-balancer-controller","subresource":"status","fieldsV1":{"f:spec":{}}}]`, "", ""},
		{`"managedFields":[{"manager":"canary","fieldsV1":{"f:spec":{}}}]`, "", "managedFields:other"},
	} {
		e := inspectJSON(t, `{"apiVersion":"apps/v1","kind":"Deployment","metadata":{"namespace":"team","name":"api",`+tc.metadata+`}}`)
		if e.Blocked != (tc.owner != "") || (tc.owner != "" && !slices.Contains(e.Owners, tc.owner)) || (tc.hint != "" && !slices.Contains(e.Hints, tc.hint)) {
			t.Errorf("%s: unexpected ownership %+v", tc.metadata, e)
		}
	}
}

func TestClusterScopedAndStackWriters(t *testing.T) {
	storage := inspectJSON(t, `{"apiVersion":"storage.k8s.io/v1","kind":"StorageClass","metadata":{"name":"fast",
		"annotations":{"argocd.argoproj.io/tracking-id":"app:storage.k8s.io/StorageClass:prod/fast"},
		"managedFields":[{"manager":"kustomize-controller","fieldsV1":{"f:provisioner":{}}}]}}`)
	if !storage.Blocked || !slices.Equal(storage.Owners, []string{"argocd:app", "managedFields:kustomize-controller"}) {
		t.Fatalf("lost cluster-scoped writers: %+v", storage)
	}
	for _, tc := range []struct {
		labels  string
		fields  string
		blocked bool
		owned   bool
	}{
		{`{"ingress.k8s.aws/stack":"frontend"}`, `{"f:spec":{}}`, true, true},
		{`{"service.k8s.aws/stack-namespace":"team","service.k8s.aws/stack-name":"web"}`, `{"f:metadata":{}}`, true, false},
		{`{"service.k8s.aws/stack-name":"web"}`, `{"f:spec":{}}`, false, false},
		{`{"gateway.k8s.aws.alb/stack-namespace":"edge","gateway.k8s.aws.alb/stack-name":"shared"}`, `{"f:spec":{}}`, true, true},
		{`{"gateway.k8s.aws.nlb/stack-namespace":"edge","gateway.k8s.aws.nlb/stack-name":"private"}`, `{"f:spec":{}}`, true, true},
	} {
		e := inspectJSON(t, `{"apiVersion":"elbv2.k8s.aws/v1beta1","kind":"TargetGroupBinding","metadata":{"labels":`+tc.labels+`,"managedFields":[{"manager":"controller","fieldsV1":`+tc.fields+`}]}}`)
		if e.Blocked != tc.blocked || (len(e.Owners) != 0) != tc.owned {
			t.Errorf("unexpected stack ownership for %s: %+v", tc.labels, e)
		}
	}
}

func TestHelmStoragePrefixIsNotADeploymentExemption(t *testing.T) {
	e := inspectJSON(t, `{"apiVersion":"apps/v1","kind":"Deployment","metadata":{"name":"sh.helm.release.v1.web","namespace":"team","managedFields":[{"manager":"helm","fieldsV1":{"f:spec":{}}}]}}`)
	if !e.Blocked || !slices.Contains(e.Owners, "managedFields:helm") {
		t.Fatalf("Helm writer lost: %+v", e)
	}
}

func TestSensitiveInventory(t *testing.T) {
	for _, input := range []string{
		`{"apiVersion":"external-secrets.io/v1","kind":"ExternalSecret","metadata":{"annotations":{"kubectl.kubernetes.io/last-applied-configuration":"canary"}},"spec":{"target":{"template":{"data":{"config":"canary"}}}}}`,
		`{"apiVersion":"generators.external-secrets.io/v1alpha1","kind":"Password","spec":{"value":"canary"}}`,
		`{"apiVersion":"v1","kind":"Secret","metadata":{"labels":{"reconcile.external-secrets.io/managed":"true"}},"data":{"key":"canary"}}`,
		`{"apiVersion":"v1","kind":"Secret","metadata":{"labels":{"reconcile.external-secrets.io/created-by":"canary"}}}`,
		`{"apiVersion":"v1","kind":"ConfigMap","metadata":{"labels":{"reconcile.external-secrets.io/managed":"true"}},"data":{"key":"canary"}}`,
	} {
		e := inspectJSON(t, input)
		if !e.Blocked || !e.MetadataOnly || len(e.Owners) > 0 {
			t.Errorf("sensitivity confused with ownership: %+v", e)
		}
	}
}

func TestReferencesAreNotOwners(t *testing.T) {
	for _, tc := range []struct {
		object string
		want   []string
	}{
		{`{"apiVersion":"karpenter.sh/v1","kind":"NodePool","spec":{"template":{"spec":{"nodeClassRef":{"group":"karpenter.k8s.aws","kind":"EC2NodeClass","name":"workers"}}}}}`, []string{"ec2-node-class:workers"}},
		{`{"apiVersion":"karpenter.k8s.aws/v1","kind":"EC2NodeClass","spec":{"role":"worker","userData":"canary"}}`, []string{"iam-role:worker"}},
		{`{"apiVersion":"v1","kind":"ServiceAccount","metadata":{"annotations":{"eks.amazonaws.com/role-arn":"arn:aws:iam::123456789012:role/app/web"}}}`, []string{"irsa:arn:aws:iam::123456789012:role/app/web"}},
		{`{"apiVersion":"gateway.networking.k8s.io/v1","kind":"HTTPRoute","metadata":{"namespace":"apps"},"spec":{"parentRefs":[{"namespace":"edge","name":"shared"}],"rules":[{"backendRefs":[{"name":"api"},{"name":"api"},{"group":"example.org","name":"other"}]}]}}`, []string{"gateway:edge:shared", "service:apps:api"}},
		{`{"apiVersion":"gateway.networking.k8s.io/v1","kind":"Gateway","spec":{"gatewayClassName":"external"}}`, []string{"gateway-class:external"}},
		{`{"apiVersion":"networking.k8s.io/v1","kind":"Ingress","metadata":{"namespace":"apps","annotations":{"alb.ingress.kubernetes.io/group.name":"frontend"}},"spec":{"ingressClassName":"alb","rules":[{"http":{"paths":[{"backend":{"service":{"name":"api"}}}]}}]}}`, []string{"alb-group:frontend", "aws-load-balancer-controller:ingress", "ingress-class:alb", "service:apps:api"}},
		{`{"apiVersion":"elbv2.k8s.aws/v1beta1","kind":"TargetGroupBinding","metadata":{"namespace":"apps"},"spec":{"serviceRef":{"name":"app"},"targetGroupARN":"arn:aws:elasticloadbalancing:us-east-1:123456789012:targetgroup/web/abcdef"}}`, []string{"service:apps:app", "target-group:arn:aws:elasticloadbalancing:us-east-1:123456789012:targetgroup/web/abcdef"}},
	} {
		e := inspectJSON(t, tc.object)
		if e.Blocked || !slices.Equal(e.Relationships, tc.want) {
			t.Errorf("want references %v, got %+v", tc.want, e)
		}
	}
}
