// SPDX-License-Identifier: Apache-2.0

package inventory

import (
	"slices"
	"strings"
)

// TagsInspected is evidence that the response reported the resource's tags
// and that none named another manager. Its absence means that tags were not
// observed, including in snapshots written before it was introduced.
const TagsInspected = "tags-inspected"

// VetControllers records which other managers the tags name, never the tags
// themselves. Pass nil if the response did not report tags. Only resources
// otherwise owned by the caller are reclassified.
func (r *Resource) VetControllers(tags map[string]string) {
	if tags == nil || r.Ownership != "account" {
		return
	}
	var controllers []string
	for key, value := range tags {
		if code := controllerTag(key, value); code != "" {
			controllers = append(controllers, code)
		}
	}
	if len(controllers) == 0 {
		r.Evidence = append(r.Evidence, TagsInspected)
		return
	}
	slices.Sort(controllers)
	r.Ownership = "external"
	r.Evidence = slices.Compact(controllers)
}

// KubernetesTag recognizes load balancer and cluster controllers. A shared
// cluster tag does not establish management.
func KubernetesTag(key, value string) bool {
	switch key {
	case "elbv2.k8s.aws/cluster", "eks:eks-cluster-name", "kubernetes.io/service-name", "kubernetes.io/ingress-name",
		"ingress.k8s.aws/stack", "ingress.k8s.aws/resource", "service.k8s.aws/stack", "service.k8s.aws/resource":
		return true
	}
	return strings.HasPrefix(key, "kubernetes.io/cluster/") && value == "owned"
}

func controllerTag(key, value string) string {
	prefixed := func(prefixes ...string) bool {
		return slices.ContainsFunc(prefixes, func(p string) bool { return strings.HasPrefix(key, p) })
	}
	switch {
	case prefixed("aws:cloudformation:"):
		return "cloudformation-stack-tag"
	case prefixed("aws:servicecatalog:"):
		return "service-catalog-tag"
	case prefixed("aws:"):
		// Only AWS can write this namespace.
		return "aws-service-tag"
	case key == "eks:nodegroup-name":
		return "eks-nodegroup-tag"
	case key == "AmazonECSManaged":
		return "ecs-managed-tag"
	case prefixed("karpenter.sh/", "karpenter.k8s.aws/"):
		return "karpenter-tag"
	case KubernetesTag(key, value),
		prefixed("eks:", "services.k8s.aws/", "crossplane-"),
		prefixed("sigs.k8s.io/cluster-api-provider-aws/cluster/") && value == "owned":
		return "kubernetes-controller-tag"
	}
	// Teams use many spellings of this convention. An unfamiliar manager
	// also has to be reviewed before Terraform takes over.
	name := strings.NewReplacer("-", "", "_", "").Replace(strings.ToLower(key[strings.LastIndexByte(key, '/')+1:]))
	if name != "managedby" {
		return ""
	}
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "terraform", "opentofu":
		return ""
	case "external-secrets":
		return "external-secrets-tag"
	}
	return "managed-by-tag"
}
