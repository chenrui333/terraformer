# AWS audit metadata inventory

Select these types in a regional [inventory scan](inventory.md). They support
state comparison. Flow logs of a whole VPC and backup vaults, scanned with
[`--inspect-managers`](inventory.md#looking-for-other-managers), can also get [import
proposals](adoption.md). A link describes a reference, not
ownership of the target.

| Type | Read permission | State ID | What the scan records |
| --- | --- | --- | --- |
| `aws_cloudwatch_log_group` | `logs:DescribeLogGroups` | Full group name | Class, retention days, deletion protection and KMS key |
| `aws_flow_log` | `ec2:DescribeFlowLogs` | Flow log ID | Status, traffic type, aggregation interval, destination type, S3 bucket name and scoped links |
| `aws_backup_vault` | `backup:ListBackupVaults` | Standard vault name | State, lock flag, minimum and maximum retention days and KMS key |
| `aws_backup_vault_lock_configuration` | `backup:ListBackupVaults` | Vault name | Minimum and maximum retention days, and whether the lock is in compliance mode. Only vaults with a lock |
| `aws_backup_vault_policy` | `backup:ListBackupVaults`, `backup:GetBackupVaultAccessPolicy` | Vault name, for every kind of vault | Number of statements and deny statements, and whether an allow statement names every principal. No principals, actions or conditions. Only vaults with a policy |
| `aws_backup_vault_notifications` | `backup:ListBackupVaults`, `backup:GetBackupVaultNotifications` | Vault name, for every kind of vault | Event names and a link to the topic. Only vaults with notifications |
| `aws_backup_plan` | `backup:ListBackupPlans`, `backup:GetBackupPlan` | Plan ID | Number of rules, copy actions and continuous backup rules, the retention and cold storage periods in use, and links to vaults |
| `aws_backup_selection` | `backup:ListBackupPlans`, `backup:ListBackupSelections`, `backup:GetBackupSelection` | Selection ID | Number of included and excluded resources and tag conditions, whether it selects every resource, and links to its plan and role |

Backup plans whose ID has a prefix, such as `aws/efs/…` or `orgs/…`, belong to
an AWS service or an organization policy and are external. Selected resource
ARNs, tag keys and values, rule names and schedules are not recorded.

The scan does not request linked log accounts. A group or vault without an
owner ARN remains unverified. Foreign owners stay external. Groups under
`/aws/` or `/aws-managed/`, delivery-class groups, the default vault,
`aws-` vaults and vaults not confirmed available are not claimed. Service
vaults under `aws/` are excluded. The vault and vault lock types also exclude
nonstandard kinds of vaults. Retention values
that AWS does not return are recorded as [`(not set)`](comparison.md#settings-without-a-value),
not converted to zero. Vault lock bounds do not describe
the retention period of any individual recovery point.

EC2 does not report a flow log owner. A delivery role, source network or
log destination does not establish ownership. IAM role links keep the role
account and global scope. Log group ARNs and KMS key ARNs retain their
account and region. A group name alone or an unscoped VPC, subnet or transit
gateway ID yields only an inferred link. S3 bucket ARNs lack owner and region,
so only the bucket name is retained. Firehose is identified by destination
type only.

No events, streams, log contents, credentials or recovery points are
requested. `aws_backup_vault_policy` requests the whole access policy of each
vault, but the snapshot has only the counts and the flag in the table. Snapshots omit object prefixes, log formats, delivery error
messages and request identifiers. An interrupted or repeated page cursor
makes the collection incomplete; it cannot establish absence.

## Alarms, trails and streams

| Type | Read permission | State ID | What the scan records |
| --- | --- | --- | --- |
| `aws_cloudwatch_metric_alarm` | `cloudwatch:DescribeAlarms` | Alarm name | Metric, statistic, period, threshold, evaluation settings and the number of actions. Links to SNS topics in actions. Alarms of target tracking policies are external. |
| `aws_cloudwatch_composite_alarm` | `cloudwatch:DescribeAlarms` | Alarm name | Whether actions are enabled, their number and the suppressor periods, not the rule. The permission needs `Resource: "*"`: a policy that names alarm ARNs [does not return composite alarms](https://docs.aws.amazon.com/AmazonCloudWatch/latest/APIReference/API_DescribeAlarms.html). |
| `aws_cloudtrail` | `cloudtrail:DescribeTrails` | Trail ARN | Scope, global events, log file validation and whether the trail writes to CloudWatch Logs. A trail appears only in its home region. The trail of an organization is external in member accounts. |
| `aws_kinesis_stream` | `kinesis:ListStreams`, `kinesis:DescribeStreamSummary` | Stream ARN | Shards, retention, encryption, mode and record size. The shards of an on-demand stream are `(not set)`. |
| `aws_sfn_state_machine` | `states:ListStateMachines` | State machine ARN | Type only. Reading the logging settings would also return the definition. |

Alarm descriptions, composite rules, bucket names and definitions are not recorded.
