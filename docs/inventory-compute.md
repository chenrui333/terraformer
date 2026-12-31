# AWS compute inventory

Select the following regional types in an [inventory scan](inventory.md). A child selection lists its parents, but does not emit them or collect sibling types. These observations are not import recommendations. An account match identifies the AWS account, not the team or deployment system that should manage a resource.

Repeated identities, inconsistent parent or role metadata, and interrupted pagination mark the affected collection incomplete. Earlier valid observations are retained. Access principals and Pod Identity target roles can refer to another account in the same AWS partition.

VPC, subnet and security group links are inferred. Compute responses report these IDs but do not identify their owner in shared networks.

## EKS

Each type requires `eks:ListClusters`, plus the following EKS actions. IDs include the cluster where a child name alone would be ambiguous.

| Type | Inventory ID | Additional actions | Observations |
| --- | --- | --- | --- |
| `aws_eks_cluster` | name | `DescribeCluster` | Version, support type, authentication mode, endpoint access flags and public CIDRs, IP family, deletion protection, enabled control plane log types, `secrets_kms_encryption` (a KMS key configured for the cluster), network, KMS key, cluster role, Auto Mode node role and inferred IAM OIDC provider links |
| `aws_eks_identity_provider_config` | `cluster:config` | `ListIdentityProviderConfigs` | External OIDC login configuration name, type and cluster link; ownership unknown without `--inspect-managers` |
| `aws_eks_node_group` | `cluster:group` | `ListNodegroups`, `DescribeNodegroup` | Version, capacity and AMI types, minimum and maximum size, disk size, instance types, node role, subnets, remote access security groups, backing groups and launch template IDs |
| `aws_eks_fargate_profile` | `cluster:profile` | `ListFargateProfiles`, `DescribeFargateProfile` | Selected namespaces, cluster, subnets and pod execution role, not the application's identity. Selector labels are omitted. |
| `aws_eks_addon` | `cluster:addon` | `ListAddons` | Name and cluster link only; ownership unknown without `--inspect-managers` |
| `aws_eks_pod_identity_association` | `cluster,association-id` | `ListPodIdentityAssociations`, `DescribePodIdentityAssociation` | Namespace, service account, IAM role and optional target role; add-on owners are external |
| `aws_eks_access_entry` | `cluster:principal-arn` | `ListAccessEntries`, `DescribeAccessEntry` | Entry type, Kubernetes groups and global IAM principal, including its account |
| `aws_eks_access_policy_association` | `cluster#principal-arn#policy-arn` | `ListAccessEntries`, `ListAssociatedAccessPolicies` | Access entry, cluster and IAM principal links, scope and sorted namespaces |

The EKS platform version is not recorded because AWS upgrades it automatically. Node groups report their disk size and instance types as `(not set)` when a launch template can supply them. Their desired size is omitted because autoscalers change it.

A cluster's service-account issuer suggests a possible same-account IAM OIDC provider. The link does not establish that the provider exists or that any role trusts it. An unrecognized issuer makes the collection incomplete: inventory omits the inferred link, retains the cluster and continues scanning. External OIDC login configurations are separate: a plain scan lists their names without reading issuer settings, client IDs or required claims. With [`--inspect-managers`](inventory.md#looking-for-other-managers), `eks:DescribeIdentityProviderConfig` returns these settings together with the tags. The snapshot leaves them out.

[Adoption](adoption.md) matches pod identities by cluster name and association ID together. Only account-owned associations with explicit caller evidence and no add-on owner are eligible for targeted review blocks. Nonstandard access entries, policy attachments and non-active clusters and groups have unknown ownership. A cluster that rejects access APIs (for example, ConfigMap-only authentication) makes the requested access collection incomplete, not empty.

A plain scan avoids `DescribeAddon` because it returns the full add-on configuration. With `--inspect-managers`, inventory calls it for the ARN, status and tags, and leaves the configuration out of the snapshot. Pod identity role ARNs are not in the list response. `DescribePodIdentityAssociation` can incidentally return an inline IAM policy alongside those ARNs. The snapshot excludes the policy, tags, certificate data and diagnostic messages.

## Auto Scaling and EC2

