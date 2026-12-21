// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/aws/aws-sdk-go-v2/service/eks"
	"github.com/aws/aws-sdk-go-v2/service/eks/types"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/tfcompat"
)

var eksAllowEmptyValues = []string{"tags."}

var eksClusterScopedResourceTypes = map[string]struct{ separator, field string }{
	"eks_access_entry":              {":", "principal_arn"},
	"eks_access_policy_association": {"#", "principal_arn"},
	"eks_addon":                     {":", "addon_name"},
	"eks_fargate_profile":           {":", "fargate_profile_name"},
	"eks_identity_provider_config":  {":", "identity_provider_config_name"},
	"eks_node_group":                {":", "node_group_name"},
	"eks_pod_identity_association":  {",", "association_id"},
}

type EksGenerator struct {
	AWSService
}

func eksResourceName(parts ...string) string {
	nonEmptyParts := []string{}
	for _, part := range parts {
		if part != "" {
			nonEmptyParts = append(nonEmptyParts, part)
		}
	}
	return strings.Join(nonEmptyParts, "-")
}

func eksArnName(arn string) string {
	parts := strings.SplitN(arn, ":", 6)
	if len(parts) != 6 {
		return arn
	}
	return eksResourceName(parts[4], parts[5])
}

func eksAccessEntriesUnsupported(err error) bool {
	var invalidRequest *types.InvalidRequestException
	return errors.As(err, &invalidRequest) && strings.Contains(invalidRequest.ErrorMessage(), "authentication mode") &&
		strings.Contains(invalidRequest.ErrorMessage(), "API_AND_CONFIG_MAP")
}

// Only EKS filters narrow EKS discovery. A nil scope means all types; a nil
// set within it means a selected type needs all clusters.
type eksScope map[string]map[string]bool

func eksDiscoveryScope(filters []terraformutils.ResourceFilter) eksScope {
	var scope eksScope
	for _, filter := range filters {
		name := normalizeAWSFilterServiceName(filter.ServiceName)
		if _, ok := eksClusterScopedResourceTypes[name]; !ok && name != "eks_cluster" {
			continue
		}
		if scope == nil {
			scope = eksScope{}
		}
		scope[name] = nil
	}
	for name := range scope {
		if name == "eks_cluster" {
			scope[name] = awsLookupValues(filters, name, "id", "name")
			continue
		}
		clusters := awsLookupValues(filters, name, "cluster_name")
		ids := awsLookupValues(filters, name, "id")
		key := eksClusterScopedResourceTypes[name]
		children := awsLookupValues(filters, name, key.field)
		if children != nil && len(children) == 0 {
			scope[name] = children
			continue
		}
		if ids == nil {
			scope[name] = clusters
			continue
		}
		// Match every applicable selector before calling a child API. A
		// composite ID and its cluster/child names aren't equivalent keys.
		scope[name] = map[string]bool{}
		for id := range ids {
			cluster, child, ok := strings.Cut(id, key.separator)
			if !ok || cluster == "" || clusters != nil && !clusters[cluster] {
				continue
			}
			if name == "eks_access_policy_association" {
				child, _, _ = strings.Cut(child, "#")
			}
			if child != "" && (children == nil || children[child]) {
				scope[name][cluster] = true
			}
		}
	}
	return scope
}

func (s eksScope) includes(name, cluster string) bool {
	clusters, selected := s[name]
	return s == nil || selected && (clusters == nil || clusters[cluster])
}

func (s eksScope) childClusters() ([]string, bool) {
	if names, parent := s["eks_cluster"]; s == nil || parent && (names == nil || len(names) > 0) {
		return nil, false
	}
	clusters := map[string]bool{}
	for _, selected := range s {
		if selected == nil {
			return nil, false
		}
		maps.Copy(clusters, selected)
	}
	return slices.Sorted(maps.Keys(clusters)), true
}

