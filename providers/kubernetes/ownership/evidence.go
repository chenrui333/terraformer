// SPDX-License-Identifier: Apache-2.0

// Package ownership distinguishes Kubernetes writers from references and hints.
package ownership

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/chenrui333/terraformer/internal/lazyregexp"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

// Evidence contains only ownership indicators and selected resource identities.
// A sensitive object can be blocked without asserting that it has an owner.
type Evidence struct {
	Owners        []string `json:"owners,omitempty"`
	Hints         []string `json:"hints,omitempty"`
	Conflicts     []string `json:"conflicts,omitempty"`
	Relationships []string `json:"relationships,omitempty"`
	Blocked       bool     `json:"blocked"`
	MetadataOnly  bool     `json:"metadata_only"`
}

// Inspect accepts a decoded Kubernetes object. Never return arbitrary labels,
// annotations, managed field paths, Secret contents or embedded manifests.
func Inspect(object map[string]any) Evidence {
	u := &unstructured.Unstructured{Object: object}
	gvk := u.GroupVersionKind()
	e := Metadata(u, gvk.Group, gvk.Kind)
	if !e.MetadataOnly {
		spec, _ := object["spec"].(map[string]any)
		e.references(gvk.Group, gvk.Kind, u.GetNamespace(), spec)
		e.dependencies(gvk.Group+"/"+gvk.Kind, u.GetNamespace(), object, spec)
	}
	e.Relationships = sorted(e.Relationships)
	return e
}

func sorted(values []string) []string {
	slices.Sort(values)
	return slices.Compact(values)
}

// SensitiveGroup identifies API families whose specs may contain literal
// secrets, templates or provider credentials. Do not list these for import.
func SensitiveGroup(group string) bool {
	return group == "external-secrets.io" || strings.HasSuffix(group, ".external-secrets.io")
}

// Metadata is the discovery guard. Typed list items commonly have no TypeMeta;
// use the requested group and kind rather than guessing from the object.
func Metadata(item metav1.Object, group, kind string) Evidence {
	labels, annotations := item.GetLabels(), item.GetAnnotations()
	stack := group == "elbv2.k8s.aws" && kind == "TargetGroupBinding" && hasStackLabels(labels)
	e := writers(item, group, kind, stack)
	if stack {
		// A generated binding may have lost its managed fields. Withhold
		// ambiguous candidates without asserting ownership from labels.
		e.Hints = append(e.Hints, "aws-load-balancer-controller:stack-labels")
	}
	if labels["app.kubernetes.io/managed-by"] == "Helm" {
		name, namespace := annotations["meta.helm.sh/release-name"], annotations["meta.helm.sh/release-namespace"]
		if resourceName.MatchString(name) && resourceName.MatchString(namespace) {
			e.Owners = append(e.Owners, "helm:"+namespace+"/"+name)
		} else {
			e.Hints = append(e.Hints, "helm:label")
		}
	}
	if labels["argocd.argoproj.io/instance"] != "" {
		e.Hints = append(e.Hints, "argocd:label")
	}
	if labels["app.kubernetes.io/instance"] != "" {
		e.Hints = append(e.Hints, "instance:label")
	}
	if labels["karpenter.sh/nodepool"] != "" {
		e.Hints = append(e.Hints, "karpenter:label")
	}
	if SensitiveGroup(group) {
		e.MetadataOnly = true
		e.Relationships = append(e.Relationships, "external-secrets:"+kind)
	}
	if helmStorage(item, group, kind) {
		e.MetadataOnly = true
		e.Relationships = append(e.Relationships, "helm:storage")
	}
	if group == "" && kind == "Secret" && len(e.Owners) != 0 {
		e.MetadataOnly = true
	}
	// External Secrets can also render non-Secret manifest targets.
	if labels["reconcile.external-secrets.io/managed"] == "true" || labels["reconcile.external-secrets.io/created-by"] != "" || annotations["reconcile.external-secrets.io/data-hash"] != "" {
		e.Hints = append(e.Hints, "external-secrets:reconciliation")
		e.MetadataOnly = true
	}
	if group == "karpenter.sh" && kind == "NodeClaim" {
		e.Owners = append(e.Owners, "karpenter:nodeclaim")
	}
	if group == "" && kind == "ServiceAccount" {
		if arn := annotations["eks.amazonaws.com/role-arn"]; roleARN.MatchString(arn) {
			e.Relationships = append(e.Relationships, "irsa:"+arn)
		}
	}
	if group == "networking.k8s.io" && kind == "Ingress" {
		e.add("legacy-ingress-class", annotations["kubernetes.io/ingress.class"])
		e.add("alb-group", annotations["alb.ingress.kubernetes.io/group.name"])
		for key := range annotations {
			if strings.HasPrefix(key, "alb.ingress.kubernetes.io/") {
				e.Relationships = append(e.Relationships, "aws-load-balancer-controller:ingress")
				break
			}
		}
	}
	e.Owners, e.Hints = sorted(e.Owners), sorted(e.Hints)
	var helm, argo bool
	for _, owner := range e.Owners {
		helm = helm || strings.HasPrefix(owner, "helm:") || owner == "managedFields:helm" || owner == "managedFields:Helm" || owner == "managedFields:helm-controller"
		argo = argo || strings.HasPrefix(owner, "argocd:") || strings.HasPrefix(owner, "managedFields:argocd-")
	}
	if helm && argo {
		e.Conflicts = []string{"argocd+helm"}
	}
	e.Blocked = stack || e.MetadataOnly || len(e.Owners) != 0
	return e
}

