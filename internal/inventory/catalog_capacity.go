// SPDX-License-Identifier: Apache-2.0

package inventory

func init() {
	register("aws_eks_fargate_profile", "eks", `^[A-Za-z0-9][A-Za-z0-9_-]{0,99}:[A-Za-z0-9][A-Za-z0-9_-]{0,62}$`, "namespaces", 0)
	// Policy names in state are not unique across Auto Scaling groups. The
	// colon that AWS forbids in group names keeps the two names separable.
	register("aws_autoscaling_policy", "auto_scaling", `^arn:aws[a-z0-9-]*:autoscaling:[a-z0-9-]+:[0-9]{12}:scalingPolicy:[^:]+:autoScalingGroupName/[^:[:cntrl:]]{1,255}:policyName/[^[:cntrl:]]{1,255}$`, "policy_type enabled adjustment_type target_value", 0)
	register("aws_ec2_fleet", "ec2", `^fleet-[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`, "type state", 0)
	register("aws_ecr_replication_configuration", "ecr", `^[0-9]{12}$`, "rule_count destinations", 0)
	register("aws_ecs_capacity_provider", "ecs", `^arn:aws[a-z0-9-]*:ecs:[a-z0-9-]+:[0-9]{12}:capacity-provider/([A-Za-z0-9_-]{1,255}/)?[A-Za-z0-9_-]{1,255}$`, "status managed_scaling managed_scaling_target_capacity managed_termination_protection", importByID)
}