func (g *EksGenerator) getNodeGroups(clusterName string, svc *eksSDKReader) error {
	seen := awsPageTokens{}
	p := eks.NewListNodegroupsPaginator(svc, &eks.ListNodegroupsInput{
		ClusterName: &clusterName,
	})
	for p.HasMorePages() {
		page, e := p.NextPage(context.TODO())
		if e != nil {
			return e
		}
		if err := seen.check("ListNodegroups", page.NextToken, false); err != nil {
			return err
		}
		for _, nodeGroupName := range page.Nodegroups {
			g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
				fmt.Sprintf("%s:%s", clusterName, nodeGroupName),
				awsResourceNameWithLengths(clusterName, nodeGroupName),
				"aws_eks_node_group",
				"aws",
				eksAllowEmptyValues,
			))
		}
	}
	return nil
}

func (g *EksGenerator) getAddons(clusterName string, svc *eksSDKReader) error {
	seen := awsPageTokens{}
	p := eks.NewListAddonsPaginator(svc, &eks.ListAddonsInput{
		ClusterName: &clusterName,
	})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("ListAddons", page.NextToken, false); err != nil {
			return err
		}
		for _, addonName := range page.Addons {
			g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
				fmt.Sprintf("%s:%s", clusterName, addonName),
				eksResourceName(clusterName, addonName),
				"aws_eks_addon",
				"aws",
				eksAllowEmptyValues,
			))
		}
	}
	return nil
}

func (g *EksGenerator) getFargateProfiles(clusterName string, svc *eksSDKReader) error {
	seen := awsPageTokens{}
	p := eks.NewListFargateProfilesPaginator(svc, &eks.ListFargateProfilesInput{
		ClusterName: &clusterName,
	})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("ListFargateProfiles", page.NextToken, false); err != nil {
			return err
		}
		for _, profileName := range page.FargateProfileNames {
			g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
				fmt.Sprintf("%s:%s", clusterName, profileName),
				eksResourceName(clusterName, profileName),
				"aws_eks_fargate_profile",
				"aws",
				eksAllowEmptyValues,
			))
		}
	}
	return nil
}

func (g *EksGenerator) getIdentityProviderConfigs(clusterName string, svc *eksSDKReader) error {
	seen := awsPageTokens{}
	p := eks.NewListIdentityProviderConfigsPaginator(svc, &eks.ListIdentityProviderConfigsInput{
		ClusterName: &clusterName,
	})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("ListIdentityProviderConfigs", page.NextToken, false); err != nil {
			return err
		}
		for _, config := range page.IdentityProviderConfigs {
			configName := StringValue(config.Name)
			if configName == "" || !strings.EqualFold(StringValue(config.Type), "oidc") {
				continue
			}
			g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
				fmt.Sprintf("%s:%s", clusterName, configName),
				eksResourceName(clusterName, configName),
				"aws_eks_identity_provider_config",
				"aws",
				eksAllowEmptyValues,
			))
		}
	}
	return nil
}

func (g *EksGenerator) getPodIdentityAssociations(clusterName string, svc *eksSDKReader) error {
	seen := awsPageTokens{}
	p := eks.NewListPodIdentityAssociationsPaginator(svc, &eks.ListPodIdentityAssociationsInput{
		ClusterName: &clusterName,
	})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("ListPodIdentityAssociations", page.NextToken, false); err != nil {
			return err
		}
		for _, association := range page.Associations {
			associationID := StringValue(association.AssociationId)
			// Add-on owned associations are already inline on aws_eks_addon.
			if associationID == "" || StringValue(association.OwnerArn) != "" {
				continue
			}
			resource := terraformutils.NewSimpleResource(
				fmt.Sprintf("%s,%s", clusterName, associationID),
				eksResourceName(clusterName, StringValue(association.Namespace), StringValue(association.ServiceAccount), associationID),
				"aws_eks_pod_identity_association",
				"aws",
				eksAllowEmptyValues,
			)
			// Import splits the tuple into cluster_name and association_id;
			// the framework Read uses both and keeps only the latter as id.
			resource.InstanceState.Meta = map[string]any{tfcompat.MetaKeyImportBeforeRead: true}
			g.Resources = append(g.Resources, resource)
		}
	}
	return nil
}

