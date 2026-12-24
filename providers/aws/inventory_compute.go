//go:build !tfm_select || !tfm_aws || !tfm_aws_core

// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/aws/arn"
	"github.com/aws/aws-sdk-go-v2/service/autoscaling"
	"github.com/aws/aws-sdk-go-v2/service/configservice"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/ecs"
	ecstypes "github.com/aws/aws-sdk-go-v2/service/ecs/types"
	"github.com/aws/aws-sdk-go-v2/service/eks"
	"github.com/chenrui333/terraformer/internal/inventory"
)

func init() {
	for _, kind := range []string{"aws_eks_cluster", "aws_eks_node_group", "aws_eks_addon", "aws_eks_pod_identity_association", "aws_eks_access_entry", "aws_eks_access_policy_association"} {
		registerInventory(kind, "eks:ListClusters", inventoryEKS)
	}
	registerInventory("aws_autoscaling_group", "autoscaling:DescribeAutoScalingGroups", inventoryASG)
	registerInventory("aws_launch_template", "ec2:DescribeLaunchTemplates", inventoryLaunchTemplates)
	registerInventory("aws_ecs_cluster", "ecs:ListClusters", inventoryECS)
	registerInventory("aws_ecs_service", "ecs:ListClusters", inventoryECS)
	registerInventory("aws_ecs_task_definition", "ecs:ListTaskDefinitions", inventoryECSDefinitions)
	registerInventory("aws_lambda_function", "config:SelectResourceConfig", inventoryLambda)
}

var errComputeMetadata = errors.New("missing or inconsistent compute inventory metadata")

// Validate parent identities too: a repeated parent with no children would
// otherwise pass snapshot normalization and masquerade as a complete scan.
func computeNames(ctx context.Context, c *inventory.Collection, list func(*string) ([]string, *string, error), visit func(string) error) error {
	seen := map[string]bool{}
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		names, next, err := list(token)
		if err != nil {
			return nil, err
		}
		if names == nil {
			return nil, errComputeMetadata
		}
		for _, name := range names {
			if name == "" || seen[name] {
				return nil, errComputeMetadata
			}
			seen[name] = true
			if err := visit(name); err != nil {
				c.Status = inventory.Incomplete
				return nil, err
			}
		}
		return next, nil
	})
}

func computeARN(raw, service, region, account string) string {
	a, err := arn.Parse(raw)
	if err != nil || a.Partition == "" || a.Service != service || a.Region != region || a.AccountID != account {
		return ""
	}
	return a.Resource
}

func computeLinks(r *inventory.Resource, relation, kind string, ids ...string) {
	for _, id := range ids {
		if id != "" {
			r.Links = append(r.Links, inventory.Link{Relation: relation, Type: kind, ID: id})
		}
	}
}

func computePrincipal(r *inventory.Resource, relation, raw string) error {
	a, err := arn.Parse(raw)
	kind, path, ok := strings.Cut(a.Resource, "/")
	if err != nil || a.Partition == "" || a.Service != "iam" || a.Region != "" || len(a.AccountID) != 12 || strings.Trim(a.AccountID, "0123456789") != "" || !ok || (kind != "role" && (relation != "principal" || kind != "user")) || path == "" || strings.HasSuffix(path, "/") {
		return errComputeMetadata
	}
	r.Links = append(r.Links, inventory.Link{Relation: relation, Type: "aws_iam_" + kind, ID: arnLastSegment(path, "/"), Region: "global", Account: a.AccountID})
	return nil
}

func computeStatus(r *inventory.Resource, status string) {
	if status != "ACTIVE" {
		r.Ownership = "unknown"
		r.Evidence = []string{"not-active"}
	}
}

