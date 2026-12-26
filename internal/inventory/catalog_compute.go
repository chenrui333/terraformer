// SPDX-License-Identifier: Apache-2.0

package inventory

import "regexp"

// Pod associations need cluster scope and task definitions need revision
// scope. Neither can match by the provider's attributes.id alone.
func init() {
	const cluster = `[A-Za-z0-9][A-Za-z0-9_-]{0,99}`
	const principal = `arn:aws[a-z0-9-]*:iam::[0-9]{12}:(role|user)/([!-~]+/)?[A-Za-z0-9_+=,.@-]{1,64}`
	const ecsARN = `arn:aws[a-z0-9-]*:ecs:[a-z0-9-]+:[0-9]{12}:`
	Register("aws_eks_cluster", Capability{Service: "eks", Fields: []string{"version", "authentication_mode", "endpoint_private_access", "endpoint_public_access", "public_access_cidrs", "deletion_protection", "support_type", "ip_family", "enabled_log_types", "secrets_kms_encryption"}, StateID: regexp.MustCompile(`^` + cluster + `$`)})
	Register("aws_eks_node_group", Capability{Service: "eks", Fields: []string{"version", "capacity_type", "ami_type", "min_size", "max_size", "disk_size", "instance_types"}, StateID: regexp.MustCompile(`^` + cluster + `:[a-zA-Z0-9][a-zA-Z0-9_-]{0,62}$`)})
	Register("aws_eks_addon", Capability{Service: "eks", StateID: regexp.MustCompile(`^` + cluster + `:[a-zA-Z0-9_-]+$`)})
	Register("aws_eks_identity_provider_config", Capability{Service: "eks", Fields: []string{"type"}, StateID: regexp.MustCompile(`^` + cluster + `:[a-zA-Z0-9][a-zA-Z0-9_.-]{0,99}$`)})
	Register("aws_eks_pod_identity_association", Capability{Service: "eks", Fields: []string{"cluster_name", "namespace", "service_account", "role_arn"}, StateID: regexp.MustCompile(`^` + cluster + `,a-[a-z0-9]+$`), ImportByID: true})
	Register("aws_eks_access_entry", Capability{Service: "eks", Fields: []string{"type", "kubernetes_groups"}, StateID: regexp.MustCompile(`^` + cluster + `:` + principal + `$`)})
	Register("aws_eks_access_policy_association", Capability{Service: "eks", Fields: []string{"scope", "namespaces"}, StateID: regexp.MustCompile(`^` + cluster + `#` + principal + `#arn:aws[a-z0-9-]*:eks::aws:cluster-access-policy/[A-Za-z0-9_-]+$`)})
	Register("aws_autoscaling_group", Capability{Service: "auto_scaling", Fields: []string{"min_size", "max_size", "desired_capacity", "health_check_type", "health_check_grace_period", "max_instance_lifetime", "on_demand_percentage"}, StateID: regexp.MustCompile(`^[^[:cntrl:]]{1,255}$`)})
	// Schedule state retains only the action name, which can repeat across groups.
	Register("aws_autoscaling_schedule", Capability{Service: "auto_scaling", Fields: []string{"min_size", "max_size", "desired_capacity", "start_time", "end_time", "recurrence", "time_zone"}, StateID: regexp.MustCompile(`^arn:aws[a-z0-9-]*:autoscaling:[a-z0-9-]+:[0-9]{12}:scheduledUpdateGroupAction:[^:]+:autoScalingGroupName/[^[:cntrl:]]{1,255}:scheduledActionName/[^[:cntrl:]]{1,255}$`)})
	Register("aws_launch_template", Capability{Service: "auto_scaling", Fields: []string{"default_version", "latest_version"}, StateID: regexp.MustCompile(`^lt-[0-9a-f]{17}$`)})
	Register("aws_ecs_cluster", Capability{Service: "ecs", StateID: regexp.MustCompile(`^` + ecsARN + `cluster/[a-zA-Z0-9_-]{1,255}$`)})
	// Short ARNs lack cluster scope and cannot safely match provider state.
	Register("aws_ecs_service", Capability{Service: "ecs", Fields: []string{"resource_management_type"}, StateID: regexp.MustCompile(`^` + ecsARN + `service/[a-zA-Z0-9_-]{1,255}/[a-zA-Z0-9_-]{1,255}$`)})
	Register("aws_ecs_task_definition", Capability{Service: "ecs", Fields: []string{"revision"}, StateID: regexp.MustCompile(`^` + ecsARN + `task-definition/[A-Za-z0-9_-]{1,255}:[1-9][0-9]*$`)})
	Register("aws_lambda_function", Capability{Service: "lambda", Fields: []string{"runtime", "package_type", "memory_size", "timeout"}, StateID: regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)})
}