func (g *EksGenerator) getAccessEntries(clusterName string, svc *eksSDKReader, entries, policies bool) error {
	policyIDs := awsLookupValues(g.Filter, "eks_access_policy_association", "id")
	principals := awsLookupValues(g.Filter, "eks_access_policy_association", "principal_arn")
	seen := awsPageTokens{}
	p := eks.NewListAccessEntriesPaginator(svc, &eks.ListAccessEntriesInput{
		ClusterName: &clusterName,
	})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			// CONFIG_MAP authentication clusters reject this API but can still import
			// clusters, node groups, add-ons, and other EKS resources.
			if len(seen) == 0 && eksAccessEntriesUnsupported(err) {
				return nil
			}
			return err
		}
		if err := seen.check("ListAccessEntries", page.NextToken, false); err != nil {
			return err
		}
		for _, principalArn := range page.AccessEntries {
			if entries {
				g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
					fmt.Sprintf("%s:%s", clusterName, principalArn),
					eksResourceName(clusterName, eksArnName(principalArn)),
					"aws_eks_access_entry",
					"aws",
					eksAllowEmptyValues,
				))
			}
			if !policies || principals != nil && !principals[principalArn] || strings.Contains(principalArn, "#") {
				continue
			}
			if policyIDs != nil && !eksPolicySelected(policyIDs, clusterName, principalArn) {
				continue
			}
			if err := g.getAccessPolicyAssociations(clusterName, principalArn, svc); err != nil {
				return err
			}
		}
	}
	return nil
}

func eksPolicySelected(ids map[string]bool, cluster, principal string) bool {
	prefix := cluster + "#" + principal + "#"
	for id := range ids {
		if strings.HasPrefix(id, prefix) {
			return true
		}
	}
	return false
}

func (g *EksGenerator) getAccessPolicyAssociations(clusterName, principalArn string, svc *eksSDKReader) error {
	seen := awsPageTokens{}
	var nextToken *string
	for {
		page, err := svc.ListAssociatedAccessPolicies(context.TODO(), &eks.ListAssociatedAccessPoliciesInput{
			ClusterName:  &clusterName,
			PrincipalArn: &principalArn,
			NextToken:    nextToken,
		})
		if err != nil {
			return err
		}
		if err := seen.check("ListAssociatedAccessPolicies", page.NextToken, false); err != nil {
			return err
		}
		for _, policy := range page.AssociatedAccessPolicies {
			policyArn := StringValue(policy.PolicyArn)
			if policyArn == "" {
				continue
			}
			g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
				fmt.Sprintf("%s#%s#%s", clusterName, principalArn, policyArn),
				eksResourceName(clusterName, eksArnName(principalArn), eksArnName(policyArn)),
				"aws_eks_access_policy_association",
				"aws",
				eksAllowEmptyValues,
			))
		}
		nextToken = page.NextToken
		if !awsHasMorePages(nextToken) {
			break
		}
	}
	return nil
}

func (g *EksGenerator) InitResources() error {
	config, e := g.generateConfig()
	if e != nil {
		return e
	}
	svc := (*eksSDKReader)(eks.NewFromConfig(config))
	scope := eksDiscoveryScope(g.Filter)
	if clusters, scoped := scope.childClusters(); scoped {
		return g.loadClusters(svc, scope, clusters)
	}
	seen := awsPageTokens{}
	p := eks.NewListClustersPaginator(svc, &eks.ListClustersInput{})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		if err := seen.check("ListClusters", page.NextToken, false); err != nil {
			return err
		}
		if err := g.loadClusters(svc, scope, page.Clusters); err != nil {
			return err
		}
	}
	return nil
}

func (g *EksGenerator) loadClusters(svc *eksSDKReader, scope eksScope, clusters []string) error {
	loaders := []struct {
		name string
		load func(string, *eksSDKReader) error
	}{
		{"eks_node_group", g.getNodeGroups},
		{"eks_addon", g.getAddons},
		{"eks_fargate_profile", g.getFargateProfiles},
		{"eks_identity_provider_config", g.getIdentityProviderConfigs},
		{"eks_pod_identity_association", g.getPodIdentityAssociations},
	}
	for _, cluster := range clusters {
		for _, loader := range loaders {
			if scope.includes(loader.name, cluster) {
				if err := loader.load(cluster, svc); err != nil {
					return err
				}
			}
		}
		entries := scope.includes("eks_access_entry", cluster)
		policies := scope.includes("eks_access_policy_association", cluster)
		if entries || policies {
			if err := g.getAccessEntries(cluster, svc, entries, policies); err != nil {
				return err
			}
		}
		if scope.includes("eks_cluster", cluster) {
			g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
				cluster, cluster, "aws_eks_cluster", "aws", eksAllowEmptyValues,
			))
		}
	}
	return nil
}

