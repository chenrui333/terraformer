# Read-only AWS inventory

```sh
terraformer inventory aws --profile audit --region us-west-2 --types aws_vpc,aws_subnet,aws_security_group > network.json
terraformer inventory aws --profile audit --region global --types aws_iam_role > roles.json
terraformer inventory aws --profile audit --region us-west-2 --types aws_db_instance,aws_rds_cluster > databases.json
```

These examples cover the original six types. For the types available in your build, run `terraformer inventory --help`. Choose global and regional collections in separate invocations. Some collections require listing parents or reading tags even when you do not select those parents for output.

* [Networking, RAM and Route 53](inventory-network.md)
* [EKS, ECS and compute](inventory-compute.md)
* [Load balancers and targets](inventory-lb.md)
* [Databases and storage](inventory-data.md)
* [EFS file systems and replication](inventory-efs.md)
* [Log groups, flow logs, backup vaults, alarms, trails and streams](inventory-audit.md)
* [Messaging, event rules and MSK](inventory-messaging.md)
* [IAM, encryption and certificates](inventory-identity.md)
* [CloudFront](inventory-cloudfront.md)

Discovery does not run a Terraform plugin, refresh state or generate configuration. Keep snapshots private: names, network ranges and trusted principal identities reveal infrastructure. Role relationships list allowed principals, not effective access or trust conditions. Database snapshots describe configuration metadata, not contents. `owner_account` identifies an explicitly observed foreign AWS owner, not a Terraform workspace. Missing ownership or relationship evidence does not establish that a resource is unmanaged. VPCs, subnets, security groups, databases and other types whose responses include tags are `external` if a tag names CloudFormation or [another manager](adoption.md#objects-that-another-tool-manages). Snapshots contain a code for the manager, not the tags.

Inventory uses one set of credentials for every page and checks the STS caller before and after the scan. Renew expired credentials and retry the whole scan. Remove custom endpoint overrides. For `--region global`, set the profile or SDK region to a region in the intended partition (default `us-east-1`). Inventory checks the partition at discovery time; version 1 does not record it separately for global IAM. Keep global snapshots from different partitions separate.

JSON version 1 identifies a resource by provider, account, region, type and ID. A complete collection with an empty list is an observed absence in that scope. An omitted type was not requested. `denied`, `unavailable` and `incomplete` are not evidence of absence. A failed scan returns nonzero even if partial JSON was emitted; a failed identity check discards the snapshot. Never replace a known-good snapshot without checking the exit status.

A failed later page makes a collection `incomplete` even if earlier pages were empty. Missing lists and IAM or RDS objects whose ARN does not match the scan also make the collection `incomplete`. A duplicate identity invalidates the snapshot. If stdout fails or the command is interrupted, discard the output.

An optional setting that a successful read shows to be unused has the value [`(not set)`](comparison.md#settings-without-a-value). A missing field was not established or not recorded, and is not evidence that the setting is unused.

Account ownership is not proof that a resource is unmanaged. Default network resources, service-linked roles, foreign-owned resources and cluster-managed database members are not independent adoption candidates. Network resources without enough evidence to rule out a default are marked `unknown` unless already known to be external. Neither a snapshot nor a comparison authorizes applying changes.

## Looking for other managers

[Adoption suggestions](adoption.md) for most types need a check of the region's stacks and of the object's tags for another manager. A plain scan does not include it. Many list responses have no tags. CloudFormation also did not tag every type from the start, so an object of an older stack can have no tags. Add `--inspect-managers` to look for both:

```sh
terraformer inventory aws --profile audit --region us-west-2 --types aws_s3_bucket,aws_lb --inspect-managers > review.json
```

This is a check of stacks and tags in one region, **not proof that nothing else manages the object**. It cannot find a script, a tool that leaves no tag, or a CloudFormation custom resource that [calls another region or account](https://docs.aws.amazon.com/cdk/api/v2/docs/aws-cdk-lib.custom_resources.AwsCustomResource.html) or reports an ID of its own choice.

The option reads two things:

- **Stacks:** all resources of all CloudFormation stacks in the region. This needs `cloudformation:ListStacks` and `cloudformation:ListStackResources`, and at least one request for each stack. An object that a stack has becomes `external`. The comparison uses the name or ID that CloudFormation documents for the type, but not the type itself, so it can also exclude an object that shares its name with one in a stack.
- **Tags:** those of the types in this table, with one request for each account-owned object.

It is off by default because of these permissions and requests. A snapshot without it stays valid, but gives no suggestion for the [types that need the proof](adoption.md#objects-that-another-tool-manages).

| Type | Additional permission |
| --- | --- |
| `aws_s3_bucket` | `s3:GetBucketTagging` |
| `aws_ecs_cluster` | `ecs:DescribeClusters` |
| `aws_ecs_capacity_provider` | `ecs:DescribeCapacityProviders` |
| `aws_backup_vault`, `aws_backup_plan` | `backup:ListTags` |
| `aws_db_parameter_group`, `aws_rds_cluster_parameter_group` | `rds:ListTagsForResource` |
| `aws_cloudwatch_event_bus`, `aws_cloudwatch_event_rule` | `events:ListTagsForResource` |
| `aws_scheduler_schedule_group` | `scheduler:ListTagsForResource` |

For each `aws_secretsmanager_secret` it also needs `secretsmanager:DescribeSecret`, because only that response tells whether the secret replicates one of another account. Such a replica is `external`. The list of secrets can be [up to five minutes old](https://docs.aws.amazon.com/secretsmanager/latest/apireference/API_ListSecrets.html), so a deletion, an owning service or a manager's tag in the newer response also counts. That response can only rule out a suggestion, never allow one. If it has no tag list, the tags count as not inspected.

The snapshot records that stacks and tags were read and which kind of manager they name. It never contains a tag key, a tag value or a stack name. If a read is denied or throttled, or a response has no list, the whole collection is `incomplete` and the command exits nonzero. This also happens while a stack creates a resource that has no ID yet: scan again after the stack operation. The option needs one region, not `global`, and cannot be combined with `--ecs-config-links`.

Other types stay out for a reason. Elastic Beanstalk and Amplify create SNS topics without a tag or a stack resource. CloudFormation does not put its system tags on SQS queues, KMS keys, CloudFront distributions, ElastiCache groups, RAM shares, IAM OIDC providers and Route 53 health checks, so their tags cannot rule it out. [Its type schemas](https://docs.aws.amazon.com/cloudformation-cli/latest/userguide/resource-type-schema.html) report this in `cloudFormationSystemTags`. [The adoption guide](adoption.md#why-other-types-are-withheld) lists the evidence for each type.

## Snapshot versions and provenance

Version 1 remains the default and has no clock or build fields. Use version 2
when collecting evidence for later review, especially for global services:

```sh
terraformer inventory aws --profile audit --region global --types aws_iam_role --snapshot-version 2 > roles-v2.json
```

Both formats retain `account` (the observer), `region` (including `global`),
collection statuses and any explicit `owner_account` on a foreign resource.
Version 2 adds `provenance`:

- `partition` comes from the verified STS caller. `endpoint_region` is the SDK
  session region, not a replacement for `global` or a claim about where a
  global resource lives.
- `started_at` and `completed_at` bound collection in UTC, including partial
  scans. Completion time is not evidence that every read succeeded.
- `terraformer_version` and, when supplied at build time, `source_commit`
  identify the collector. A missing commit is unknown.
- `selected_types` lists the request, including denied and empty collections.
  `read_permissions` records each collector's registered AWS read permission,
  not a complete API trace, permission grant or proof of ownership.

Use a reader that supports the selected version. Readers reject future versions
and contradictory metadata. Graph and comparison reject partition conflicts.
Regional version 1 and version 2 inputs can be combined in the same partition.
Global version 1 has no verified partition on disk: never combine it with
version 2; rescan instead. With only version 1 inputs you must still keep
global evidence from different partitions separate. Adoption checks state
ARNs against the version 2 partition. Bindings without ARNs remain operator
assertions; verify the workspace's partition before binding it.

Canonical JSON is compact UTF-8 with a final newline. Collections and selected
types sort by type, resources by ID, map keys lexically, and evidence,
dependencies and links in stable order. Times use RFC 3339 in UTC. Scan times
and build metadata do not affect resource matching or drift. To check the
exact input bytes against an independently saved SHA-256 (including whitespace),
pass one digest per inventory in the same order:

```sh
terraformer graph --inventory roles-v2.json --inventory-sha256 "$ROLES_SHA256"
```

A digest detects changed bytes, not an untrusted source. Keep the digest and
the evidence under appropriate access controls.