func inventoryEKS(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	client := eks.NewFromConfig(cfg)
	lists := (*eksSDKReader)(client)
	return computeNames(ctx, c, func(t *string) ([]string, *string, error) {
		p, err := lists.ListClusters(ctx, &eks.ListClustersInput{NextToken: t})
		if err != nil {
			return nil, nil, err
		}
		return p.Clusters, p.NextToken, nil
	}, func(cluster string) error {
		switch c.Type {
		case "aws_eks_cluster":
			p, err := client.DescribeCluster(ctx, &eks.DescribeClusterInput{Name: &cluster})
			if err != nil {
				return err
			}
			v := p.Cluster
			if v == nil || aws.ToString(v.Name) != cluster || computeARN(aws.ToString(v.Arn), "eks", cfg.Region, account) != "cluster/"+cluster {
				return errComputeMetadata
			}
			config := map[string]string{"version": aws.ToString(v.Version)}
			r := addObservation(c, account, cluster, cluster, account, false, config)
			computeStatus(r, string(v.Status))
			if v.AccessConfig != nil {
				config["authentication_mode"] = string(v.AccessConfig.AuthenticationMode)
			}
			if net := v.ResourcesVpcConfig; net != nil {
				config["endpoint_private_access"] = strconv.FormatBool(net.EndpointPrivateAccess)
				config["endpoint_public_access"] = strconv.FormatBool(net.EndpointPublicAccess)
				computeLinks(r, "network", "aws_vpc", aws.ToString(net.VpcId))
				computeLinks(r, "subnet", "aws_subnet", net.SubnetIds...)
				computeLinks(r, "security-group", "aws_security_group", net.SecurityGroupIds...)
				computeLinks(r, "cluster-security-group", "aws_security_group", aws.ToString(net.ClusterSecurityGroupId))
			}
			return computePrincipal(r, "cluster-role", aws.ToString(v.RoleArn))
		case "aws_eks_node_group":
			return computeNames(ctx, c, func(t *string) ([]string, *string, error) {
				p, err := lists.ListNodegroups(ctx, &eks.ListNodegroupsInput{ClusterName: &cluster, NextToken: t})
				if err != nil {
					return nil, nil, err
				}
				return p.Nodegroups, p.NextToken, nil
			}, func(name string) error {
				p, err := client.DescribeNodegroup(ctx, &eks.DescribeNodegroupInput{ClusterName: &cluster, NodegroupName: &name})
				if err != nil {
					return err
				}
				v := p.Nodegroup
				if v == nil || aws.ToString(v.ClusterName) != cluster || aws.ToString(v.NodegroupName) != name || !strings.HasPrefix(computeARN(aws.ToString(v.NodegroupArn), "eks", cfg.Region, account), "nodegroup/"+cluster+"/"+name+"/") {
					return errComputeMetadata
				}
				r := addObservation(c, account, cluster+":"+name, name, account, false, map[string]string{"version": aws.ToString(v.Version), "capacity_type": string(v.CapacityType), "ami_type": string(v.AmiType)})
				computeStatus(r, string(v.Status))
				computeLinks(r, "cluster", "aws_eks_cluster", cluster)
				computeLinks(r, "subnet", "aws_subnet", v.Subnets...)
				if v.Resources != nil {
					for _, g := range v.Resources.AutoScalingGroups {
						computeLinks(r, "backing-group", "aws_autoscaling_group", aws.ToString(g.Name))
					}
				}
				if v.LaunchTemplate != nil {
					computeLinks(r, "launch-template", "aws_launch_template", aws.ToString(v.LaunchTemplate.Id))
				}
				return computePrincipal(r, "node-role", aws.ToString(v.NodeRole))
			})
		case "aws_eks_addon":
			return computeNames(ctx, c, func(t *string) ([]string, *string, error) {
				p, err := lists.ListAddons(ctx, &eks.ListAddonsInput{ClusterName: &cluster, NextToken: t})
				if err != nil {
					return nil, nil, err
				}
				return p.Addons, p.NextToken, nil
			}, func(name string) error {
				p, err := client.DescribeAddon(ctx, &eks.DescribeAddonInput{ClusterName: &cluster, AddonName: &name})
				if err != nil {
					return err
				}
				v := p.Addon
				if v == nil || aws.ToString(v.ClusterName) != cluster || aws.ToString(v.AddonName) != name || !strings.HasPrefix(computeARN(aws.ToString(v.AddonArn), "eks", cfg.Region, account), "addon/"+cluster+"/"+name+"/") {
					return errComputeMetadata
				}
				r := addObservation(c, account, cluster+":"+name, name, account, false, map[string]string{"addon_version": aws.ToString(v.AddonVersion)})
				computeStatus(r, string(v.Status))
				computeLinks(r, "cluster", "aws_eks_cluster", cluster)
				if v.ServiceAccountRoleArn != nil {
					return computePrincipal(r, "service-account-role", *v.ServiceAccountRoleArn)
				}
				return nil
			})
		case "aws_eks_pod_identity_association":
			return inventoryPodIdentities(ctx, client, c, account, cfg.Region, cluster)
		default:
			return inventoryEKSAccess(ctx, client, c, account, cfg.Region, cluster)
		}
	})
}

