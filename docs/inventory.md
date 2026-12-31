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

- **Stacks:** all resources of all CloudFormation stacks in the region, including nested stacks and the stacks that a stack set has there. An object that a stack has becomes `external`. The comparison uses the name or ID that CloudFormation documents for the type, but not the type itself, so it can also exclude an object that shares its name with one in a stack.
- **Tags:** those of the types in the table below, with at least one request for each account-owned object. AWS Backup and Route 53 Resolver can return the tags of one object on several pages.

It is off by default because of its permissions and requests. A snapshot without it stays valid, but gives no suggestion for the [types that need the proof](adoption.md#objects-that-another-tool-manages).

### Requests for the stacks

The scan first lists the objects of all selected types. Then it reads the stacks once, one request at a time. At the end it lists the stacks again, to find those that changed in the meantime. The number of requests depends on the stacks in the region, not on the selected types:

| Stacks | `ListStacks` | `ListStackResources` |
| ---: | ---: | ---: |
| 50 | 2 | 50 |
| 500 | 10 | 500 |
| 2,000 | 40 | 2,000 |

The table assumes 100 stacks on a page, and one page of resources for each stack. AWS decides the page size, and each further page is one more request. The resources of a new or changed stack are read once more. `ListStacks` also returns stacks deleted in the last 90 days. They can add pages, but no other request. So select all types that you want to review in **one command**: a second command reads all stacks again. If no selected type can use the proof, or no object needs it, the stacks are not read.

A throttled request is tried up to 10 times, or more often if your AWS configuration sets a higher number of attempts. If a read still fails, all inspected collections with objects are `incomplete`, and the scan does not try again. It prints the AWS error code to stderr.

There is no faster option for a few objects. `DescribeStackResources` can look up one object, but only by the exact ID that CloudFormation recorded, which can differ from the ID in the scan. It also does not show an object that a stack is creating or replacing.

### Stacks with a running or failed update

CloudFormation [creates the new object of a replacement first and deletes the old one at the end](https://docs.aws.amazon.com/AWSCloudFormation/latest/UserGuide/view-stack-events.html). In the meantime the stack lists only the new object. The old one can also remain after a failed update or rollback. Its stack still has the same resource type, so all other objects of that type become `unknown` with the evidence `stack-operation-pending`. The same happens if a stack is new or changes during the scan, if one list has two versions of a stack, if one of its resources shows an operation that the status of the stack does not, or if a resource has no ID yet. Wait until the operation ends, or repair the stack, and scan again. Other types keep their proof.

### Permissions

These are all permissions that the option needs in addition to those of a plain scan. Leave out the actions for types that you do not select. A permission that covers only some stacks is not enough: one denied stack makes the inspection `incomplete`.

```json
{
  "Version": "2012-10-17",
  "Statement": [
    {
      "Effect": "Allow",
      "Action": [
        "cloudformation:ListStacks",
        "cloudformation:ListStackResources",
        "backup:ListTags",
        "dms:ListTagsForResource",
        "ecs:DescribeClusters",
        "eks:DescribeAddon",
        "eks:DescribeIdentityProviderConfig",
        "events:DescribeRule",
        "events:ListTagsForResource",
        "lambda:ListTags",
        "rds:ListTagsForResource",
        "route53resolver:ListTagsForResource",
        "s3:GetBucketTagging",
        "scheduler:ListTagsForResource",
        "secretsmanager:DescribeSecret",
        "states:DescribeStateMachine",
        "states:ListTagsForResource"
      ],
      "Resource": "*"
    }
  ]
}
```

| Type | Additional permission |
| --- | --- |
| `aws_s3_bucket` | `s3:GetBucketTagging` |
| `aws_ecs_cluster` | `ecs:DescribeClusters` |
| `aws_ecs_capacity_provider` | None. The plain scan needs `ecs:DescribeCapacityProviders` already. |
| `aws_backup_vault`, `aws_backup_plan` | `backup:ListTags` |
| `aws_db_parameter_group`, `aws_rds_cluster_parameter_group` | `rds:ListTagsForResource` |
| `aws_cloudwatch_event_bus` | `events:ListTagsForResource` |
| `aws_cloudwatch_event_rule` | `events:ListTagsForResource`, `events:DescribeRule` |
| `aws_scheduler_schedule_group` | `scheduler:ListTagsForResource` |
| `aws_db_proxy`, `aws_db_proxy_endpoint` | `rds:ListTagsForResource`. The scan also describes each object again, for its ARN. |
| `aws_eks_addon` | `eks:DescribeAddon` |
| `aws_eks_identity_provider_config` | `eks:DescribeIdentityProviderConfig` |
| `aws_lambda_event_source_mapping` | `lambda:ListTags` |
| `aws_route53_resolver_firewall_domain_list`, `aws_route53_resolver_firewall_rule_group`, `aws_route53_resolver_query_log_config` | `route53resolver:ListTagsForResource` |
| `aws_dms_replication_subnet_group` | `dms:ListTagsForResource` |
| `aws_sfn_state_machine` | `states:DescribeStateMachine`, `states:ListTagsForResource`. The scan asks for the metadata only, without the definition. |

The lists of EKS add-ons, identity provider configurations and DMS subnet groups name no owner. Without the option they stay `unknown`. The additional read proves the account by the ARN. `eks:DescribeAddon` also returns the configuration values of the add-on. The scan never copies them.

Another account can put an EventBridge rule on a bus of this account. The ARN and the list of rules then name only this account, but a stack of the other account can manage the rule. Only `events:DescribeRule` tells [who created it](https://docs.aws.amazon.com/eventbridge/latest/APIReference/API_DescribeRule.html). A rule of another account is `external` with the evidence `foreign-creator`. A rule without a creator in the response is `unknown` with the evidence `creator-unverified`. For the other types that can get a proposal, AWS documents no way to create the object in another account. EFS access points are the least certain: AWS names their owner, but does not say that only the owner of the file system can create them.

For each `aws_secretsmanager_secret` it also needs `secretsmanager:DescribeSecret`, because only that response tells whether the secret replicates one of another account. Such a replica is `external`. The list of secrets can be [up to five minutes old](https://docs.aws.amazon.com/secretsmanager/latest/apireference/API_ListSecrets.html), so a deletion, an owning service or a manager's tag in the newer response also counts. That response can only rule out a suggestion, never allow one. If it has no tag list, the tags count as not inspected.

The snapshot records that stacks and tags were read and which kind of manager they name. It never contains a tag key, a tag value or a stack name. The whole collection is `incomplete` and the command exits nonzero if one of the additional reads is denied or still throttled, if its response has no list of stacks, stack resources or tags, or if a stack belongs to another account or region. Only the types in the table above have such a separate read of tags. For the other types, the plain scan returns the tags with the object. If they are missing there, or in the details of a secret, the collection can stay `complete`, but the tags count as not inspected. The option needs one region, not `global`, and cannot be combined with `--ecs-config-links`. Stacks in other regions are not read, also not for an object that one of them created here through a custom resource.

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
