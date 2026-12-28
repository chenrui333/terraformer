// SPDX-License-Identifier: Apache-2.0

//go:build !tfm_select || !tfm_aws || !tfm_aws_core

package aws

import (
	"context"
	"errors"
	"log"
	"slices"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudformation"
	cfntypes "github.com/aws/aws-sdk-go-v2/service/cloudformation/types"
	"github.com/aws/smithy-go"
	"github.com/chenrui333/terraformer/internal/inventory"
)

// stackMembers holds what the stacks of a region say about their resources.
// CloudFormation did not always put its tags on every type, so an object
// without them can still belong to a stack.
type stackMembers struct {
	ids map[string]bool // In both forms of inventory.PhysicalNames.
	// unsettled has the CloudFormation types of which a stack can have an
	// object that it does not list.
	unsettled map[string]bool
}

// stackTypes names the CloudFormation types that create each type, without the
// AWS prefix. A type that is not listed gets no proof: nobody has checked that
// its key shows the physical ID that CloudFormation documents.
var stackTypes = func() map[string]string {
	fields := strings.Fields(`
		aws_api_gateway_rest_api ApiGateway::RestApi
		aws_apigatewayv2_api ApiGatewayV2::Api
		aws_autoscaling_group AutoScaling::AutoScalingGroup
		aws_backup_plan Backup::BackupPlan
		aws_backup_vault Backup::BackupVault
		aws_cloudwatch_event_bus Events::EventBus
		aws_cloudwatch_event_rule Events::Rule
		aws_db_instance RDS::DBInstance
		aws_db_parameter_group RDS::DBParameterGroup
		aws_ec2_managed_prefix_list EC2::PrefixList
		aws_ec2_transit_gateway EC2::TransitGateway
		aws_ec2_transit_gateway_peering_attachment EC2::TransitGatewayPeeringAttachment
		aws_ec2_transit_gateway_route_table EC2::TransitGatewayRouteTable
		aws_ec2_transit_gateway_vpc_attachment EC2::TransitGatewayVpcAttachment,EC2::TransitGatewayAttachment
		aws_ecs_capacity_provider ECS::CapacityProvider
		aws_ecs_cluster ECS::Cluster
		aws_efs_access_point EFS::AccessPoint
		aws_efs_file_system EFS::FileSystem
		aws_egress_only_internet_gateway EC2::EgressOnlyInternetGateway
		aws_eks_cluster EKS::Cluster
		aws_eks_fargate_profile EKS::FargateProfile
		aws_eks_node_group EKS::Nodegroup
		aws_eks_pod_identity_association EKS::PodIdentityAssociation
		aws_flow_log EC2::FlowLog
		aws_internet_gateway EC2::InternetGateway
		aws_kms_alias KMS::Alias
		aws_lb ElasticLoadBalancingV2::LoadBalancer
		aws_nat_gateway EC2::NatGateway
		aws_network_acl EC2::NetworkAcl
		aws_networkfirewall_firewall NetworkFirewall::Firewall
		aws_networkfirewall_firewall_policy NetworkFirewall::FirewallPolicy
		aws_rds_cluster RDS::DBCluster
		aws_rds_cluster_instance RDS::DBInstance
		aws_rds_cluster_parameter_group RDS::DBClusterParameterGroup
		aws_route_table EC2::RouteTable
		aws_s3_bucket S3::Bucket
		aws_scheduler_schedule_group Scheduler::ScheduleGroup
		aws_secretsmanager_secret SecretsManager::Secret
		aws_security_group EC2::SecurityGroup
		aws_subnet EC2::Subnet
		aws_vpc EC2::VPC
		aws_vpc_dhcp_options EC2::DHCPOptions
		aws_vpc_endpoint EC2::VPCEndpoint
		aws_vpc_endpoint_service EC2::VPCEndpointService
		aws_vpc_peering_connection EC2::VPCPeeringConnection`)
	types := make(map[string]string, len(fields)/2)
	for i := 0; i < len(fields); i += 2 {
		types[fields[i]] = fields[i+1]
	}
	return types
}()

// vet records a stack member, or that no stack has the object. Without a
// documented name it records nothing.
func (m stackMembers) vet(kind string, r *inventory.Resource) {
	types := stackTypes[kind]
	if types == "" {
		return
	}
	names := inventory.PhysicalIDs(kind, r)
	switch {
	case slices.ContainsFunc(names, m.contain):
		r.VetStacks(true)
	case slices.Contains(names, ""):
	case slices.ContainsFunc(strings.Split(types, ","), func(t string) bool { return m.unsettled["AWS::"+t] }):
		r.DoubtStacks()
	default:
		r.VetStacks(false)
	}
}

func (m stackMembers) contain(id string) bool {
	names := inventory.PhysicalNames(id)
	return m.ids[names[0]] || m.ids[names[1]]
}

var errStackList = errors.New("incomplete list of CloudFormation stacks or their resources")