func inventoryPodIdentities(ctx context.Context, client *eks.Client, c *inventory.Collection, account, region, cluster string) error {
	return inventoryPages(ctx, c, func(t *string) (*string, error) {
		p, err := (*eksSDKReader)(client).ListPodIdentityAssociations(ctx, &eks.ListPodIdentityAssociationsInput{ClusterName: &cluster, NextToken: t})
		if err != nil {
			return nil, err
		}
		if p.Associations == nil {
			return nil, errComputeMetadata
		}
		for _, summary := range p.Associations {
			id := aws.ToString(summary.AssociationId)
			if id == "" {
				return nil, errComputeMetadata
			}
			out, err := client.DescribePodIdentityAssociation(ctx, &eks.DescribePodIdentityAssociationInput{ClusterName: &cluster, AssociationId: &id})
			if err != nil {
				return nil, err
			}
			v := out.Association
			if v == nil || aws.ToString(v.ClusterName) != cluster || aws.ToString(v.AssociationId) != id || computeARN(aws.ToString(v.AssociationArn), "eks", region, account) != "podidentityassociation/"+cluster+"/"+id || aws.ToString(v.Namespace) == "" || aws.ToString(v.ServiceAccount) == "" {
				return nil, errComputeMetadata
			}
			owner := aws.ToString(v.OwnerArn)
			if summary.OwnerArn != nil && owner != *summary.OwnerArn {
				return nil, errComputeMetadata
			}
			r := addObservation(c, account, cluster+","+id, *v.ServiceAccount, account, owner != "", map[string]string{"cluster_name": cluster, "namespace": *v.Namespace, "service_account": *v.ServiceAccount, "role_arn": aws.ToString(v.RoleArn)})
			computeLinks(r, "cluster", "aws_eks_cluster", cluster)
			if owner != "" {
				parts := strings.Split(computeARN(owner, "eks", region, account), "/")
				if len(parts) == 4 && parts[0] == "addon" && parts[1] == cluster && parts[2] != "" {
					r.Evidence = []string{"eks-addon-owned"}
					computeLinks(r, "managed-by", "aws_eks_addon", cluster+":"+parts[2])
				}
			}
			if err := computePrincipal(r, "pod-role", aws.ToString(v.RoleArn)); err != nil {
				return nil, err
			}
			if v.TargetRoleArn != nil {
				if err := computePrincipal(r, "target-role", *v.TargetRoleArn); err != nil {
					return nil, err
				}
			}
		}
		return p.NextToken, nil
	})
}

