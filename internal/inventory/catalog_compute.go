// SPDX-License-Identifier: Apache-2.0

package inventory

// Pod associations need cluster scope and task definitions need revision
// scope. Neither can match by the provider's attributes.id alone.
func init() {
	const cluster = `[A-Za-z0-9][A-Za-z0-9_-]{0,99}`
	const principal = `arn:aws[a-z0-9-]*:iam::[0-9]{12}:(role|user)/([!-~]+/)?[A-Za-z0-9_+=,.@-]{1,64}`
	const ecsARN = `arn:aws[a-z0-9-]*:ecs:[a-z0-9-]+:[0-9]{12}:`
	register("aws_eks_cluster", "eks", `^`+cluster+`$`, "version authentication_mode endpoint_private_access endpoint_public_access public_access_cidrs deletion_protection support_type ip_family enabled_log_types secrets_kms_encryption", 0)
	register("aws_eks_node_group", "eks", `^`+cluster+`:[a-zA-Z0-9][a-zA-Z0-9_-]{0,62}$`, "version capacity_type ami_type min_size max_size disk_size instance_types", importByID)
	register("aws_eks_addon", "eks", `^`+cluster+`:[a-zA-Z0-9_-]+$`, "", 0)
	register("aws_eks_identity_provider_config", "eks", `^`+cluster+`:[a-zA-Z0-9][a-zA-Z0-9_.-]{0,99}$`, "type", 0)
	register("aws_eks_pod_identity_association", "eks", `^`+cluster+`,a-[a-z0-9]+$`, "cluster_name namespace service_account role_arn", importByID)
	register("aws_eks_access_entry", "eks", `^`+cluster+`:`+principal+`$`, "type kubernetes_groups", 0)
	register("aws_eks_access_policy_association", "eks", `^`+cluster+`#`+principal+`#arn:aws[a-z0-9-]*:eks::aws:cluster-access-policy/[A-Za-z0-9_-]+$`, "scope namespaces", 0)
	register("aws_autoscaling_group", "auto_scaling", `^[^[:cntrl:]]{1,255}$`, "min_size max_size desired_capacity health_check_type health_check_grace_period max_instance_lifetime on_demand_percentage", 0)
	// Schedule state retains only the action name, which can repeat across groups.
	register("aws_autoscaling_schedule", "auto_scaling", `^arn:aws[a-z0-9-]*:autoscaling:[a-z0-9-]+:[0-9]{12}:scheduledUpdateGroupAction:[^:]+:autoScalingGroupName/[^[:cntrl:]]{1,255}:scheduledActionName/[^[:cntrl:]]{1,255}$`, "min_size max_size desired_capacity start_time end_time recurrence time_zone", 0)
	register("aws_launch_template", "auto_scaling", `^lt-[0-9a-f]{17}$`, "default_version latest_version", 0)
	register("aws_ecs_cluster", "ecs", `^`+ecsARN+`cluster/[a-zA-Z0-9_-]{1,255}$`, "", importByID)
	// Short ARNs lack cluster scope and cannot safely match provider state.
	register("aws_ecs_service", "ecs", `^`+ecsARN+`service/[a-zA-Z0-9_-]{1,255}/[a-zA-Z0-9_-]{1,255}$`, "resource_management_type", 0)
	register("aws_ecs_task_definition", "ecs", `^`+ecsARN+`task-definition/[A-Za-z0-9_-]{1,255}:[1-9][0-9]*$`, "revision", 0)
	register("aws_lambda_function", "lambda", `^[A-Za-z0-9_-]{1,64}$`, "runtime package_type memory_size timeout", 0)
}
