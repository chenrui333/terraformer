// SPDX-License-Identifier: Apache-2.0

package inventory

import (
	"slices"
	"testing"
)

func TestVetControllers(t *testing.T) {
	for _, tc := range []struct {
		name, ownership string
		tags            map[string]string
		evidence        []string
	}{
		{"not reported", "account", nil, []string{"caller-account"}},
		{"untagged", "account", map[string]string{}, []string{"caller-account", TagsInspected}},
		{"ordinary", "account", map[string]string{"team": "data", "managed-by": "Terraform", "kubernetes.io/cluster/dev": "shared"}, []string{"caller-account", TagsInspected}},
		{"External Secrets", "external", map[string]string{"managed-by": "external-secrets", "team": "data"}, []string{"external-secrets-tag"}},
		{"other manager", "external", map[string]string{"app.kubernetes.io/managed-by": "Helm"}, []string{"managed-by-tag"}},
		{"manager spelling", "external", map[string]string{"ManagedBy": "pulumi"}, []string{"managed-by-tag"}},
		{"unnamed manager", "account", map[string]string{"managed_by": ""}, []string{"caller-account"}},
		{"unfamiliar manager", "account", map[string]string{"managed-by": "platform-team"}, []string{"caller-account"}},
		{"negated Terraform", "account", map[string]string{"managed-by": "not-terraform"}, []string{"caller-account"}},
		{"Terraform module name", "account", map[string]string{"managed-by": "terraform-controller"}, []string{"caller-account"}},
		{"OpenTofu", "account", map[string]string{"managed_by": " OpenTofu "}, []string{"caller-account", TagsInspected}},
		{"HCP Terraform", "account", map[string]string{"managed-by": "Terraform Cloud"}, []string{"caller-account", TagsInspected}},
		{"EFS backup setting", "account", map[string]string{"aws:elasticfilesystem:default-backup": "enabled"}, []string{"caller-account", TagsInspected}},
		{"Data Lifecycle Manager", "external", map[string]string{"aws:dlm:lifecycle-policy-id": "policy-1"}, []string{"aws-service-tag"}},
		{"Cluster Autoscaler", "account", map[string]string{"k8s.io/cluster-autoscaler/enabled": "true", "k8s.io/cluster-autoscaler/prod": "owned"}, []string{"caller-account"}},
		{"SageMaker domain", "external", map[string]string{"ManagedByAmazonSageMakerResource": "x"}, []string{"aws-service-tag"}},
		{"GuardDuty", "external", map[string]string{"GuardDutyManaged": "true"}, []string{"aws-service-tag"}},
		{"Terragrunt", "account", map[string]string{"ManagedBy": "terragrunt"}, []string{"caller-account", TagsInspected}},
		{"reserved origin", "account", map[string]string{"aws:backup:source-resource": "x"}, []string{"caller-account"}},
		{"CloudFormation", "external", map[string]string{"aws:cloudformation:stack-id": "x", "aws:cloudformation:logical-id": "y"}, []string{"cloudformation-stack-tag"}},
		{"Service Catalog", "external", map[string]string{"aws:servicecatalog:provisionedProductArn": "x"}, []string{"service-catalog-tag"}},
		{"AWS service", "external", map[string]string{"aws:secretsmanager:owningService": "rds"}, []string{"aws-service-tag"}},
		{"EKS", "external", map[string]string{"aws:eks:cluster-name": "dev"}, []string{"aws-service-tag"}},
		{"EKS node", "external", map[string]string{"eks:cluster-name": "dev"}, []string{"kubernetes-controller-tag"}},
		{"node group", "external", map[string]string{"eks:nodegroup-name": "dev"}, []string{"eks-nodegroup-tag"}},
		{"ECS", "external", map[string]string{"AmazonECSManaged": ""}, []string{"ecs-managed-tag"}},
		{"Karpenter", "external", map[string]string{"karpenter.sh/nodepool": "dev"}, []string{"karpenter-tag"}},
		{"Karpenter discovery", "account", map[string]string{"karpenter.sh/discovery": "dev", "kubernetes.io/role/elb": "1"}, []string{"caller-account", TagsInspected}},
		{"cluster module", "account", map[string]string{"kubernetes.io/cluster/dev": "owned"}, []string{"caller-account"}},
		{"load balancer controller", "external", map[string]string{"kubernetes.io/cluster/dev": "owned", "elbv2.k8s.aws/cluster": "dev"}, []string{"kubernetes-controller-tag"}},
		{"Cluster API", "external", map[string]string{"sigs.k8s.io/cluster-api-provider-aws/cluster/dev": "owned"}, []string{"kubernetes-controller-tag"}},
		{"ACK and Crossplane", "external", map[string]string{"services.k8s.aws/namespace": "dev", "crossplane-kind": "x"}, []string{"kubernetes-controller-tag"}},
		{"several", "external", map[string]string{"managed-by": "external-secrets", "aws:cloudformation:stack-name": "x"}, []string{"cloudformation-stack-tag", "external-secrets-tag"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := Resource{Ownership: "account", Evidence: []string{"caller-account"}}
			r.VetControllers(tc.tags)
			if r.Ownership != tc.ownership || !slices.Equal(r.Evidence, tc.evidence) {
				t.Fatal(r)
			}
		})
	}
	(*Resource)(nil).VetControllers(map[string]string{}) // A rejected observation.
	// Tags cannot strengthen or replace evidence of foreign ownership.
	r := Resource{Ownership: "external", OwnerAccount: "210987654321", Evidence: []string{"foreign-account"}}
	r.VetControllers(map[string]string{"managed-by": "external-secrets"})
	if !slices.Equal(r.Evidence, []string{"foreign-account"}) {
		t.Fatal(r)
	}
}

func TestVetControllersAgain(t *testing.T) {
	clean, doubt, managed := map[string]string{"team": "data"}, map[string]string{"managed-by": "platform-team"}, map[string]string{"managed-by": "helm"}
	for _, tc := range []struct {
		name, ownership string
		first, second   map[string]string
		evidence        []string
	}{
		{"both clean", "account", clean, map[string]string{}, []string{"caller-account", TagsInspected}},
		{"later doubt", "account", clean, doubt, []string{"caller-account"}},
		{"later omission", "account", clean, nil, []string{"caller-account"}},
		{"later manager", "external", clean, managed, []string{"managed-by-tag"}},
		{"earlier doubt", "account", doubt, clean, []string{"caller-account"}},
		{"earlier omission", "account", nil, clean, []string{"caller-account"}},
		{"manager after an omission", "external", nil, managed, []string{"managed-by-tag"}},
		{"earlier manager", "external", managed, clean, []string{"managed-by-tag"}},
	} {
		r := Resource{Ownership: "account", Evidence: []string{"caller-account"}}
		r.VetControllers(tc.first)
		r.VetControllersAgain(tc.second)
		if r.Ownership != tc.ownership || !slices.Equal(r.Evidence, tc.evidence) {
			t.Errorf("%s: %+v", tc.name, r)
		}
	}
}
