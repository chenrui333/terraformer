// SPDX-License-Identifier: Apache-2.0

package inventory

import "github.com/chenrui333/terraformer/internal/lazyregexp"

func init() {
	Register("aws_eks_fargate_profile", Capability{Service: "eks", Fields: []string{"namespaces"}, StateID: lazyregexp.New(`^[A-Za-z0-9][A-Za-z0-9_-]{0,99}:[A-Za-z0-9][A-Za-z0-9_-]{0,62}$`)})
	// Policy names in state are not unique across Auto Scaling groups. The
	// colon that AWS forbids in group names keeps the two names separable.
	Register("aws_autoscaling_policy", Capability{Service: "auto_scaling", Fields: []string{"policy_type", "enabled", "adjustment_type", "target_value"}, StateID: lazyregexp.New(`^arn:aws[a-z0-9-]*:autoscaling:[a-z0-9-]+:[0-9]{12}:scalingPolicy:[^:]+:autoScalingGroupName/[^:[:cntrl:]]{1,255}:policyName/[^[:cntrl:]]{1,255}$`)})
	Register("aws_ec2_fleet", Capability{Service: "ec2", Fields: []string{"type", "state"}, StateID: lazyregexp.New(`^fleet-[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)})
	Register("aws_ecr_replication_configuration", Capability{Service: "ecr", Fields: []string{"rule_count", "destinations"}, StateID: lazyregexp.New(`^[0-9]{12}$`)})
	Register("aws_ecs_capacity_provider", Capability{Service: "ecs", Fields: []string{"status", "managed_scaling", "managed_scaling_target_capacity", "managed_termination_protection"}, StateID: lazyregexp.New(`^arn:aws[a-z0-9-]*:ecs:[a-z0-9-]+:[0-9]{12}:capacity-provider/([A-Za-z0-9_-]{1,255}/)?[A-Za-z0-9_-]{1,255}$`)})
}