func inventoryEKSAccess(ctx context.Context, client *eks.Client, c *inventory.Collection, account, region, cluster string) error {
	lists := (*eksSDKReader)(client)
	return computeNames(ctx, c, func(t *string) ([]string, *string, error) {
		p, err := lists.ListAccessEntries(ctx, &eks.ListAccessEntriesInput{ClusterName: &cluster, NextToken: t})
		if err != nil {
			return nil, nil, err
		}
		return p.AccessEntries, p.NextToken, nil
	}, func(principal string) error {
		entry := cluster + ":" + principal
		var ref inventory.Resource
		if err := computePrincipal(&ref, "principal", principal); err != nil {
			return err
		}
		if c.Type == "aws_eks_access_entry" {
			p, err := client.DescribeAccessEntry(ctx, &eks.DescribeAccessEntryInput{ClusterName: &cluster, PrincipalArn: &principal})
			if err != nil {
				return err
			}
			v := p.AccessEntry
			if v == nil || aws.ToString(v.ClusterName) != cluster || aws.ToString(v.PrincipalArn) != principal || !strings.HasPrefix(computeARN(aws.ToString(v.AccessEntryArn), "eks", region, account), "access-entry/"+cluster+"/") || aws.ToString(v.Type) == "" {
				return errComputeMetadata
			}
			r := addObservation(c, account, entry, "", account, false, map[string]string{"type": *v.Type})
			if *v.Type != "STANDARD" {
				r.Ownership = "unknown"
				r.Evidence = []string{"nonstandard-access-entry"}
			}
			r.Links = ref.Links
			computeLinks(r, "cluster", "aws_eks_cluster", cluster)
			return nil
		}
		if strings.Contains(principal, "#") {
			return errComputeMetadata
		}
		return inventoryPages(ctx, c, func(t *string) (*string, error) {
			p, err := lists.ListAssociatedAccessPolicies(ctx, &eks.ListAssociatedAccessPoliciesInput{ClusterName: &cluster, PrincipalArn: &principal, NextToken: t})
			if err != nil {
				return nil, err
			}
			if p.AssociatedAccessPolicies == nil || p.ClusterName != nil && *p.ClusterName != cluster || p.PrincipalArn != nil && *p.PrincipalArn != principal {
				return nil, errComputeMetadata
			}
			for _, v := range p.AssociatedAccessPolicies {
				policy := aws.ToString(v.PolicyArn)
				scope := v.AccessScope
				if !strings.HasPrefix(computeARN(policy, "eks", "", "aws"), "cluster-access-policy/") || scope == nil || scope.Type == "" {
					return nil, errComputeMetadata
				}
				config := map[string]string{"scope": string(scope.Type)}
				if len(scope.Namespaces) > 0 {
					slices.Sort(scope.Namespaces)
					config["namespaces"] = strings.Join(scope.Namespaces, ",")
				}
				// The policy belongs to AWS, and the principal may be in another account.
				// Neither proves who controls this attachment.
				r := inventory.Resource{ID: cluster + "#" + principal + "#" + policy, Ownership: "unknown", Config: config}
				computeLinks(&r, "access-entry", "aws_eks_access_entry", entry)
				c.Resources = append(c.Resources, r)
			}
			return p.NextToken, nil
		})
	})
}