- `aws_autoscaling_group` uses the group name and `autoscaling:DescribeAutoScalingGroups`. It records capacity bounds and desired capacity, health check type and grace period, maximum instance lifetime, the On-Demand percentage of a mixed instances policy, subnet and target group links, classic load balancers, launch configurations and template IDs including mixed-instance overrides. It does not enumerate instances or read launch configuration bodies. Operator-managed groups, groups that CodeDeploy creates, and tags of EKS, ECS, Batch, CloudFormation or another manager flag external management. Other groups being deleted have unknown ownership.
- `aws_autoscaling_schedule` uses `autoscaling:DescribeScheduledActions` directly, including managed resources. The full action ARN distinguishes schedules with the same name on different groups. Observations link the group and report configured capacity targets (including zero), UTC start and end times, recurrence and time zone when present. Ownership is unknown. Adoption checks the state ARN against the group and action name.
- `aws_launch_template` uses the template ID and `ec2:DescribeLaunchTemplates`. It reports default and latest version numbers, not version bodies or user data. The creator alone does not prove ownership. EC2 operator management, an EKS node group service-role creator, or EKS, Karpenter or CloudFormation tag markers flag external management.
- `aws_ec2_fleet` uses the fleet ID and `ec2:DescribeFleets`. It records fleet type, state and launch template links, not specific template versions. If EC2 returns only a template name, inventory retains the fleet and any other verified links, marks the collection incomplete and continues without looking up the template. Deleted fleet history is excluded. EC2 [lists an `instant` fleet only if the request names its ID](https://docs.aws.amazon.com/AWSEC2/latest/APIReference/API_DescribeFleets.html), so this scan never shows one that you do not already know. A complete scan covers every `maintain` and `request` fleet and can establish that one is gone. It says nothing about `instant` fleets.
- `aws_autoscaling_policy` uses `autoscaling:DescribePolicies`, including managed resources. It records the policy ARN, group, policy type, enabled flag when available, adjustment type and target tracking value, not metric expressions. Policy names can repeat across groups, so state matching requires the group name as well.

- `aws_appautoscaling_target` and `aws_appautoscaling_policy` use `application-autoscaling:DescribeScalableTargets` and `application-autoscaling:DescribeScalingPolicies`, once per service namespace. IDs are the import form, `namespace/resource/dimension` with `/policy` added for policies, because a table's read and write targets share one resource ID. Targets record their capacity limits and suspended activities, and link the ECS service, table, Aurora cluster, replication group or fleet that they scale. Policies record the type, target value, cooldowns, scale-in flag, adjustment type and metric aggregation. A setting that belongs to another type of policy is `(not set)`. Metric names and alarms are not recorded.

The group also links its service-linked IAM role when reported. Controller tags are review signals, not proof of authority. Their values are not copied. Names alone never determine ownership.

Lifecycle hooks are excluded. [DescribeLifecycleHooks](https://docs.aws.amazon.com/autoscaling/ec2/APIReference/API_DescribeLifecycleHooks.html) returns [user-defined notification metadata](https://docs.aws.amazon.com/autoscaling/ec2/APIReference/API_LifecycleHook.html) without a field selector. AWS Config's [queryable resource schemas](https://github.com/awslabs/aws-config-resource-schema/tree/master/config/properties/resource-types) do not offer a lifecycle hook projection. An absent hook observation does not mean the group has no hooks.

## ECS

- `aws_ecs_cluster` uses the cluster ARN from `ecs:ListClusters`.
- `aws_ecs_service` uses `ecs:ListClusters` and `ecs:ListServices` with separate `CUSTOMER` and `ECS` filters. ECS-managed Express services are external. Customer-managed services have unknown ownership because the list does not identify the deployment controller. The service links its cluster. Inventory avoids `DescribeServices`, which could return arbitrary log options and events. Long service ARNs are IDs. Legacy short ARNs use `cluster-arn#service-arn` to distinguish same-named services in different clusters and cannot match state by ID alone.
- `aws_ecs_task_definition` uses `ecs:ListTaskDefinitions` for **all active revisions**, keyed by full ARN. No task bodies, container definitions or environment variables are requested. Adoption matches a fixed revision by full ARN, family and revision together. A family-only ID or `track_latest` does not identify a fixed revision.

- `aws_ecs_capacity_provider` uses `ecs:DescribeCapacityProviders` regionally and for each cluster from `ecs:ListClusters`. Providers are keyed by ARN and link clusters and backing Auto Scaling groups. Those backed by a group also record managed scaling, its target capacity and managed termination protection. Managed Instances link the infrastructure role, instance profile and network dependencies. AWS built-ins `FARGATE` and `FARGATE_SPOT` are excluded.
- `aws_ecs_cluster_capacity_providers` uses `ecs:ListClusters` and `ecs:DescribeClusters`, keyed by cluster name. It records the associated provider names and the default strategy as `provider:base=N:weight=N`. Every live cluster has an observation, because Terraform can also manage an empty association. An empty list is `(not set)`. Ownership is unknown. The cluster response names providers without their ARNs, so clusters with custom providers also need `ecs:DescribeCapacityProviders` to link them. If that read fails, inventory keeps the names, adds no provider link, marks the collection incomplete and continues with the other clusters. Cluster settings, logging configuration and tags are not requested.

By default, service and task definition inventory uses only the direct lists above. To request inferred relationships, add `--ecs-config-links` with at least one of `aws_ecs_service` or `aws_ecs_task_definition`:

```sh
terraformer inventory aws --region us-east-1 --types aws_ecs_service,aws_ecs_task_definition --ecs-config-links
```

After a successful nonempty list, this option uses `config:SelectResourceConfig` for that type only. It requests the service ARN, cluster and task definition ARN, or the task definition ARN and its task and execution role ARNs. Only listed identities receive inferred links; Config records cannot add resources. **Collections that use Config are incomplete**, even on success: recording can lag or omit relationships. The command writes the snapshot and exits nonzero. A denied Config query retains the listed identities without falling back to a broader API.

## Instances, volumes and network interfaces

EC2 names the owner account of each object here except for launch configurations and placement groups, whose ARNs do. An object whose tags name another manager, or that an AWS service operates, is external.

| Type | Permission | State ID | What the scan records |
| --- | --- | --- | --- |
| `aws_instance` | `ec2:DescribeInstances` | Instance ID | Type, purchase lifecycle, tenancy, EBS optimization, monitoring, source/destination check, hibernation, CPU options and metadata service options. Links to its network, volumes, interfaces and placement group. Terminated instances are left out. Instances of an Auto Scaling group are external. User data is not requested. |
| `aws_ebs_volume` | `ec2:DescribeVolumes` | Volume ID | Type, size, IOPS, throughput, encryption, multi-attach and zone ID, because accounts can use different names for one zone. IOPS of a `gp2` volume follow from its size and are `(not set)`. A volume can also be a block of its instance. |
| `aws_ebs_snapshot` | `ec2:DescribeSnapshots` | Snapshot ID | Volume size, encryption and storage tier of the snapshots that this account owns. Large accounts can have many. EC2 can hide snapshots of managed resources, so a snapshot that is not in the list is never reported as absent. |
| `aws_network_interface` | `ec2:DescribeNetworkInterfaces` | Interface ID | Interface type, source/destination check and the number of addresses, not the addresses. Interfaces that a service requested are external. |
| `aws_placement_group` | `ec2:DescribePlacementGroups` | Group name | Strategy, partition count and spread level |
| `aws_launch_configuration` | `autoscaling:DescribeLaunchConfigurations` | Name | Type, EBS optimization, public address, monitoring, tenancy, spot price and metadata service options. The response can contain user data, which inventory discards. |

## Private ECR

- `aws_ecr_repository` uses `ecr:DescribeRepositories` in the current account and region. It records image tag mutability, repository scan-on-push and encryption settings when reported, linking explicit KMS keys or aliases. This does not establish effective registry scanning or capture tag exclusions.
- `aws_ecr_lifecycle_policy` adds `ecr:GetLifecyclePolicy` per repository **only when selected**. The API returns a policy document; inventory retains just the number of rules and a repository link. Equal counts do not imply equivalent retention. A missing policy is normal; a missing repository, denial or inconsistent response after listing makes the collection incomplete.

Both IDs are the full repository name, including any namespace. Neither observation recommends adoption. Inventory does not request images, credentials, repository permissions, tags or policy previews.

`aws_ecr_replication_configuration` uses `ecr:DescribeRegistry` and the source registry ID. It reports the rule count and distinct destination `account:region` pairs, not repository filters. An empty rule list produces no observation. Destinations do not establish which repositories or images replicated.

## Lambda

`aws_lambda_function` uses `config:SelectResourceConfig` to request function names and ARNs, runtime, package type, memory, timeout, role and network identifiers from regional AWS Config records. The observation ID is the unqualified function name. **This collection is always incomplete on successful reads**: recording is optional and may lag or omit functions. An empty response does not establish absence. A first-call denial is reported separately.

| Type | Inventory ID | Import ID | Actions |
| --- | --- | --- | --- |
| `aws_lambda_event_source_mapping` | mapping UUID | same | `lambda:ListEventSourceMappings` |
| `aws_lambda_alias` | alias ARN, as in state | `function/alias` | `config:SelectResourceConfig`, `lambda:GetAccountSettings`, `lambda:ListAliases` |
| `aws_lambda_function_url` | `function` or `function/alias` | same | `config:SelectResourceConfig`, `lambda:GetAccountSettings`, `lambda:ListFunctionUrlConfigs` |
| `aws_lambda_function_event_invoke_config` | `function` or `function/qualifier` | `function` or `function:qualifier` | `config:SelectResourceConfig`, `lambda:GetAccountSettings`, `lambda:ListFunctionEventInvokeConfigs` |
| `aws_lambda_provisioned_concurrency_config` | `function,qualifier` | same | `config:SelectResourceConfig`, `lambda:GetAccountSettings`, `lambda:ListProvisionedConcurrencyConfigs` |

**Every collection but the event source mappings is complete only if every function was read.** Lambda lists these types only per function, and inventory takes the function names from AWS Config, which can miss functions. It then compares the number of functions that Lambda answered for with the function count in `lambda:GetAccountSettings`, before and after the reads. If both counts agree, the collection is complete and [snapshot comparison](comparison.md) reports changed settings normally. If Config misses a function, a function appears during the scan or the count is denied, the collection stays incomplete and is not evidence of absence. The count can lag, and it does not change if one function replaces another during the scan. Adoption therefore never reports an alias or URL in state as `absent`, and a comparison reports one that only one side has as `unknown`. Functions deleted since Config recorded them are skipped. The scan stops at the first denied function and keeps earlier observations.

- **Event source mappings** record the kind of source, state, function qualifier, batch size and window, retry and record age limits, batch splitting, parallelization, tumbling window, maximum concurrency, response types and starting position. A setting that the kind of source cannot have is `(not set)`. A setting that Lambda omits for any other reason is not recorded. Mappings link their function and alias, and an SQS queue, Kinesis stream or DynamoDB table source, which can belong to another account. SQS and SNS failure destinations are linked too. MSK sources are not linked, because their ARN does not distinguish provisioned from serverless clusters; Amazon MQ, DocumentDB and self-managed Kafka sources record only their kind. Mappings that are not `Enabled` or `Disabled` have unknown ownership. S3 and Kafka failure destinations, filter patterns, broker addresses, Kafka topic names, Amazon MQ queue names and source credential locations are omitted.
- **Aliases** record the function version and any additional version weights, and link their function. Descriptions are omitted.
- **Function URLs** record the authorization type, invoke mode and whether CORS is configured, and link their function and alias. The endpoint and CORS values are omitted. A URL whose Terraform `function_name` is an ARN has a different state ID. It does not match and counts as unsupported.
- **Event invoke configurations** record the maximum event age, the number of retries and the service of each destination. They link the function and the destination: an SNS topic, an SQS queue, a function or an event bus, and for failures also an S3 bucket. A bucket ARN names no account or region, so that link is inferred. The version of a destination function is part of the setting, for example `lambda:7`. A destination that inventory cannot read makes the collection incomplete. The configuration of `$LATEST` has the ID of the function, because Lambda reports both the same way.
- **Provisioned concurrency** records the requested number and the status. Terraform state has the [allocated number](https://github.com/hashicorp/terraform-provider-aws/blob/v6.75.0/internal/service/lambda/provisioned_concurrency_config.go) instead, which is lower while Lambda starts instances. Application Auto Scaling can change the number.

Only an event source mapping can get an [adoption suggestion](adoption.md), with `--inspect-managers`. None of the other types recommends an import or a move.

[Lambda ListFunctions](https://docs.aws.amazon.com/lambda/latest/api/API_ListFunctions.html) can return environment variables and does not support selecting fields. Inventory therefore never calls it, reads function configuration directly, fetches code or falls back to a broader query. Config observations do not establish ownership or support reconstruction of function deployment packages.