// ForeignRelease checks writers of the release record itself. Helm is expected
// to write its own storage, but a GitOps reconciler must not be displaced.
func ForeignRelease(item metav1.Object, kind string) bool {
	return len(writers(item, "", kind, false).Owners) != 0
}

func helmStorage(item metav1.Object, group, kind string) bool {
	return group == "" && (kind == "Secret" || kind == "ConfigMap") && strings.HasPrefix(item.GetName(), "sh.helm.release.v1.")
}

func hasStackLabels(labels map[string]string) bool {
	for _, prefix := range []string{"ingress.k8s.aws/", "service.k8s.aws/", "gateway.k8s.aws.alb/", "gateway.k8s.aws.nlb/"} {
		if labels[prefix+"stack"] != "" || (labels[prefix+"stack-namespace"] != "" && labels[prefix+"stack-name"] != "") {
			return true
		}
	}
	return false
}

func selfTracked(target, group, kind string, item metav1.Object) bool {
	gk, id, ok := strings.Cut(target, ":")
	if !ok || gk != group+"/"+kind {
		return false
	}
	ns, name, ok := strings.Cut(id, "/")
	// Argo can record the application's destination namespace even for a
	// cluster-scoped resource. A namespaced resource must still match exactly.
	return ok && name != "" && name == item.GetName() && (item.GetNamespace() == "" || ns == item.GetNamespace())
}

func ownsDesiredFields(entry metav1.ManagedFieldsEntry) bool {
	var fields map[string]json.RawMessage
	if entry.FieldsV1 == nil || json.NewDecoder(entry.FieldsV1.GetRawReader()).Decode(&fields) != nil {
		return false
	}
	for key := range fields {
		switch key {
		case "f:metadata", "f:status", "f:apiVersion", "f:kind":
			continue
		}
		if strings.HasPrefix(key, "f:") {
			return true
		}
	}
	return false
}

func writers(item metav1.Object, group, kind string, stack bool) Evidence {
	var e Evidence
	for _, ref := range item.GetOwnerReferences() {
		e.Owners = append(e.Owners, "ownerReference:"+ref.APIVersion+":"+ref.Kind+"/"+ref.Name)
		if group == "" && kind == "Secret" && ref.Kind == "ExternalSecret" && strings.HasPrefix(ref.APIVersion, "external-secrets.io/") && ref.Controller != nil && *ref.Controller {
			e.namespaced("generated-by", item.GetNamespace(), ref.Name)
		}
	}
	if tracking := item.GetAnnotations()["argocd.argoproj.io/tracking-id"]; tracking != "" {
		app, target, ok := strings.Cut(tracking, ":")
		if ok && resourceName.MatchString(app) && selfTracked(target, group, kind, item) {
			e.Owners = append(e.Owners, "argocd:"+app)
		} else {
			e.Hints = append(e.Hints, "argocd:non-self-tracking")
		}
	}
	for _, entry := range item.GetManagedFields() {
		if entry.Subresource != "" || entry.Manager == "" {
			continue
		}
		manager := entry.Manager
		if stack && manager == "controller" {
			manager = "aws-load-balancer-controller"
		}
		switch manager {
		case "argocd-controller", "argocd-application-controller", "argocd-server", "helm-controller", "kustomize-controller", "external-secrets", "external-secrets-operator", "aws-load-balancer-controller", "karpenter", "helm", "Helm":
		default:
			e.Hints = append(e.Hints, "managedFields:other")
			continue
		}
		// Controller-maintained finalizers, annotations and status do not
		// imply ownership of a user-authored NodePool, Ingress or Gateway.
		if ownsDesiredFields(entry) {
			if (manager == "helm" || manager == "Helm") && helmStorage(item, group, kind) {
				continue
			}
			e.Owners = append(e.Owners, "managedFields:"+manager)
		} else {
			e.Hints = append(e.Hints, "managedFields:"+manager)
		}
	}
	return e
}

var roleARN = lazyregexp.New(`^arn:aws[a-z0-9-]*:iam::[0-9]{12}:role/[A-Za-z0-9+=,.@_/-]+$`)
var resourceName = lazyregexp.New(`^[A-Za-z0-9_.-]+$`)
var iamName = lazyregexp.New(`^[A-Za-z0-9+=,.@_-]+$`)
var targetARN = lazyregexp.New(`^arn:aws[a-z0-9-]*:elasticloadbalancing:[a-z0-9-]+:[0-9]{12}:targetgroup/[A-Za-z0-9-]+/[a-f0-9]+$`)