func inventoryASG(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	svc := (*autoscalingSDKReader)(autoscaling.NewFromConfig(cfg))
	return inventoryPages(ctx, c, func(t *string) (*string, error) {
		p, err := svc.DescribeAutoScalingGroups(ctx, &autoscaling.DescribeAutoScalingGroupsInput{NextToken: t, IncludeInstances: aws.Bool(false), IncludeManagedResources: aws.Bool(true)})
		if err != nil {
			return nil, err
		}
		if p.AutoScalingGroups == nil {
			return nil, errComputeMetadata
		}
		for i := range p.AutoScalingGroups {
			v := &p.AutoScalingGroups[i]
			name := aws.ToString(v.AutoScalingGroupName)
			resource := computeARN(aws.ToString(v.AutoScalingGroupARN), "autoscaling", cfg.Region, account)
			if name == "" || !strings.HasPrefix(resource, "autoScalingGroup:") || !strings.HasSuffix(resource, ":autoScalingGroupName/"+name) || v.MinSize == nil || v.MaxSize == nil || v.DesiredCapacity == nil {
				return nil, errComputeMetadata
			}
			r := addObservation(c, account, name, name, account, false, map[string]string{"min_size": strconv.Itoa(int(*v.MinSize)), "max_size": strconv.Itoa(int(*v.MaxSize)), "desired_capacity": strconv.Itoa(int(*v.DesiredCapacity))})
			var controllers []string
			if v.Operator != nil {
				controllers = append(controllers, "autoscaling-operator-managed")
			}
			if managedNodeGroup(v.Tags) {
				controllers = append(controllers, "eks-nodegroup-tag")
			}
			for _, tag := range v.Tags {
				switch aws.ToString(tag.Key) {
				case "AmazonECSManaged":
					controllers = append(controllers, "ecs-managed-tag")
				case "aws:cloudformation:stack-id":
					controllers = append(controllers, "cloudformation-stack-tag")
				}
			}
			if len(controllers) != 0 {
				r.Ownership = "external"
				r.Evidence = controllers
			}
			for id := range strings.SplitSeq(aws.ToString(v.VPCZoneIdentifier), ",") {
				computeLinks(r, "subnet", "aws_subnet", strings.TrimSpace(id))
			}
			computeLinks(r, "target-group", "aws_lb_target_group", v.TargetGroupARNs...)
			if v.LaunchTemplate != nil {
				computeLinks(r, "launch-template", "aws_launch_template", aws.ToString(v.LaunchTemplate.LaunchTemplateId))
			}
			if mixed := v.MixedInstancesPolicy; mixed != nil && mixed.LaunchTemplate != nil {
				lt := mixed.LaunchTemplate
				if spec := lt.LaunchTemplateSpecification; spec != nil {
					computeLinks(r, "launch-template", "aws_launch_template", aws.ToString(spec.LaunchTemplateId))
				}
				for _, o := range lt.Overrides {
					if spec := o.LaunchTemplateSpecification; spec != nil {
						computeLinks(r, "launch-template", "aws_launch_template", aws.ToString(spec.LaunchTemplateId))
					}
				}
			}
		}
		return p.NextToken, nil
	})
}

func inventoryLaunchTemplates(ctx context.Context, cfg aws.Config, _ string, c *inventory.Collection) error {
	svc := (*ec2SDKReader)(ec2.NewFromConfig(cfg))
	return inventoryPages(ctx, c, func(t *string) (*string, error) {
		p, err := svc.DescribeLaunchTemplates(ctx, &ec2.DescribeLaunchTemplatesInput{NextToken: t, IncludeManagedResources: aws.Bool(true)})
		if err != nil {
			return nil, err
		}
		if p.LaunchTemplates == nil {
			return nil, errComputeMetadata
		}
		for _, v := range p.LaunchTemplates {
			if aws.ToString(v.LaunchTemplateId) == "" || aws.ToString(v.LaunchTemplateName) == "" || v.DefaultVersionNumber == nil || v.LatestVersionNumber == nil {
				return nil, errComputeMetadata
			}
			// CreatedBy identifies an actor, not necessarily the template owner.
			r := inventory.Resource{ID: *v.LaunchTemplateId, Name: *v.LaunchTemplateName, Ownership: "unknown", Config: map[string]string{"default_version": strconv.FormatInt(*v.DefaultVersionNumber, 10), "latest_version": strconv.FormatInt(*v.LatestVersionNumber, 10)}}
			if actor, err := arn.Parse(aws.ToString(v.CreatedBy)); err == nil && actor.Service == "sts" && strings.HasPrefix(actor.Resource, "assumed-role/AWSServiceRoleForAmazonEKSNodegroup/") {
				r.Ownership = "external"
				r.Evidence = []string{"eks-service-role-created"}
			}
			if v.Operator != nil && aws.ToBool(v.Operator.Managed) {
				r.Ownership = "external"
				r.Evidence = []string{"ec2-operator-managed"}
			}
			for _, tag := range v.Tags {
				switch aws.ToString(tag.Key) {
				case "eks:nodegroup-name":
					r.Ownership = "external"
					r.Evidence = append(r.Evidence, "eks-nodegroup-tag")
				case "karpenter.sh/nodepool", "karpenter.k8s.aws/ec2nodeclass":
					r.Ownership = "external"
					r.Evidence = append(r.Evidence, "karpenter-tag")
				case "aws:cloudformation:stack-id":
					r.Ownership = "external"
					r.Evidence = append(r.Evidence, "cloudformation-stack-tag")
				}
			}
			c.Resources = append(c.Resources, r)
		}
		return p.NextToken, nil
	})
}