// readStackMembers fails unless it read every resource of every stack. The
// list has nested stacks and the stacks of stack sets too.
func readStackMembers(ctx context.Context, cfg aws.Config, account string) (stackMembers, error) {
	// One throttled request would waste the thousands before it.
	client := (*cloudformationSDKReader)(cloudformation.NewFromConfig(cfg, func(o *cloudformation.Options) {
		o.RetryMaxAttempts = max(o.RetryMaxAttempts, 10)
	}))
	members := stackMembers{map[string]bool{}, map[string]bool{}}
	seen := awsPageTokens{}
	stacks := cloudformation.NewListStacksPaginator(client, &cloudformation.ListStacksInput{})
	for stacks.HasMorePages() {
		page, err := stacks.NextPage(ctx)
		if err != nil {
			return members, err
		}
		if page.StackSummaries == nil {
			return members, errStackList
		}
		if err := seen.check("ListStacks", page.NextToken, false); err != nil {
			return members, err
		}
		for i := range page.StackSummaries {
			stack := &page.StackSummaries[i]
			if stack.StackStatus == cfntypes.StackStatusDeleteComplete {
				continue
			}
			if !strings.HasPrefix(computeARN(aws.ToString(stack.StackId), "cloudformation", cfg.Region, account), "stack/") || stack.StackStatus == "" {
				return members, errStackList
			}
			if err := members.read(ctx, client, stack.StackId, stackSettled(stack.StackStatus)); err != nil {
				return members, err
			}
		}
	}
	return members, nil
}

// stackSettled reports whether a stack lists all its objects. An update that
// replaces an object lists only the new one. CloudFormation deletes the old one
// at the end, or never if the update or its rollback fails.
func stackSettled(status cfntypes.StackStatus) bool {
	switch status {
	case cfntypes.StackStatusCreateInProgress, cfntypes.StackStatusCreateFailed, cfntypes.StackStatusCreateComplete,
		cfntypes.StackStatusRollbackInProgress, cfntypes.StackStatusRollbackFailed, cfntypes.StackStatusRollbackComplete,
		cfntypes.StackStatusDeleteInProgress, cfntypes.StackStatusDeleteFailed, cfntypes.StackStatusReviewInProgress,
		cfntypes.StackStatusUpdateComplete, cfntypes.StackStatusUpdateRollbackComplete,
		cfntypes.StackStatusImportComplete, cfntypes.StackStatusImportRollbackComplete:
		return true
	}
	return false
}

func (m stackMembers) read(ctx context.Context, client *cloudformationSDKReader, stack *string, settled bool) error {
	seen := awsPageTokens{}
	resources := cloudformation.NewListStackResourcesPaginator(client, &cloudformation.ListStackResourcesInput{StackName: stack})
	for resources.HasMorePages() {
		page, err := resources.NextPage(ctx)
		if err != nil {
			return err
		}
		if page.StackResourceSummaries == nil {
			return errStackList
		}
		if err := seen.check("ListStackResources", page.NextToken, false); err != nil {
			return err
		}
		for i := range page.StackResourceSummaries {
			r := &page.StackResourceSummaries[i]
			kind, id := aws.ToString(r.ResourceType), aws.ToString(r.PhysicalResourceId)
			if kind == "" || r.ResourceStatus == "" {
				return errStackList
			}
			// The object can already exist while its stack creates it.
			if !settled || id == "" && r.ResourceStatus != cfntypes.ResourceStatusCreateFailed && r.ResourceStatus != cfntypes.ResourceStatusDeleteComplete {
				m.unsettled[kind] = true
			}
			if id == "" || r.ResourceStatus == cfntypes.ResourceStatusDeleteComplete || r.ResourceStatus == cfntypes.ResourceStatusDeleteSkipped {
				continue
			}
			for _, name := range inventory.PhysicalNames(id) {
				m.ids[name] = true
			}
		}
	}
	return nil
}

// inspectStacks reads the stacks at most once for all collections of a scan,
// also if that fails, and only if a collection has an object to vet.
func inspectStacks() inventoryRead {
	var members stackMembers
	var failed error
	return func(ctx context.Context, cfg aws.Config, account string, c *inventory.Collection) error {
		if stackTypes[c.Type] == "" || !slices.ContainsFunc(c.Resources, func(r inventory.Resource) bool { return r.Vettable() }) {
			return nil
		}
		if members.ids == nil {
			if members, failed = readStackMembers(ctx, cfg, account); failed != nil {
				reason := errStackList.Error()
				var api smithy.APIError
				if errors.As(failed, &api) {
					reason = api.ErrorCode()
				}
				log.Printf("--inspect-managers could not read every CloudFormation stack: %s", reason)
			}
		}
		if failed != nil {
			c.Status = inventory.Incomplete
			return failed
		}
		for i := range c.Resources {
			members.vet(c.Type, &c.Resources[i])
		}
		return nil
	}
}
