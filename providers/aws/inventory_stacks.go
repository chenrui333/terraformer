// SPDX-License-Identifier: Apache-2.0

//go:build !tfm_select || !tfm_aws || !tfm_aws_core

package aws

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudformation"
	cfntypes "github.com/aws/aws-sdk-go-v2/service/cloudformation/types"
	"github.com/chenrui333/terraformer/internal/inventory"
)

// stackMembers holds the physical IDs of all stack resources in a region.
// CloudFormation did not always put its tags on every type, so an object
// without them can still belong to a stack.
type stackMembers map[string]bool

// stackNames gives the physical ID that CloudFormation documents for each type,
// as the return value of Ref, up to the differences that physicalNames covers.
// A type that is not listed gets no proof, because its key can hide a stack.
var stackNames = func() map[string]func(*inventory.Resource) []string {
	names := map[string]func(*inventory.Resource) []string{
		// The key is the immutable resource ID.
		"aws_db_instance": func(r *inventory.Resource) []string { return []string{r.Name} },
		"aws_eks_pod_identity_association": func(r *inventory.Resource) []string {
			_, id, _ := strings.Cut(r.ID, ",")
			return []string{id}
		},
		// A template without a VPC gets the name.
		"aws_security_group": func(r *inventory.Resource) []string { return []string{r.ID, r.Name} },
	}
	for _, kind := range []string{
		"aws_vpc", "aws_subnet", "aws_rds_cluster", "aws_kms_alias",
		"aws_internet_gateway", "aws_secretsmanager_secret", "aws_efs_file_system",
		"aws_vpc_endpoint", "aws_vpc_endpoint_service", "aws_network_acl", "aws_route_table", "aws_vpc_dhcp_options", "aws_vpc_peering_connection",
		"aws_nat_gateway", "aws_egress_only_internet_gateway", "aws_flow_log", "aws_ec2_managed_prefix_list",
		"aws_ec2_transit_gateway", "aws_ec2_transit_gateway_route_table", "aws_ec2_transit_gateway_vpc_attachment", "aws_ec2_transit_gateway_peering_attachment",
		"aws_networkfirewall_firewall", "aws_networkfirewall_firewall_policy",
		"aws_lb", "aws_autoscaling_group", "aws_rds_cluster_instance", "aws_efs_access_point",
		"aws_eks_cluster", "aws_eks_node_group", "aws_eks_fargate_profile",
		"aws_api_gateway_rest_api", "aws_apigatewayv2_api",
		"aws_s3_bucket", "aws_ecs_cluster", "aws_ecs_capacity_provider", "aws_backup_vault", "aws_backup_plan",
		"aws_db_parameter_group", "aws_rds_cluster_parameter_group",
		"aws_cloudwatch_event_bus", "aws_cloudwatch_event_rule", "aws_scheduler_schedule_group",
	} {
		names[kind] = func(r *inventory.Resource) []string { return []string{r.ID} }
	}
	return names
}()

// vet records a stack member, or that no stack has the object. Without a
// documented name it records nothing.
func (m stackMembers) vet(kind string, r *inventory.Resource) {
	form := stackNames[kind]
	if form == nil {
		return
	}
	names := form(r)
	if slices.ContainsFunc(names, m.contain) {
		r.VetStacks(true)
	} else if !slices.Contains(names, "") {
		r.VetStacks(false)
	}
}

// physicalNames returns the whole ID and its last part: a stack can record a
// name where a scan has an ARN, and join a compound key in another way.
func physicalNames(id string) [2]string {
	id = strings.ToLower(id)
	return [2]string{id, id[strings.LastIndexAny(id, "/:|")+1:]}
}

// contain prefers a false match over a missed one. Two objects of different
// types can share a name.
func (m stackMembers) contain(id string) bool {
	names := physicalNames(id)
	return m[names[0]] || m[names[1]]
}

// readStackMembers fails unless it read every resource of every stack.
func readStackMembers(ctx context.Context, cfg aws.Config) (stackMembers, error) {
	client := (*cloudformationSDKReader)(cloudformation.NewFromConfig(cfg))
	members := stackMembers{}
	seen := awsPageTokens{}
	stacks := cloudformation.NewListStacksPaginator(client, &cloudformation.ListStacksInput{})
	for stacks.HasMorePages() {
		page, err := stacks.NextPage(ctx)
		if err != nil {
			return nil, err
		}
		if page.StackSummaries == nil {
			return nil, errors.New("incomplete list of CloudFormation stacks")
		}
		if err := seen.check("ListStacks", page.NextToken, false); err != nil {
			return nil, err
		}
		for i := range page.StackSummaries {
			stack := &page.StackSummaries[i]
			if stack.StackStatus == cfntypes.StackStatusDeleteComplete {
				continue
			}
			if aws.ToString(stack.StackId) == "" || stack.StackStatus == "" {
				return nil, errors.New("incomplete list of CloudFormation stacks")
			}
			if err := members.read(ctx, client, stack.StackId); err != nil {
				return nil, err
			}
		}
	}
	return members, nil
}

func (m stackMembers) read(ctx context.Context, client *cloudformationSDKReader, stack *string) error {
	seen := awsPageTokens{}
	resources := cloudformation.NewListStackResourcesPaginator(client, &cloudformation.ListStackResourcesInput{StackName: stack})
	for resources.HasMorePages() {
		page, err := resources.NextPage(ctx)
		if err != nil {
			return err
		}
		if page.StackResourceSummaries == nil {
			return errors.New("incomplete list of CloudFormation stack resources")
		}
		if err := seen.check("ListStackResources", page.NextToken, false); err != nil {
			return err
		}
		for i := range page.StackResourceSummaries {
			r := &page.StackResourceSummaries[i]
			if r.ResourceStatus == cfntypes.ResourceStatusDeleteComplete || r.ResourceStatus == cfntypes.ResourceStatusDeleteSkipped {
				continue
			}
			id := aws.ToString(r.PhysicalResourceId)
			if id == "" {
				if r.ResourceStatus == cfntypes.ResourceStatusCreateFailed {
					continue // Never created.
				}
				// The object can already exist while its stack is created.
				return errors.New("a CloudFormation stack resource has no physical ID yet; scan again after the stack operation")
			}
			for _, name := range physicalNames(id) {
				m[name] = true
			}
		}
	}
	return nil
}