type eksPrincipal struct {
	cluster string
	arn     string
}

func (g *EksGenerator) PostRefreshCleanup() {
	// Only matching workload roles prove that an EC2/Fargate access entry is
	// implicit. Self-managed nodes may have the same access entry type.
	managed := map[eksPrincipal]bool{}
	for _, resource := range g.Resources {
		attrs := resource.InstanceState.Attributes
		switch resource.InstanceInfo.Type {
		case "aws_eks_node_group":
			managed[eksPrincipal{attrs["cluster_name"], attrs["node_role_arn"]}] = true
		case "aws_eks_fargate_profile":
			managed[eksPrincipal{attrs["cluster_name"], attrs["pod_execution_role_arn"]}] = true
		}
	}
	g.Resources = slices.DeleteFunc(g.Resources, func(resource terraformutils.Resource) bool {
		attrs := resource.InstanceState.Attributes
		switch resource.InstanceInfo.Type {
		case "aws_eks_node_group", "aws_eks_fargate_profile", "aws_eks_identity_provider_config":
			return attrs["status"] != "ACTIVE"
		case "aws_eks_access_entry":
			switch attrs["type"] {
			case "EC2_LINUX", "EC2_WINDOWS", "FARGATE_LINUX":
				return managed[eksPrincipal{attrs["cluster_name"], attrs["principal_arn"]}]
			}
		}
		return false
	})
	g.Service.PostRefreshCleanup()
}

func (g *EksGenerator) PostConvertHook() error {
	clusters := map[string]string{}
	entries := map[eksPrincipal]string{}
	for _, resource := range g.Resources {
		switch resource.InstanceInfo.Type {
		case "aws_eks_cluster":
			name, _ := resource.Item["name"].(string)
			clusters[name] = "${aws_eks_cluster." + resource.ResourceName + ".name}"
		case "aws_eks_access_entry":
			cluster, _ := resource.Item["cluster_name"].(string)
			arn, _ := resource.Item["principal_arn"].(string)
			entries[eksPrincipal{cluster, arn}] = "${aws_eks_access_entry." + resource.ResourceName + ".principal_arn}"
		}
	}
	for _, resource := range g.Resources {
		if _, ok := eksClusterScopedResourceTypes[normalizeAWSFilterServiceName(resource.InstanceInfo.Type)]; !ok {
			continue
		}
		cluster, _ := resource.Item["cluster_name"].(string)
		if resource.InstanceInfo.Type == "aws_eks_access_policy_association" {
			arn, _ := resource.Item["principal_arn"].(string)
			if ref, ok := entries[eksPrincipal{cluster, arn}]; ok {
				resource.Item["principal_arn"] = ref
			}
		}
		if ref, ok := clusters[cluster]; ok {
			resource.Item["cluster_name"] = ref
		}
		if resource.InstanceInfo.Type == "aws_eks_node_group" {
			eksNodeGroupConfig(resource.Item)
		}
	}
	return nil
}

func eksNodeGroupConfig(item map[string]any) {
	delete(item, "node_group_name_prefix")
	if blocks, _ := item["launch_template"].([]any); len(blocks) > 0 {
		template := blocks[0].(map[string]any)
		if name, _ := template["name"].(string); name != "" {
			delete(template, "id")
		}
	}
	// SDKv2 fills absent numeric alternatives with zero. Zero is invalid
	// for both count and percentage, but is meaningful for scaling_config.
	for _, block := range []string{"update_config", "node_repair_config"} {
		blocks, _ := item[block].([]any)
		if len(blocks) == 0 {
			continue
		}
		config := blocks[0].(map[string]any)
		for field, value := range config {
			if value == "0" {
				delete(config, field)
			}
		}
	}
}