func inventoryECS(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	svc := (*ecsSDKReader)(ecs.NewFromConfig(cfg))
	return computeNames(ctx, c, func(t *string) ([]string, *string, error) {
		p, err := svc.ListClusters(ctx, &ecs.ListClustersInput{NextToken: t})
		if err != nil {
			return nil, nil, err
		}
		return p.ClusterArns, p.NextToken, nil
	}, func(cluster string) error {
		name, ok := strings.CutPrefix(computeARN(cluster, "ecs", cfg.Region, account), "cluster/")
		if !ok || name == "" || strings.Contains(name, "/") {
			return errComputeMetadata
		}
		if c.Type == "aws_ecs_cluster" {
			addObservation(c, account, cluster, name, account, false, nil)
			return nil
		}
		return inventoryPages(ctx, c, func(t *string) (*string, error) {
			p, err := svc.ListServices(ctx, &ecs.ListServicesInput{Cluster: &cluster, NextToken: t})
			if err != nil {
				return nil, err
			}
			if p.ServiceArns == nil {
				return nil, errComputeMetadata
			}
			// DescribeServices accepts ten services and can return HTTP 200 with failures.
			for batch := range slices.Chunk(p.ServiceArns, 10) {
				pending := make(map[string]bool, len(batch))
				for _, id := range batch {
					path, ok := strings.CutPrefix(computeARN(id, "ecs", cfg.Region, account), "service/")
					if !ok || path == "" || pending[id] {
						return nil, errComputeMetadata
					}
					if parent, _, long := strings.Cut(path, "/"); long && parent != name {
						return nil, errComputeMetadata
					}
					pending[id] = true
				}
				out, err := svc.DescribeServices(ctx, &ecs.DescribeServicesInput{Cluster: &cluster, Services: batch})
				if err != nil {
					return nil, err
				}
				if len(out.Failures) > 0 || len(out.Services) != len(batch) {
					return nil, errComputeMetadata
				}
				for i := range out.Services {
					v := &out.Services[i]
					id := aws.ToString(v.ServiceArn)
					service := aws.ToString(v.ServiceName)
					if !pending[id] || aws.ToString(v.ClusterArn) != cluster || service == "" || service != arnLastSegment(id, "/") {
						return nil, errComputeMetadata
					}
					delete(pending, id)
					config := map[string]string{"launch_type": string(v.LaunchType), "scheduling_strategy": string(v.SchedulingStrategy), "desired_count": strconv.Itoa(int(v.DesiredCount))}
					r := addObservation(c, account, id, service, account, false, config)
					computeStatus(r, aws.ToString(v.Status))
					if d := v.DeploymentController; d != nil {
						config["deployment_controller"] = string(d.Type)
						if d.Type == ecstypes.DeploymentControllerTypeExternal || d.Type == ecstypes.DeploymentControllerTypeCodeDeploy {
							r.Ownership = "unknown"
							r.Evidence = []string{"external-deployment-controller"}
						}
					}
					computeLinks(r, "cluster", "aws_ecs_cluster", cluster)
					computeLinks(r, "task-definition", "aws_ecs_task_definition", aws.ToString(v.TaskDefinition))
					for _, lb := range v.LoadBalancers {
						computeLinks(r, "target-group", "aws_lb_target_group", aws.ToString(lb.TargetGroupArn))
					}
					if net := v.NetworkConfiguration; net != nil && net.AwsvpcConfiguration != nil {
						computeLinks(r, "subnet", "aws_subnet", net.AwsvpcConfiguration.Subnets...)
						computeLinks(r, "security-group", "aws_security_group", net.AwsvpcConfiguration.SecurityGroups...)
					}
					if v.RoleArn != nil {
						if err := computePrincipal(r, "service-role", *v.RoleArn); err != nil {
							return nil, err
						}
					}
				}
			}
			return p.NextToken, nil
		})
	})
}