func (e *Evidence) add(relation string, name any) {
	if value, ok := name.(string); ok && resourceName.MatchString(value) {
		e.Relationships = append(e.Relationships, relation+":"+value)
	}
}

func (e *Evidence) references(group, kind, namespace string, spec map[string]any) {
	switch group + "/" + kind {
	case "karpenter.sh/NodePool", "karpenter.sh/NodeClaim":
		if kind == "NodePool" {
			spec = field(spec, "template", "spec")
		}
		ref := field(spec, "nodeClassRef")
		if ref["kind"] == "EC2NodeClass" && (ref["group"] == "karpenter.k8s.aws" || ref["group"] == nil && ref["apiVersion"] == "karpenter.k8s.aws/v1beta1") {
			e.add("ec2-node-class", ref["name"])
		}
	case "karpenter.k8s.aws/EC2NodeClass":
		if role, _ := spec["role"].(string); iamName.MatchString(role) {
			e.Relationships = append(e.Relationships, "iam-role:"+role)
		}
		if profile, _ := spec["instanceProfile"].(string); iamName.MatchString(profile) {
			e.Relationships = append(e.Relationships, "instance-profile:"+profile)
		}
	case "networking.k8s.io/Ingress":
		e.add("ingress-class", spec["ingressClassName"])
		if spec["ingressClassName"] == "alb" {
			e.Relationships = append(e.Relationships, "aws-load-balancer-controller:ingress")
		}
		e.backend(namespace, spec["defaultBackend"])
		rules, _ := spec["rules"].([]any)
		for _, raw := range rules {
			rule, _ := raw.(map[string]any)
			paths, _, _ := unstructured.NestedFieldNoCopy(rule, "http", "paths")
			list, _ := paths.([]any)
			for _, p := range list {
				path, _ := p.(map[string]any)
				e.backend(namespace, path["backend"])
			}
		}
	case "elbv2.k8s.aws/TargetGroupBinding":
		name, _, _ := unstructured.NestedString(spec, "serviceRef", "name")
		e.namespaced("service", namespace, name)
		e.add("target-group", spec["targetGroupName"])
		if arn, ok := spec["targetGroupARN"].(string); ok && targetARN.MatchString(arn) {
			e.Relationships = append(e.Relationships, "target-group:"+arn)
		}
	case "networking.k8s.io/IngressClass", "gateway.networking.k8s.io/GatewayClass":
		if spec["controller"] == "ingress.k8s.aws/alb" || spec["controllerName"] == "gateway.k8s.aws/alb" || spec["controllerName"] == "gateway.k8s.aws/nlb" {
			e.Relationships = append(e.Relationships, "aws-load-balancer-controller:class")
		}
	case "/Service":
		if spec["loadBalancerClass"] == "service.k8s.aws/nlb" {
			e.Relationships = append(e.Relationships, "aws-load-balancer-controller:service")
		}
	case "gateway.networking.k8s.io/Gateway":
		e.add("gateway-class", spec["gatewayClassName"])
	case "gateway.networking.k8s.io/HTTPRoute", "gateway.networking.k8s.io/GRPCRoute", "gateway.networking.k8s.io/TCPRoute", "gateway.networking.k8s.io/TLSRoute", "gateway.networking.k8s.io/UDPRoute":
		e.routeRefs(namespace, spec["parentRefs"], "gateway.networking.k8s.io", "Gateway")
		rules, _ := spec["rules"].([]any)
		for _, raw := range rules {
			rule, _ := raw.(map[string]any)
			e.routeRefs(namespace, rule["backendRefs"], "", "Service")
			for _, filter := range list(rule, "filters") {
				if m := asMap(filter); m["type"] == "RequestMirror" {
					e.routeRef(namespace, field(m, "requestMirror", "backendRef"), "", "Service")
				}
			}
		}
	}
}

func (e *Evidence) backend(namespace string, raw any) {
	backend, _ := raw.(map[string]any)
	name, _, _ := unstructured.NestedString(backend, "service", "name")
	e.namespaced("service", namespace, name)
}

func (e *Evidence) routeRefs(namespace string, raw any, group, kind string) {
	refs, _ := raw.([]any)
	for _, value := range refs {
		e.routeRef(namespace, asMap(value), group, kind)
	}
}

func (e *Evidence) routeRef(namespace string, ref map[string]any, group, kind string) {
	if (ref["group"] != nil && ref["group"] != group) || (ref["kind"] != nil && ref["kind"] != kind) {
		return
	}
	if other, ok := ref["namespace"]; ok {
		namespace, _ = other.(string)
	}
	e.namespaced(strings.ToLower(kind), namespace, ref["name"])
}

func (e *Evidence) namespaced(relation, namespace string, name any) {
	if resourceName.MatchString(namespace) {
		e.add(relation+":"+namespace, name)
	}
}
