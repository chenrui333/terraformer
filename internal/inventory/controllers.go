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

// StacksInspected is evidence that no CloudFormation stack in the region has the
// resource. Tags cannot show that: CloudFormation did not always write them.
const StacksInspected = "stacks-inspected"

// OwnerUnverified is evidence that the response names no owner account.
const OwnerUnverified = "owner-unverified"

// VetControllers records which other managers the tags name, never the tags
// themselves. Pass nil if the response did not report tags. Only resources
// that the caller owns, or whose owner the response leaves out, are
// reclassified. A tag that suggests another manager without naming one we
// recognize leaves the resource uninspected.
func (r *Resource) VetControllers(tags map[string]string) {
	if r == nil || tags == nil || r.Ownership != "account" && !slices.Equal(r.Evidence, []string{OwnerUnverified}) {
		return
	}
	var controllers []string
	inspected := true
	for key, value := range tags {
		code, unmanaged := controllerTag(key, value)
		if code != "" {
			controllers = append(controllers, code)
		}
		inspected = inspected && unmanaged
	}
	if len(controllers) != 0 {
		slices.Sort(controllers)
		r.Ownership = "external"
		r.Evidence = slices.Compact(controllers)
	} else if inspected {
		r.Evidence = append(r.Evidence, TagsInspected)
	}
}

// VetControllersAgain adds what a later response says about the tags. It can
// only add doubt: it never proves what an earlier response left open, and an
// omitted tag list withdraws the proof.
func (r *Resource) VetControllersAgain(tags map[string]string) {
	proven := slices.Contains(r.Evidence, TagsInspected)
	inspected := func(code string) bool { return code == TagsInspected }
	r.Evidence = slices.DeleteFunc(r.Evidence, inspected)
	r.VetControllers(tags)
	if !proven {
		r.Evidence = slices.DeleteFunc(r.Evidence, inspected)
	}
}

// Vettable reports whether evidence of another manager can still change the
// ownership.
func (r *Resource) Vettable() bool {
	return r.Ownership == "account" || slices.Contains(r.Evidence, OwnerUnverified)
}

// DoubtStacks records that a stack could have the resource without listing it.
func (r *Resource) DoubtStacks() {
	if r.Vettable() {
		r.Ownership, r.Evidence = "unknown", []string{"stack-operation-pending"}
	}
}

// VetStacks records whether a complete list of all stack resources in the region
// names the resource. Only VetControllers can show that no other tool does.
func (r *Resource) VetStacks(member bool) {
	if !r.Vettable() {
		return
	}
	if member {
		r.Ownership, r.Evidence = "external", []string{"cloudformation-stack-member"}
	} else {
		r.Evidence = append(r.Evidence, StacksInspected)
	}
}

// PhysicalIDs returns the names by which CloudFormation and Cloud Control know
// an object. An empty name means that the observation does not have it.
func PhysicalIDs(kind string, r *Resource) []string {
	switch kind {
	case "aws_db_instance":
		// The key is the immutable resource ID.
		return []string{r.Name}
	case "aws_eks_pod_identity_association":
		_, id, _ := strings.Cut(r.ID, ",")
		return []string{id}
	case "aws_security_group":
		// A template without a VPC gets the name.
		return []string{r.ID, r.Name}
	case "aws_eks_identity_provider_config":
		// Cloud Control joins the parts of its key in this order.
		cluster, name, _ := strings.Cut(r.ID, ":")
		return []string{r.ID, name + "|" + cluster + "|oidc"}
	}
	return []string{r.ID}
}

// PhysicalNames returns the whole ID and its last part: another tool can record
// a name where a scan has an ARN, and join a compound key in another way. Two
// objects match if they share either, also if their types differ. That prefers
// a false match over a missed one.
func PhysicalNames(id string) [2]string {
	id = strings.ToLower(id)
	return [2]string{id, id[strings.LastIndexAny(id, "/:|")+1:]}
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

// controllerTag returns a code for a recognized manager. Otherwise it reports
// whether the tag shows no sign of one.
func controllerTag(key, value string) (code string, unmanaged bool) {
	prefixed := func(prefixes ...string) bool {
		return slices.ContainsFunc(prefixes, func(p string) bool { return strings.HasPrefix(key, p) })
	}
	switch key {
	case "":
		return "", false // Not a valid tag, so the list is damaged.
	case "eks:nodegroup-name":
		return "eks-nodegroup-tag", false
	case "AmazonECSManaged":
		return "ecs-managed-tag", false
	case "ManagedByAmazonSageMakerResource", "AWSNetworkFirewallManaged", "AWSBatchServiceTag", "FMManaged", "GuardDutyManaged":
		return "aws-service-tag", false
	case "aws:elasticfilesystem:default-backup":
		return "", true // Records the backup setting, not a manager.
	case "karpenter.sh/nodepool", "karpenter.sh/nodeclaim", "karpenter.sh/provisioner-name", "karpenter.sh/managed-by", "karpenter.k8s.aws/ec2nodeclass":
		// Users set karpenter.sh/discovery on their own subnets and groups.
		return "karpenter-tag", false
	}
	switch {
	case prefixed("aws:cloudformation:"):
		return "cloudformation-stack-tag", false
	case prefixed("aws:servicecatalog:"):
		return "service-catalog-tag", false
	case prefixed("aws:eks:", "aws:ecs:", "aws:autoscaling:", "aws:elasticmapreduce:", "aws:secretsmanager:owningService", "aws:rds:primaryDB", "aws:dlm:", "application-autoscaling:"):
		return "aws-service-tag", false
	case prefixed("aws:"):
		// Only AWS writes this namespace, but some of its tags record an
		// origin, such as a restored backup, rather than a manager.
		return "", false
	case prefixed("k8s.io/cluster-autoscaler/"):
		return "", false // The autoscaler can change the size and end instances.
	case prefixed("kubernetes.io/cluster/"):
		// Terraform modules also mark their own resources as owned.
		return "", value != "owned"
	case KubernetesTag(key, value),
		// The EFS CSI driver marks the access points that it provisions.
		prefixed("eks:", "services.k8s.aws/", "crossplane-", "efs.csi.aws.com/"),
		prefixed("sigs.k8s.io/cluster-api-provider-aws/cluster/") && value == "owned":
		return "kubernetes-controller-tag", false
	}
	name := strings.NewReplacer("-", "", "_", "").Replace(strings.ToLower(key[strings.LastIndexByte(key, '/')+1:]))
	if name != "managedby" {
		return "", true
	}
	switch strings.NewReplacer("-", "", "_", "", " ", "").Replace(strings.ToLower(value)) {
	case "externalsecrets":
		return "external-secrets-tag", false
	case "ack", "awscdk", "cdk", "cloudformation", "crossplane", "helm", "pulumi":
		return "managed-by-tag", false
	case "terraform", "opentofu", "tofu", "terragrunt", "terraformcloud", "terraformenterprise", "hcpterraform":
		return "", true
	}
	return "", false // Often a team name, but possibly a controller.
}
