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
	scalingtypes "github.com/aws/aws-sdk-go-v2/service/autoscaling/types"
	"github.com/aws/aws-sdk-go-v2/service/configservice"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/ecs"
	ecstypes "github.com/aws/aws-sdk-go-v2/service/ecs/types"
	"github.com/aws/aws-sdk-go-v2/service/eks"
	eksschemas "github.com/aws/aws-sdk-go-v2/service/eks/schemas"
	ekstypes "github.com/aws/aws-sdk-go-v2/service/eks/types"
	"github.com/chenrui333/terraformer/internal/inventory"
	"github.com/chenrui333/terraformer/internal/lazyregexp"
)

func init() {
	for _, kind := range []string{"aws_eks_cluster", "aws_eks_node_group", "aws_eks_addon", "aws_eks_pod_identity_association", "aws_eks_access_entry", "aws_eks_access_policy_association", "aws_eks_identity_provider_config"} {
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

var ecsInventoryName = lazyregexp.New(`^[A-Za-z0-9_-]{1,255}$`)
var podAssociationID = lazyregexp.New(`^a-[a-z0-9]+$`)

func computeID(kind, id string) bool {
	spec, _ := inventory.Lookup(kind)
	return spec.StateID.MatchString(id)
}

// A repeated identity would invalidate the entire snapshot at normalization.
// Stop this collection instead, retaining only previously verified rows.
type computeSeen map[string]bool

func (seen computeSeen) first(id string) bool {
	if id == "" || strings.TrimSpace(id) != id || seen[id] {
		return false
	}
	seen[id] = true
	return true
}

// Validate parent identities too: a repeated parent with no children would
// otherwise pass snapshot normalization and masquerade as a complete scan.
func computeNames(ctx context.Context, c *inventory.Collection, list func(*string) ([]string, *string, error), visit func(string) error) error {
	seen := computeSeen{}
	return inventoryPages(ctx, c, func(token *string) (*string, error) {
		names, next, err := list(token)
		if err != nil {
			return nil, err
		}
		if names == nil {
			return nil, errComputeMetadata
		}
		for _, name := range names {
			if !seen.first(name) {
				return nil, errComputeMetadata
			}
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
	if err != nil || a.Partition != inventory.AWSPartition(region) || a.Service != service || a.Region != region || a.AccountID != account {
		return ""
	}
	return a.Resource
}

func computeLinks(r *inventory.Resource, relation, kind string, ids ...string) {
	// Compute APIs report network IDs but not the owner of a shared VPC.
	inferred := kind == "aws_vpc" || kind == "aws_subnet" || kind == "aws_security_group"
	for _, id := range ids {
		if id != "" {
			r.Links = append(r.Links, inventory.Link{Relation: relation, Type: kind, ID: id, Inferred: inferred})
		}
	}
}

// Only access principals and chained target roles can cross account boundaries.
func computePrincipal(relation, raw, region, account string) (inventory.Link, error) {
	a, err := arn.Parse(raw)
	kind, path, ok := strings.Cut(a.Resource, "/")
	name := arnLastSegment(path, "/")
	if err != nil || a.Partition != inventory.AWSPartition(region) || a.Service != "iam" || a.Region != "" ||
		!accountNumber.MatchString(a.AccountID) || account != "" && account != a.AccountID ||
		!ok || kind != "role" && (relation != "principal" || kind != "user") || !computeID("aws_iam_role", name) {
		return inventory.Link{}, errComputeMetadata
	}
	return inventory.Link{Relation: relation, Type: "aws_iam_" + kind, ID: name, Region: "global", Account: a.AccountID}, nil
}

func computeChild(resource, prefix string) bool {
	suffix, ok := strings.CutPrefix(resource, prefix)
	return ok && suffix != "" && !strings.Contains(suffix, "/")
}

func computeStatus(r *inventory.Resource, status string) {
	if status != "ACTIVE" && r.Ownership == "account" {
		r.Ownership = "unknown"
		r.Evidence = []string{"not-active"}
	}
}

func inventoryEKS(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	var flags sdkFlags
	client := (*eksSDKReader)(eks.NewFromConfig(cfg, func(o *eks.Options) { o.Protocol = flags.wrap(o.Protocol) }))
	return computeNames(ctx, c, func(t *string) ([]string, *string, error) {
		p, err := client.ListClusters(ctx, &eks.ListClustersInput{NextToken: t})
		if err != nil {
			return nil, nil, err
		}
		return p.Clusters, p.NextToken, nil
	}, func(cluster string) error {
		if !computeID("aws_eks_cluster", cluster) {
			return errComputeMetadata
		}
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
			role, err := computePrincipal("cluster-role", aws.ToString(v.RoleArn), cfg.Region, account)
			if err != nil {
				return err
			}
			config := map[string]string{"version": aws.ToString(v.Version)}
			links := []inventory.Link{role}
			if v.Identity != nil && v.Identity.Oidc != nil {
				provider, err := eksIssuerLink(aws.ToString(v.Identity.Oidc.Issuer), cfg.Region, account)
				if err != nil {
					// Only the inferred IAM link is uncertain, not the cluster identity.
					c.Status = inventory.Incomplete
				} else {
					links = append(links, provider)
				}
			}
			if auto := v.ComputeConfig; auto != nil && auto.NodeRoleArn != nil {
				node, err := computePrincipal("auto-mode-node-role", *auto.NodeRoleArn, cfg.Region, account)
				if err != nil {
					return err
				}
				links = append(links, node)
			}
			for _, encryption := range v.EncryptionConfig {
				if encryption.Provider == nil {
					return errComputeMetadata
				}
				key, err := arn.Parse(aws.ToString(encryption.Provider.KeyArn))
				id, ok := strings.CutPrefix(key.Resource, "key/")
				if err != nil || key.Service != "kms" || key.Partition != inventory.AWSPartition(cfg.Region) || key.Region != cfg.Region || !accountNumber.MatchString(key.AccountID) || !ok || !computeID("aws_kms_key", id) {
					return errComputeMetadata
				}
				links = append(links, inventory.Link{Relation: "encryption_key", Type: "aws_kms_key", ID: id, Account: key.AccountID, Region: key.Region})
			}
			computeClusterFields(config, v, &flags)
			r := addObservation(c, account, cluster, cluster, account, false, config)
			r.VetControllers(v.Tags)
			r.Links = links
			computeStatus(r, string(v.Status))
			if v.AccessConfig != nil {
				config["authentication_mode"] = string(v.AccessConfig.AuthenticationMode)
			}
			if net := v.ResourcesVpcConfig; net != nil {
				computeLinks(r, "network", "aws_vpc", aws.ToString(net.VpcId))
				computeLinks(r, "subnet", "aws_subnet", net.SubnetIds...)
				computeLinks(r, "security-group", "aws_security_group", net.SecurityGroupIds...)
				computeLinks(r, "cluster-security-group", "aws_security_group", aws.ToString(net.ClusterSecurityGroupId))
			}
			return nil
		case "aws_eks_node_group":
			return computeNames(ctx, c, func(t *string) ([]string, *string, error) {
				p, err := client.ListNodegroups(ctx, &eks.ListNodegroupsInput{ClusterName: &cluster, NextToken: t})
				if err != nil {
					return nil, nil, err
				}
				return p.Nodegroups, p.NextToken, nil
			}, func(name string) error {
				if !computeID(c.Type, cluster+":"+name) {
					return errComputeMetadata
				}
				p, err := client.DescribeNodegroup(ctx, &eks.DescribeNodegroupInput{ClusterName: &cluster, NodegroupName: &name})
				if err != nil {
					return err
				}
				v := p.Nodegroup
				if v == nil || aws.ToString(v.ClusterName) != cluster || aws.ToString(v.NodegroupName) != name || !computeChild(computeARN(aws.ToString(v.NodegroupArn), "eks", cfg.Region, account), "nodegroup/"+cluster+"/"+name+"/") {
					return errComputeMetadata
				}
				role, err := computePrincipal("node-role", aws.ToString(v.NodeRole), cfg.Region, account)
				if err != nil {
					return err
				}
				config := map[string]string{"version": aws.ToString(v.Version), "capacity_type": string(v.CapacityType), "ami_type": string(v.AmiType)}
				// Autoscalers move the desired size between these bounds.
				if scaling := v.ScalingConfig; scaling != nil {
					dataInt(config, "min_size", scaling.MinSize, false)
					dataInt(config, "max_size", scaling.MaxSize, false)
				}
				// EKS reports neither setting when a launch template supplies it.
				// On-Demand groups use instance types in order of preference.
				dataInt(config, "disk_size", v.DiskSize, v.LaunchTemplate != nil)
				inventory.SetOptional(config, "instance_types", strings.Join(v.InstanceTypes, ","), v.LaunchTemplate != nil)
				r := addObservation(c, account, cluster+":"+name, name, account, false, config)
				r.VetControllers(v.Tags)
				computeStatus(r, string(v.Status))
				computeLinks(r, "cluster", "aws_eks_cluster", cluster)
				computeLinks(r, "subnet", "aws_subnet", v.Subnets...)
				if v.RemoteAccess != nil {
					computeLinks(r, "remote-access-source", "aws_security_group", v.RemoteAccess.SourceSecurityGroups...)
				}
				if v.Resources != nil {
					computeLinks(r, "remote-access-group", "aws_security_group", aws.ToString(v.Resources.RemoteAccessSecurityGroup))
					for _, g := range v.Resources.AutoScalingGroups {
						computeLinks(r, "backing-group", "aws_autoscaling_group", aws.ToString(g.Name))
					}
				}
				if v.LaunchTemplate != nil {
					computeLinks(r, "launch-template", "aws_launch_template", aws.ToString(v.LaunchTemplate.Id))
				}
				r.Links = append(r.Links, role)
				return nil
			})
		case "aws_eks_addon":
			return computeNames(ctx, c, func(t *string) ([]string, *string, error) {
				p, err := client.ListAddons(ctx, &eks.ListAddonsInput{ClusterName: &cluster, NextToken: t})
				if err != nil {
					return nil, nil, err
				}
				return p.Addons, p.NextToken, nil
			}, func(name string) error {
				if !computeID(c.Type, cluster+":"+name) {
					return errComputeMetadata
				}
				// DescribeAddon would fetch the full user-supplied configuration.
				r := inventory.Resource{ID: cluster + ":" + name, Name: name, Ownership: "unknown"}
				computeLinks(&r, "cluster", "aws_eks_cluster", cluster)
				c.Resources = append(c.Resources, r)
				return nil
			})
		case "aws_eks_identity_provider_config":
			return inventoryEKSProviders(ctx, client, c, cluster)
		case "aws_eks_pod_identity_association":
			return inventoryPodIdentities(ctx, client, c, account, cfg.Region, cluster)
		default:
			return inventoryEKSAccess(ctx, client, c, account, cfg.Region, cluster)
		}
	})
}

// The platform version is omitted because AWS upgrades it automatically.
func computeClusterFields(config map[string]string, v *ekstypes.Cluster, flags *sdkFlags) {
	dataBool(config, "deletion_protection", v.DeletionProtection)
	if v.UpgradePolicy != nil {
		inventory.SetOptional(config, "support_type", string(v.UpgradePolicy.SupportType), false)
	}
	if v.KubernetesNetworkConfig != nil {
		inventory.SetOptional(config, "ip_family", string(v.KubernetesNetworkConfig.IpFamily), false)
	}
	if net := v.ResourcesVpcConfig; net != nil {
		flags.set(config, "endpoint_private_access", eksschemas.VpcConfigResponse_endpointPrivateAccess, 1, net.EndpointPrivateAccess)
		flags.set(config, "endpoint_public_access", eksschemas.VpcConfigResponse_endpointPublicAccess, 1, net.EndpointPublicAccess)
		inventory.SetOptional(config, "public_access_cidrs", dataSet(net.PublicAccessCidrs), config["endpoint_public_access"] == "false")
	}
	if v.Logging != nil && v.Logging.ClusterLogging != nil {
		var logs []ekstypes.LogType
		known := true
		for _, setup := range v.Logging.ClusterLogging {
			known = known && setup.Enabled != nil && len(setup.Types) != 0
			if aws.ToBool(setup.Enabled) {
				logs = append(logs, setup.Types...)
			}
		}
		if known {
			inventory.SetOptional(config, "enabled_log_types", dataSet(logs), len(logs) == 0)
		}
	}
	// Without this configuration EKS uses a key that AWS owns.
	config["secrets_kms_encryption"] = strconv.FormatBool(len(v.EncryptionConfig) != 0)
}

func inventoryPodIdentities(ctx context.Context, client *eksSDKReader, c *inventory.Collection, account, region, cluster string) error {
	seen := computeSeen{}
	return inventoryPages(ctx, c, func(t *string) (*string, error) {
		p, err := client.ListPodIdentityAssociations(ctx, &eks.ListPodIdentityAssociationsInput{ClusterName: &cluster, NextToken: t})
		if err != nil {
			return nil, err
		}
		if p.Associations == nil {
			return nil, errComputeMetadata
		}
		for _, summary := range p.Associations {
			id := aws.ToString(summary.AssociationId)
			if !podAssociationID.MatchString(id) || !seen.first(id) || summary.ClusterName != nil && *summary.ClusterName != cluster {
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
			if summary.OwnerArn != nil && owner != *summary.OwnerArn ||
				summary.AssociationArn != nil && *summary.AssociationArn != *v.AssociationArn ||
				summary.Namespace != nil && *summary.Namespace != *v.Namespace ||
				summary.ServiceAccount != nil && *summary.ServiceAccount != *v.ServiceAccount {
				return nil, errComputeMetadata
			}
			role, err := computePrincipal("pod-role", aws.ToString(v.RoleArn), region, account)
			if err != nil {
				return nil, err
			}
			var target inventory.Link
			if v.TargetRoleArn != nil {
				target, err = computePrincipal("target-role", *v.TargetRoleArn, region, "")
				if err != nil {
					return nil, err
				}
			}
			var addon string
			if owner != "" {
				parts := strings.Split(computeARN(owner, "eks", region, account), "/")
				if len(parts) != 4 || parts[0] != "addon" || parts[1] != cluster || !computeID("aws_eks_addon", cluster+":"+parts[2]) || parts[3] == "" {
					return nil, errComputeMetadata
				}
				addon = cluster + ":" + parts[2]
			}
			r := addObservation(c, account, cluster+","+id, *v.ServiceAccount, account, owner != "", map[string]string{"cluster_name": cluster, "namespace": *v.Namespace, "service_account": *v.ServiceAccount, "role_arn": aws.ToString(v.RoleArn)})
			r.VetControllers(v.Tags)
			computeLinks(r, "cluster", "aws_eks_cluster", cluster)
			if addon != "" {
				r.Evidence = []string{"eks-addon-owned"}
				computeLinks(r, "managed-by", "aws_eks_addon", addon)
			}
			r.Links = append(r.Links, role)
			if v.TargetRoleArn != nil {
				r.Links = append(r.Links, target)
			}
		}
		return p.NextToken, nil
	})
}

func inventoryEKSAccess(ctx context.Context, client *eksSDKReader, c *inventory.Collection, account, region, cluster string) error {
	return computeNames(ctx, c, func(t *string) ([]string, *string, error) {
		p, err := client.ListAccessEntries(ctx, &eks.ListAccessEntriesInput{ClusterName: &cluster, NextToken: t})
		if err != nil {
			return nil, nil, err
		}
		return p.AccessEntries, p.NextToken, nil
	}, func(principal string) error {
		entry := cluster + ":" + principal
		ref, err := computePrincipal("principal", principal, region, "")
		if err != nil || !computeID("aws_eks_access_entry", entry) {
			return errComputeMetadata
		}
		if c.Type == "aws_eks_access_entry" {
			p, err := client.DescribeAccessEntry(ctx, &eks.DescribeAccessEntryInput{ClusterName: &cluster, PrincipalArn: &principal})
			if err != nil {
				return err
			}
			v := p.AccessEntry
			prefix := "access-entry/" + cluster + "/" + strings.TrimPrefix(ref.Type, "aws_iam_") + "/" + ref.Account + "/" + ref.ID + "/"
			if v == nil || aws.ToString(v.ClusterName) != cluster || aws.ToString(v.PrincipalArn) != principal || !computeChild(computeARN(aws.ToString(v.AccessEntryArn), "eks", region, account), prefix) || aws.ToString(v.Type) == "" {
				return errComputeMetadata
			}
			config := map[string]string{"type": *v.Type}
			inventory.SetOptional(config, "kubernetes_groups", dataSet(v.KubernetesGroups), v.KubernetesGroups != nil && len(v.KubernetesGroups) == 0)
			r := addObservation(c, account, entry, "", account, false, config)
			if *v.Type != "STANDARD" {
				r.Ownership = "unknown"
				r.Evidence = []string{"nonstandard-access-entry"}
			}
			r.Links = append(r.Links, ref)
			computeLinks(r, "cluster", "aws_eks_cluster", cluster)
			return nil
		}
		if strings.Contains(principal, "#") {
			return errComputeMetadata
		}
		seen := computeSeen{}
		prefix := "arn:" + inventory.AWSPartition(region) + ":eks::aws:cluster-access-policy/"
		return inventoryPages(ctx, c, func(t *string) (*string, error) {
			p, err := client.ListAssociatedAccessPolicies(ctx, &eks.ListAssociatedAccessPoliciesInput{ClusterName: &cluster, PrincipalArn: &principal, NextToken: t})
			if err != nil {
				return nil, err
			}
			if p.AssociatedAccessPolicies == nil || p.ClusterName != nil && *p.ClusterName != cluster || p.PrincipalArn != nil && *p.PrincipalArn != principal {
				return nil, errComputeMetadata
			}
			for _, v := range p.AssociatedAccessPolicies {
				policy := aws.ToString(v.PolicyArn)
				scope := v.AccessScope
				id := cluster + "#" + principal + "#" + policy
				if !strings.HasPrefix(policy, prefix) || !computeID(c.Type, id) || !seen.first(policy) || scope == nil {
					return nil, errComputeMetadata
				}
				config := map[string]string{"scope": string(scope.Type)}
				switch scope.Type {
				case "cluster":
					if len(scope.Namespaces) != 0 {
						return nil, errComputeMetadata
					}
					config["namespaces"] = inventory.NotSet
				case "namespace":
					if len(scope.Namespaces) == 0 {
						return nil, errComputeMetadata
					}
					slices.Sort(scope.Namespaces)
					for i, ns := range scope.Namespaces {
						if ns == "" || strings.Contains(ns, ",") || i > 0 && scope.Namespaces[i-1] == ns {
							return nil, errComputeMetadata
						}
					}
					config["namespaces"] = strings.Join(scope.Namespaces, ",")
				default:
					return nil, errComputeMetadata
				}
				// The policy belongs to AWS, and the principal may be in another account.
				// Neither proves who controls this attachment.
				r := inventory.Resource{ID: id, Ownership: "unknown", Config: config, Links: []inventory.Link{ref}}
				computeLinks(&r, "cluster", "aws_eks_cluster", cluster)
				computeLinks(&r, "access-entry", "aws_eks_access_entry", entry)
				c.Resources = append(c.Resources, r)
			}
			return p.NextToken, nil
		})
	})
}

func inventoryASG(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	svc := (*autoscalingSDKReader)(autoscaling.NewFromConfig(cfg))
	seen := computeSeen{}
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
			groupID, groupName, ok := strings.Cut(strings.TrimPrefix(resource, "autoScalingGroup:"), ":autoScalingGroupName/")
			if !seen.first(name) || !computeID(c.Type, name) || !strings.HasPrefix(resource, "autoScalingGroup:") || !ok || groupID == "" || strings.Contains(groupID, ":") || groupName != name || v.MinSize == nil || v.MaxSize == nil || v.DesiredCapacity == nil {
				return nil, errComputeMetadata
			}
			var serviceRole inventory.Link
			if v.ServiceLinkedRoleARN != nil {
				serviceRole, err = computePrincipal("service-linked-role", *v.ServiceLinkedRoleARN, cfg.Region, account)
				if err != nil {
					return nil, err
				}
			}
			config := map[string]string{"min_size": strconv.Itoa(int(*v.MinSize)), "max_size": strconv.Itoa(int(*v.MaxSize)), "desired_capacity": strconv.Itoa(int(*v.DesiredCapacity))}
			inventory.SetOptional(config, "health_check_type", dataSet(strings.Split(aws.ToString(v.HealthCheckType), ",")), false)
			dataInt(config, "health_check_grace_period", v.HealthCheckGracePeriod, false)
			// Setting the lifetime to zero clears it.
			lifetime := v.MaxInstanceLifetime
			if aws.ToInt32(lifetime) == 0 {
				lifetime = nil
			}
			dataInt(config, "max_instance_lifetime", lifetime, true)
			var onDemand *int32
			if mixed := v.MixedInstancesPolicy; mixed != nil && mixed.InstancesDistribution != nil {
				onDemand = mixed.InstancesDistribution.OnDemandPercentageAboveBaseCapacity
			}
			dataInt(config, "on_demand_percentage", onDemand, v.MixedInstancesPolicy == nil)
			r := addObservation(c, account, name, name, account, false, config)
			if v.ServiceLinkedRoleARN != nil {
				r.Links = append(r.Links, serviceRole)
			}
			r.VetControllers(tagMap(v.Tags, func(t *scalingtypes.TagDescription) (*string, *string) { return t.Key, t.Value }))
			var controllers []string
			if v.Operator != nil {
				controllers = append(controllers, "autoscaling-operator-managed")
			}
			// Blue/green deployments copy a group, including its tags.
			if strings.HasPrefix(name, "CodeDeploy_") {
				controllers = append(controllers, "codedeploy-copy")
			}
			if len(controllers) != 0 {
				if r.Ownership == "account" {
					r.Evidence = nil
				}
				r.Ownership = "external"
				r.Evidence = append(r.Evidence, controllers...)
			} else if r.Ownership == "account" && aws.ToString(v.Status) != "" {
				r.Ownership = "unknown"
				r.Evidence = []string{"autoscaling-delete-in-progress"}
			}
			computeLinks(r, "launch-configuration", "aws_launch_configuration", aws.ToString(v.LaunchConfigurationName))
			computeLinks(r, "load-balancer", "aws_elb", v.LoadBalancerNames...)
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
	seen := computeSeen{}
	return inventoryPages(ctx, c, func(t *string) (*string, error) {
		p, err := svc.DescribeLaunchTemplates(ctx, &ec2.DescribeLaunchTemplatesInput{NextToken: t, IncludeManagedResources: aws.Bool(true)})
		if err != nil {
			return nil, err
		}
		if p.LaunchTemplates == nil {
			return nil, errComputeMetadata
		}
		for _, v := range p.LaunchTemplates {
			if !computeID(c.Type, aws.ToString(v.LaunchTemplateId)) || !seen.first(*v.LaunchTemplateId) || aws.ToString(v.LaunchTemplateName) == "" || v.DefaultVersionNumber == nil || v.LatestVersionNumber == nil || *v.DefaultVersionNumber < 1 || *v.LatestVersionNumber < *v.DefaultVersionNumber {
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
					if !slices.Contains(r.Evidence, "karpenter-tag") {
						r.Evidence = append(r.Evidence, "karpenter-tag")
					}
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
		if !ok || !ecsInventoryName.MatchString(name) {
			return errComputeMetadata
		}
		if c.Type == "aws_ecs_cluster" {
			addObservation(c, account, cluster, name, account, false, nil)
			return nil
		}
		// DescribeServices includes arbitrary Service Connect log options and
		// events. Query both management types directly, instead of relying on
		// the default visibility of ECS-managed Express services.
		seen := computeSeen{}
		for _, management := range []ecstypes.ResourceManagementType{ecstypes.ResourceManagementTypeCustomer, ecstypes.ResourceManagementTypeEcs} {
			err := inventoryPages(ctx, c, func(t *string) (*string, error) {
				p, err := svc.ListServices(ctx, &ecs.ListServicesInput{Cluster: &cluster, NextToken: t, ResourceManagementType: management})
				if err != nil {
					return nil, err
				}
				if p.ServiceArns == nil {
					return nil, errComputeMetadata
				}
				for _, id := range p.ServiceArns {
					path, ok := strings.CutPrefix(computeARN(id, "ecs", cfg.Region, account), "service/")
					if !ok || path == "" {
						return nil, errComputeMetadata
					}
					parent, service, long := strings.Cut(path, "/")
					if !long {
						// Legacy service ARNs are only unique within their cluster.
						service = path
						id = cluster + "#" + id
					} else if parent != name {
						return nil, errComputeMetadata
					}
					if !ecsInventoryName.MatchString(service) || !seen.first(service) {
						return nil, errComputeMetadata
					}
					r := inventory.Resource{ID: id, Name: service, Ownership: "unknown", Config: map[string]string{"resource_management_type": string(management)}}
					if management == ecstypes.ResourceManagementTypeEcs {
						r.Ownership = "external"
						r.Evidence = []string{"ecs-express-managed"}
					}
					computeLinks(&r, "cluster", "aws_ecs_cluster", cluster)
					c.Resources = append(c.Resources, r)
				}
				return p.NextToken, nil
			})
			if err != nil {
				return err
			}
		}
		return nil
	})
}

func inventoryECSDefinitions(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	seen := computeSeen{}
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
			family, revision, ok := ecsDefinitionIdentity(id, cfg.Region, account)
			if !ok || !seen.first(id) {
				return nil, errComputeMetadata
			}
			addObservation(c, account, id, family, account, false, map[string]string{"revision": revision})
		}
		return p.NextToken, nil
	})
}

// Lambda ListFunctions can return plaintext Environment.Variables and has
// no server-side projection. Config can project metadata but recording is
// optional and eventually consistent, so even an empty result proves nothing.
func inventoryLambda(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
	const query = `SELECT arn, configuration.functionName, configuration.runtime, configuration.packageType, configuration.memorySize, configuration.timeout, configuration.role, configuration.vpcConfig.subnetIds, configuration.vpcConfig.securityGroupIds WHERE resourceType = 'AWS::Lambda::Function'`
	svc := (*configserviceSDKReader)(configservice.NewFromConfig(cfg))
	seen := computeSeen{}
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
			if !computeID(c.Type, v.FunctionName) || !seen.first(v.FunctionName) || computeARN(data.ARN, "lambda", cfg.Region, account) != "function:"+v.FunctionName {
				return nil, errComputeMetadata
			}
			r := inventory.Resource{ID: v.FunctionName, Name: v.FunctionName, Ownership: "unknown", Evidence: []string{"config-recording"}, Config: map[string]string{"runtime": v.Runtime, "package_type": v.PackageType, "memory_size": v.MemorySize.String(), "timeout": v.Timeout.String()}}
			if v.Role != "" {
				role, err := computePrincipal("execution-role", v.Role, cfg.Region, account)
				if err != nil {
					return nil, err
				}
				r.Links = append(r.Links, role)
			}
			computeLinks(&r, "subnet", "aws_subnet", v.VPCConfig.SubnetIDs...)
			computeLinks(&r, "security-group", "aws_security_group", v.VPCConfig.SecurityGroupIDs...)
			c.Resources = append(c.Resources, r)
		}
		return p.NextToken, nil
	})
}