func inventoryECSDefinitions(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	svc := (*ecsSDKReader)(ecs.NewFromConfig(cfg))
	return inventoryPages(ctx, c, func(t *string) (*string, error) {
		p, err := svc.ListTaskDefinitions(ctx, &ecs.ListTaskDefinitionsInput{NextToken: t, Status: ecstypes.TaskDefinitionStatusActive})
		if err != nil {
			return nil, err
		}
		if p.TaskDefinitionArns == nil {
			return nil, errComputeMetadata
		}
		for _, id := range p.TaskDefinitionArns {
			path, ok := strings.CutPrefix(computeARN(id, "ecs", cfg.Region, account), "task-definition/")
			family, rev, err := ecsTaskDefinitionRevision(id)
			if !ok || err != nil || strings.Count(path, ":") != 1 || strings.Contains(path, "/") {
				return nil, errComputeMetadata
			}
			addObservation(c, account, id, arnLastSegment(family, "/"), account, false, map[string]string{"revision": strconv.Itoa(rev)})
		}
		return p.NextToken, nil
	})
}

// Lambda ListFunctions can return plaintext Environment.Variables and has
// no server-side projection. Config can project metadata but recording is
// optional and eventually consistent, so even an empty result proves nothing.
func inventoryLambda(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	const query = `SELECT arn, configuration.functionName, configuration.runtime, configuration.packageType, configuration.memorySize, configuration.timeout, configuration.role, configuration.vpcConfig.subnetIds, configuration.vpcConfig.securityGroupIds WHERE resourceType = 'AWS::Lambda::Function'`
	svc := configservice.NewFromConfig(cfg)
	return inventoryPages(ctx, c, func(t *string) (*string, error) {
		p, err := svc.SelectResourceConfig(ctx, &configservice.SelectResourceConfigInput{Expression: aws.String(query), NextToken: t})
		if err != nil {
			return nil, err
		}
		c.Status = inventory.Incomplete
		if p.Results == nil {
			return nil, errComputeMetadata
		}
		for _, row := range p.Results {
			var data struct {
				ARN           string
				Configuration struct {
					FunctionName, Runtime, PackageType, Role string
					MemorySize, Timeout                      json.Number
					VPCConfig                                struct{ SubnetIDs, SecurityGroupIDs []string }
				}
			}
			if json.Unmarshal([]byte(row), &data) != nil {
				return nil, errComputeMetadata
			}
			v := data.Configuration
			if v.FunctionName == "" || computeARN(data.ARN, "lambda", cfg.Region, account) != "function:"+v.FunctionName {
				return nil, errComputeMetadata
			}
			r := inventory.Resource{ID: v.FunctionName, Name: v.FunctionName, Ownership: "unknown", Evidence: []string{"config-recording"}, Config: map[string]string{"runtime": v.Runtime, "package_type": v.PackageType, "memory_size": v.MemorySize.String(), "timeout": v.Timeout.String()}}
			if v.Role != "" {
				if err := computePrincipal(&r, "execution-role", v.Role); err != nil {
					return nil, err
				}
			}
			computeLinks(&r, "subnet", "aws_subnet", v.VPCConfig.SubnetIDs...)
			computeLinks(&r, "security-group", "aws_security_group", v.VPCConfig.SecurityGroupIDs...)
			c.Resources = append(c.Resources, r)
		}
		return p.NextToken, nil
	})
}
