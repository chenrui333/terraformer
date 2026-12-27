# Review adoption against local state

`terraformer adopt` reads an [AWS inventory snapshot](inventory.md) and one or more **raw version 4** Terraform or OpenTofu state files. It prints to stdout. It does not contact a backend, run providers, change configuration, write state, or apply anything. `terraform show -json`, plans, encrypted files, and older state formats are not raw version 4 state.

```sh
terraformer adopt --inventory network.json --state app.tfstate --state shared.tfstate \
  --bind 1:aws:123456789012:us-east-1 --bind 2:aws:123456789012:us-east-1 \
  --format json
```

Use current, independently verified local copies of **all** relevant states. Supply each once. State numbers start at 1 in flag order. Without `--bind`, every comparable managed instance needs an AWS ARN matching the account, region, resource and service. An empty state needs a binding. A binding is your assertion that all comparable AWS resources in that file, **including every provider alias**, belong to the stated scope. Never bind a mixed-account or mixed-region state. A binding cannot override conflicting identity, provider, account or region information. Only `hashicorp/aws` from the Terraform and OpenTofu registries is recognized. Scan IAM separately with `global` in place of the region. Do not compare different partitions together.

Pass exactly one inventory. The command rejects repeated state files, including hard links and symlinks to the same file, and two snapshots with the same nonempty state lineage, even when their serial numbers differ. Choose the current snapshot rather than comparing backups as separate owners. A copied file without a lineage cannot be distinguished from an independent state, and a single stale copy cannot be detected offline. Verify the serial and lineage against your current workspace before review.

Provider identity fields, including a supplied ARN, must agree with resource attributes and inventory scope. A binding never resolves conflicting identity evidence. IAM ARNs from different partitions cannot be combined. Version 2 snapshots pin the partition for global reviews; global version 1 snapshots do not record it.

## Reusing reviewed workspace bindings

Use `--mapping FILE` **instead of** `--bind` to describe the workspace behind each local state. For example, save this as `workspaces.json` after replacing the sample lineages and provider addresses with the values from verified state copies:

```json
{
  "version": 1,
  "workspaces": [
    {
      "state": 1,
      "workspace": "platform",
      "lineage": "70e4d29d-63ee-4d9c-baf8-78a5ed51caae",
      "providers": [
        {"provider": "provider[\"registry.terraform.io/hashicorp/aws\"].east", "account": "123456789012", "region": "us-east-1"},
        {"provider": "provider[\"registry.terraform.io/hashicorp/aws\"].west", "account": "210987654321", "region": "us-west-2"}
      ]
    },
    {
      "state": 2,
      "workspace": "application",
      "lineage": "6dc7943d-f9ae-4599-959f-5dfd83e766ad",
      "providers": [
        {"provider": "provider[\"registry.opentofu.org/hashicorp/aws\"].env[\"prod\"]", "account": "123456789012", "region": "us-east-1"}
      ]
    }
  ]
}
```

```sh
terraformer adopt --inventory east.json --state platform.tfstate --state application.tfstate \
  --mapping workspaces.json --format json
```

Use unique, public workspace labels (letters, digits, `_`, `-`, `.`; start with a letter, digit or `_`). Each entry pins the flag position to a nonempty state lineage, not a file path or serial number. This lets you reuse the review with newer copies while rejecting swapped files. The labels are not backend names to look up. The command never selects a workspace or downloads state.

Bind every comparable provider **exactly**, including the registry, module prefix, alias and OpenTofu instance key when present. Provide at least one binding per workspace, including empty states. At least one provider must match the inventory scope. Use `global` for a separate global review. Conflicting evidence, a missing alias or a duplicate binding stops the report. Verified instances in other mapped accounts or regions count as out of scope, not owners. Never use a name or tag as a substitute for a binding.

### Reproduce a partial migration offline

The [sanitized fixtures](../internal/adoption/testdata/workspaces/) include Terraform and OpenTofu states with a duplicate VPC, an unowned bucket, an EKS cluster and a second account's VPC. From the repository root, run both reviews against the same mapping:

```sh
fixtures=internal/adoption/testdata/workspaces
terraformer adopt --inventory "$fixtures/east.json" --state "$fixtures/platform.json" \
  --state "$fixtures/application.json" --mapping "$fixtures/workspaces.json" --format json
terraformer adopt --inventory "$fixtures/west.json" --state "$fixtures/platform.json" \
  --state "$fixtures/application.json" --mapping "$fixtures/workspaces.json" --format json
```

The eastern review shows both owners of the shared VPC. The western review finds one managed VPC and excludes four eastern instances. The repeated VPC ID in the two inventories does not transfer ownership between accounts. With `--detailed-exitcode`, expect 6 for the first review and 0 for the second. Missing scans of supported state types return 3 (`insufficient_coverage`), not 5 (unsupported state or identity). A malformed mapping returns 4; unreadable files return 1. Conflicting state evidence returns 6. Without the flag, completed reports return 0.

## Reading the report

A single file may contain both IAM and regional resources. The command skips the opposite class and reports the count in `out_of_scope_instances`. Use separate global and regional inventories for the two reviews. OpenTofu provider `for_each` keys are preserved in each owner's `provider` field, separately from the resource key in `address`. Keys may vary across instances of one resource, but the provider source and alias must agree. Within a workspace, do not mix keyed and unkeyed addresses or numeric and string keys for the same provider configuration. A repeated managed resource address cannot split instances across different aliases.

Human output is the default; JSON version 1 contains `findings` and `unsupported_instances`. `inventory_item` (`#` in text) is the one-based position within a type sorted by ID. The report identifies owners by state number, provider configuration and full address, including nested modules and count or for_each keys. It omits state attributes, outputs, private data, arbitrary evidence, and filenames. **Keep reports private**: addresses, instance keys, aliases and explicitly requested import IDs may identify infrastructure.

- `managed` and `unmanaged` mean one or zero active owners in the supplied states. This is not proof about omitted states, other IaC tools, or external controllers. Data sources are not owners. Default VPC, subnet, security group and DHCP options state resources count as owners of their underlying objects.
- The AWS provider [registers equivalent `aws_alb` and `aws_lb` resources](https://github.com/hashicorp/terraform-provider-aws/blob/main/internal/service/elbv2/service_package_gen.go). Load balancers, target groups, target attachments, listeners, listener rules and listener certificates match under either spelling. DocumentDB and Neptune subnet groups count as owners of the `aws_db_subnet_group` they share with RDS. `aws_kms_external_key`, `aws_kms_replica_key` and `aws_kms_replica_external_key` count as owners of the same `aws_kms_key` ID. The report keeps each original address. This does not authorize a move or import.
- An `aws_rds_cluster_instance` scan matches the cluster member's exact state ID. With an `aws_db_instance` scan, the same address also owns the DB instance identified by `dbi_resource_id`, not its mutable display name. It cannot be moved to `aws_db_instance`.
- `duplicate_owners` needs manual investigation. Deposed instances are marked separately, never counted as active, and prevent adoption of that identity. Tainted instances still count as owners. A managed object with a tainted owner or an additional deposed owner has `blocked` readiness and returns detailed exit 6 even without a target (incomplete coverage still takes priority). Duplicate active addresses and invalid or repeated deposed keys at an address invalidate the state.
- `absent` means an active state object was not observed in a **complete collection of that type**. It is not an instruction to destroy or forget anything. `denied`, `incomplete`, `unavailable`, and `unsupported` do not establish absence. Unrecognized resource types are not matched; unsupported state instances are counted without exposing their data.
- `controller_or_external` and `unknown_ownership` require a separate ownership review. A matching state address does not override the reported ownership classification.

### Workspace and readiness summary

`summary` groups findings by account, region, service, type, workspace/state, inventory ownership, status and readiness. A duplicate appears once in each owning workspace, even if one workspace holds several addresses. Do not sum across workspaces for a unique object count. An unowned item has no workspace, even if a target was requested. State-only findings lack inventory ownership. Explicit foreign owners have their own account scope; a local address with the same ID is not their owner.

AWS-managed IAM policies use the ARN owner `aws` in the account column. They remain external even when a local policy has the same name.

If an older snapshot reports `foreign-account` without an `owner_account`, rescan it with the current version. The command stops rather than assigning a shared resource to the scanning account.

A nonempty ID outside an additional catalog type's matching rules (for example, a legacy short ECS service ARN) is unsupported, not evidence of absence. Review continues for other types. An unmatched local item is not labeled unmanaged if a state object with an unsupported ID [could mean it](#when-state-and-inventory-ids-differ); likewise an unmatched state item is not labeled absent if inventory contains one. Scope and provider conflicts still stop the review. VPCs, subnets, security groups, IAM roles, DB instances and RDS clusters still require valid identities.

Readiness describes **review**, never authorization to apply:

- `managed`: one untainted owner with complete coverage and account ownership.
- `review_ownership`: no owner in the supplied states; confirm that no other system manages it.
- `review_block`: an explicitly requested block is available for inspection.
- `blocked`, `insufficient_coverage`, `unsupported`: resolve the ownership, coverage or capability gap first. Check `status`, owner flags and `withheld` for details.

Additional catalog types require an exact identity and an explicit binding, even with an ARN. Neither a matching display name nor a dependency proves identity. For targeted items, `state_matching_only` means ownership review only, `foreign_owner` identifies a different owner account and `ambiguous_destination_scope` means the destination workspace has bindings outside the inventory scope.

For example, an ARN-only VPC review can read a state that also contains an internet gateway. If the inventory omits gateways, the unbound gateway counts toward `unsupported_instances` (detailed exit 5). It cannot establish scope for the state, and conflicting scope evidence or duplicate addresses still stop the review. With a verified binding, the omitted gateway scan instead means insufficient coverage (exit 3). If the inventory includes gateways, even a denied scan, bind the state or supply a reviewed mapping to compare that type.

### When state and inventory IDs differ

These comparisons follow the [AWS provider 6.75.0 read and import contracts](https://github.com/hashicorp/terraform-provider-aws/tree/v6.75.0/internal/service). Use the **inventory key** for `--target`, not a shortened state ID. A comparison does not imply that the key is importable.

| Resource | Required match |
| --- | --- |
| EKS pod identity association | `cluster,association-id`; the cluster name and association ID must be present in state. An association ARN, if supplied, must describe that same association. |
| Auto Scaling schedule | Full action ARN, including group and action. The same action name on two groups is not a match. |
| ECS task definition | Full ARN with the exact family and revision. `track_latest` is not a fixed revision and is unsupported. Inventory lists active revisions only. |
| IAM role, user and group policy attachments | Principal name (case insensitive) and complete, case-sensitive policy ARN, including its path. The policy must be local or AWS-managed in the same partition. Generated group IDs do not replace the pair. This does not identify inline, aggregate or exclusive policy ownership. |
| IAM inline role policy | Role name (case insensitive), `:` and the case-sensitive policy name. A match does not rule out the same policy in the role's `inline_policy` blocks. |
| Transit gateway route, table association and propagation | Table ID and canonical destination CIDR or attachment ID. State uses `_` between parts; inventory uses `/`. |
| SQS queue | Queue ARN. State records a [queue URL](https://github.com/hashicorp/terraform-provider-aws/blob/v6.75.0/internal/service/sqs/queue.go). Its host supplies the region, and its path the owner account and name. Accepted hosts are `sqs.REGION`, `sqs-fips.REGION`, the legacy `REGION.queue` and `queue.amazonaws.com` (`us-east-1`), with the DNS suffix of the region's partition, including GovCloud and China. Dual-stack `api.aws` names also match. Custom and interface endpoints are unsupported, even with an ARN. `url`, `arn` and `name`, if supplied, must describe the same queue. |
| EventBridge rule | `rule` on the default bus and `bus/rule` elsewhere, including `aws.partner/…` buses. A [bus ARN in the state ID](https://github.com/hashicorp/terraform-provider-aws/blob/v6.75.0/internal/service/events/rule.go) is reduced to its name after its account, region and partition agree with the binding. A rule on another account's bus is not matched here; review it in that account's scope. |
| Auto Scaling policy | Auto Scaling group and policy name in the policy ARN. State records [only the name as its ID](https://github.com/hashicorp/terraform-provider-aws/blob/v6.75.0/internal/service/autoscaling/policy.go), so `autoscaling_group_name` is required. The generated ARN component is ignored: recreating a policy changes it, but the provider still reads by group and name. |
| Load balancer target attachment | Target group ARN, target ID and port. Different spellings of one IP address match. The port must be [recorded in state](https://github.com/hashicorp/terraform-provider-aws/blob/v6.75.0/internal/service/elbv2/target_group_attachment.go), except for Lambda targets. A recorded zone must agree. If state omits the zone, exactly one observed registration must fit. The generated ID suffix from providers before 6.33 is not compared. |
| Endpoint service allowed principal | Service ID and exact principal. The provider [reads this pair](https://github.com/hashicorp/terraform-provider-aws/blob/v6.75.0/internal/service/ec2/vpc_endpoint_service_allowed_principal.go) and requires a single permission. A permission ID that state and inventory share settles the match even if this version does not know the permission type. Otherwise, if the observation has several permission types for one principal, it is unsupported. |
| Lambda function URL | `function` or `function/alias`. State keeps [the function name as configured](https://github.com/hashicorp/terraform-provider-aws/blob/v6.75.0/internal/service/lambda/function_url.go), so a function ARN is reduced to its name after its account, region and partition agree with the binding. An ARN that already includes a qualifier and a partial ARN are unsupported. |
| ECS cluster capacity providers | Cluster name. An [imported cluster ARN](https://github.com/hashicorp/terraform-provider-aws/blob/v6.75.0/internal/service/ecs/cluster_capacity_providers.go) in the state ID is reduced to its name, which must agree with `cluster_name`. |
| KMS key | Key ID. An [imported key ARN](https://github.com/hashicorp/terraform-provider-aws/blob/v6.75.0/internal/service/kms/key.go) in the state ID is reduced to its key ID. |
| S3 bucket versioning, server-side encryption, lifecycle, logging, CORS and Object Lock configuration | Exact bucket name. An optional `,expected-owner` in state must agree with the binding. This does not prove intentional configuration or rule out an inline setting. |
| Application Auto Scaling target and policy | `namespace/resource/dimension`, with `/policy` added for a policy. State records [only the resource ID](https://github.com/hashicorp/terraform-provider-aws/blob/v6.75.0/internal/service/appautoscaling/target.go) or the policy name as its ID, so `service_namespace`, `resource_id` and `scalable_dimension` are required. |
| Security group rule | Rule ID and direction. An [`aws_security_group_rule`](https://github.com/hashicorp/terraform-provider-aws/blob/v6.75.0/internal/service/ec2/vpc_security_group_rule.go) also matches if its `security_group_rule_id` names one rule. With several sources the provider records no ID. For an egress rule it can record the ID of a similar ingress rule. An object without a match is `unsupported`, never `absent`, and every rule of its direction could belong to it. |
| IAM user, group and their inline policies | Names are case insensitive. Inline policy names are not. |
| RAM principal and resource associations | Share ARN and the digest of the exact principal or resource from the provider's comma-separated pair. A recipient account is not the share owner. |
| Route 53 record | Zone, fully qualified name, record type and digest of any routing identifier. Relative names, wildcard or escaped spellings and missing FQDNs are unsupported. Record values and alias targets are not compared. |

For these types, a complete scan can confirm a match but cannot prove absence. An unmatched state owner remains visible with `unsupported` status instead of `absent`:

- SNS subscription lists omit the ARN while confirmation is pending. The [provider can already have the ARN](https://github.com/hashicorp/terraform-provider-aws/blob/v6.75.0/internal/service/sns/topic_subscription.go). The ARN identifies the topic account, not the subscriber. A foreign subscriber on a local topic remains external. A subscription to a foreign topic counts as out of scope only when the provider is bound to the subscriber, `owner_id` agrees and the topic is in the bound region and partition.
- EC2 lists an `instant` fleet only by ID, so scans miss these fleets. State that records the type `maintain` or `request` is still reported as `absent`.
- S3 notification, logging, CORS and Object Lock scans and access point scans exclude directory buckets.
- Lambda alias and function URL scans rely on a function count. AWS does not document its delay, and one function can replace another without changing it.
- An `aws_security_group_rule` can record the ID of another rule.
- S3 bucket policy, versioning, encryption and lifecycle scans list general purpose buckets only. A never-versioned bucket also returns no configuration, while the [provider retains `Disabled`](https://github.com/hashicorp/terraform-provider-aws/blob/v6.75.0/internal/service/s3/bucket_versioning.go).
- RAM principal and resource associations cover only associated members of active, standard shares. For example, a [pending account invitation](https://github.com/hashicorp/terraform-provider-aws/blob/v6.75.0/internal/service/ram/principal_association.go) can already have a state owner.
- Load balancer target attachments omit targets that are deregistering.
- Endpoint service allowed principals cover only services in the `Available` state.
- Transit gateway routes and propagations exclude prefix-list expansions and route table announcements. The [provider lookup](https://github.com/hashicorp/terraform-provider-aws/blob/v6.75.0/internal/service/ec2/find.go) does not apply these exclusions.

Some state instances still lack the evidence for a match. They remain unsupported, and unmatched items that they could mean are not reported as unowned:

- **Target attachment without a port** (except Lambda). The provider then uses the target group's default port, but the health observation does not say whether its port is the default or an override. Neither the attachment row nor its state records that default.
- **Target attachment with `quic_server_id`.** Inventory does not record the registered server ID.
- **Allowed principal with a permission type unknown to this version.** Inventory hashes the type and principal together. Snapshots that record the [permission ID](https://docs.aws.amazon.com/AWSEC2/latest/APIReference/API_AllowedPrincipal.html), which providers since 4.0 use as the state ID, still match. Older snapshots do not record it.
- **Instance or module key with other characters** than letters, digits, spaces and `_ . / : @ + -`, for example a comma. The report cannot print such an address. VPCs, subnets, security groups, IAM roles, DB instances, RDS clusters and cluster members with such a key still stop the review.
- **Queue URL on an unrecognized host** or outside the bound account and region, or an Auto Scaling policy without its group.

An object that cannot be resolved counts as unsupported and does not stop the review of other types. The review stops if two recorded fields resolve to **different** objects, such as a queue URL and the ARN of another queue, or if an ARN contradicts the binding.

A migration review marks every row that such an object could mean as `unsupported`. Fields that the object does record narrow those rows:

| State object | Rows it could mean |
|---|---|
| SQS queue | Queues with the account and name at the end of the URL path, in any region |
| EventBridge rule | Rules with the same name, on any bus |
| Auto Scaling policy or schedule | The same name, in the same group if it is recorded. A schedule ID that still has the import form `group/action` is read both ways. |
| Target attachment | Registrations of the same target in the same target group |
| Endpoint service allowed principal | Principals of the same service |
| ECS service or task definition | The same service name in any cluster, or any revision of the family |
| Route 53 record | The same zone, type and fully qualified name. An escaped or missing name covers all names of that zone and type. |
| RAM association, transit gateway route, association or propagation | The same resource share or route table |
| IAM policy attachment, EKS pod association | The same entity and policy, or the same association ID |

If those fields are missing, malformed or contradict each other, and for all other types, the object could mean every row of its type in the bound account and region. If they match no row, no row is marked, but the object still counts as unsupported and `ownership-conflicts` [cannot pass](assurance.md#fail-a-build). The same applies to an exact identity that was not observed if a complete scan cannot prove its absence, as listed above.

The mark adds to other findings and does not replace them. A row can therefore be both `managed` and `unsupported`: one state owns it, and another object may claim it too. Resolve that object before you treat the owner as the only one.

In a migration review, the same rules apply to state on the opposite side that is bound to the account and region of a row. Each row that it could mean is `unsupported`, whether or not it has an owner, and none is assigned to that state.

An allowed principal always has `unknown` ownership, even when a state owner matches: `allowed_principals` on the parent `aws_vpc_endpoint_service` can grant the same principal inline.

## Explicit review targets

No HCL is proposed by default. After verifying the destination configuration, its provider mapping, ownership and remote ID, attest the intended mapping with `--target NUMBER:ADDRESS=INVENTORY_ID` (repeatable):

```sh
terraformer adopt --inventory network.json --state app.tfstate \
  --bind 1:aws:123456789012:us-east-1 \
  --target '1:module.network.aws_vpc.main=vpc-12345678' \
  --target '1:module.network.aws_subnet.zone["blue"]=subnet-12345678'
```

Use only non-secret identifiers. No destination is inferred from tags, names, evidence or state order. Only complete, account-owned, explicitly targeted objects are eligible. Targets must be unused resource addresses in the selected state. For safety the command reserves the entire destination resource, not just one key. It accepts ASCII identifiers and literal integer or simple quoted keys, not expressions, interpolation or arbitrary escapes.

- An unmatched object can produce an `import` block for a VPC ID, subnet ID, security group ID, IAM role name, RDS cluster identifier, [EKS pod association](https://github.com/hashicorp/terraform-provider-aws/blob/v6.75.0/internal/service/eks/pod_identity_association.go) (`cluster,a-…`) or [customer KMS alias](https://github.com/hashicorp/terraform-provider-aws/blob/v6.75.0/internal/service/kms/alias.go) (`alias/…`). An `aws_db_instance` matches by immutable DB resource ID; the optional display name does not establish a current importer identifier, so no DB instance import is proposed.
- A customer-managed IAM policy can use its full ARN when the observed name and path match and the path is not reserved for service or platform management. A named, explicitly public Route 53 hosted zone can use its zone ID. Private zones and policies with incomplete identity evidence remain ineligible. Verify the policy document and zone configuration separately; these proposals identify the target, not configuration parity.
- One matching active owner can produce a `moved` block only in that same state, for the same resource type, with no taint, deposed object or sibling instance at the source. No cross-state moves are proposed.

EKS pod association, KMS alias, IAM policy, Route 53 zone and the regional targets below require a bound destination, explicit `caller-account` evidence and no conflicting controller evidence. The association's recorded cluster must agree with the ID. Add-on ownership, reserved `alias/aws/` names and missing or malformed target key IDs prevent proposals. Check that the alias has not been retargeted or recreated since discovery. A state instance with an unsupported identity of the same type also blocks proposals.

Secrets, internet gateways and EFS file systems support import and same-type moves with further checks:

| Target | Import key | Required evidence |
| --- | --- | --- |
| [`aws_secretsmanager_secret`](https://github.com/hashicorp/terraform-provider-aws/blob/v6.75.0/internal/service/secretsmanager/secret.go) | Secret ARN | The name agrees with the ARN. Service-managed secrets, regional replicas and secrets pending deletion are excluded. The proposal covers neither the value, the policy nor rotation. |
| [`aws_internet_gateway`](https://github.com/hashicorp/terraform-provider-aws/blob/v6.75.0/internal/service/ec2/vpc_internet_gateway.go) | `igw-…` | Exactly one attached VPC that the **same inventory** shows as account-owned in a complete `aws_vpc` collection. This excludes a default VPC's gateway, which EC2 does not label. Check for a separate `aws_internet_gateway_attachment`. |
| [`aws_efs_file_system`](https://github.com/hashicorp/terraform-provider-aws/blob/v6.75.0/internal/service/efs/file_system.go) | `fs-…` | EFS reports the caller as owner and the file system is available. Replicas are excluded. Mount targets, access points, file system policies, backup policies and replication are separate resources. |

A supplied ARN must name the same object, not only the same account and region.

### Objects that another tool manages

Importing an object that CloudFormation or a controller still reconciles gives it two owners. Where the discovery response already contains tags, inventory records **which kind of manager** they name, never the tags. No additional AWS calls or permissions are used.

| Type | Response with tags | Earlier exclusions | Now |
| --- | --- | --- | --- |
| `aws_vpc` | `DescribeVpcs` | Default VPC | Plus tags |
| `aws_subnet` | `DescribeSubnets` | Default subnet | Plus tags |
| `aws_security_group` | `DescribeSecurityGroups` | Default group | Plus tags |
| `aws_db_instance` (move only) | `DescribeDBInstances` | Cluster members, DocumentDB, Neptune | Plus tags |
| `aws_rds_cluster` | `DescribeDBClusters` | DocumentDB, Neptune | Plus tags |
| `aws_eks_pod_identity_association` | `DescribePodIdentityAssociation` | EKS add-on owner | Plus tags |
| `aws_secretsmanager_secret` | `ListSecrets` | New proposal | Tags **required**; also owning service and replicas |
| `aws_internet_gateway` | `DescribeInternetGateways` | New proposal | Tags **required**; also the VPC check |
| `aws_efs_file_system` | `DescribeFileSystems` | New proposal | Tags **required**; also SageMaker domains and replicas |
| `aws_iam_role` | None: [`ListRoles`](https://docs.aws.amazon.com/IAM/latest/APIReference/API_ListRoles.html) omits tags | Service-linked and reserved paths and names | Unchanged, always with a note |
| `aws_iam_policy` | None: [`ListPolicies`](https://docs.aws.amazon.com/IAM/latest/APIReference/API_ListPolicies.html) omits tags | AWS-managed policies, service and reserved paths | Unchanged, always with a note |
| `aws_kms_alias` | None: `ListAliases` has no tags | `alias/aws/` | Unchanged, always with a note |
| `aws_route53_zone` | None: `ListHostedZones` has no tags | Linked services, private zones | Unchanged, always with a note |

Recognized managers are CloudFormation, Service Catalog, EKS, ECS, Auto Scaling, load balancer and other Kubernetes controllers, ACK, Cluster API, Crossplane, Karpenter, External Secrets, SageMaker domains, and `managed-by` tags naming Pulumi, Helm or the CDK. A `managed-by` tag is compatible with a proposal only if its whole value names Terraform, OpenTofu, Terragrunt, HCP Terraform, Terraform Cloud or Terraform Enterprise. The object becomes `external` and **no block is proposed**, including for types that earlier releases proposed regardless of tags. If the manager no longer exists, remove its tags and scan again. Reserved `aws:` tags cannot be removed by hand; detach the resource from its stack first.

`note: manager_unverified` accompanies every other proposal for which discovery did not rule out a manager. The text output prints it before the block. Before using the block, check for a CloudFormation stack or controller that owns the object. The note appears when:

- the API does not report tags. These proposals existed before and have a stable identity and their own service exclusions, so they remain available. One extra call per role, policy, alias or zone would need new permissions for every scan;
- the response omitted the tag list, or the snapshot predates this check. Scan again. Secrets, gateways and file systems have no such exception and are withheld instead;
- a tag hints at a manager without identifying one, such as `managed-by=platform-team`, `kubernetes.io/cluster/…=owned` (which Terraform modules also set) or an unfamiliar `aws:` tag.

Inspected tags never establish the owner. Every proposal with recorded evidence also needs `caller-account`. Management without tags, for example by a script, cannot be detected. An omitted tag list on a secret is not treated as "no tags": the [Secrets Manager API reference](https://docs.aws.amazon.com/secretsmanager/latest/apireference/API_SecretListEntry.html) makes the field optional without defining its absence.

Two global types also support targeted import and same-type moves. For example, after verifying the account, partition and destination configuration, supply `--bind 1:aws:123456789012:global` and one of:

- `--target '1:aws_iam_policy.read=arn:aws:iam::123456789012:policy/team/ReadOnlyAccess'`. Use the exact customer policy ARN. Its path and name must agree with inventory. AWS-managed policies and `/service-role/`, `/aws-service-role/` and `/aws-reserved/` paths do not qualify. The [provider reads the default policy version](https://github.com/hashicorp/terraform-provider-aws/blob/v6.75.0/internal/service/iam/policy.go); review that document independently because inventory omits it. A policy target does not cover attachments or permissions boundaries.
- `--target '1:aws_route53_zone.public=Z0123456789EXAMPLE'`. Use the [zone ID](https://github.com/hashicorp/terraform-provider-aws/blob/v6.75.0/internal/service/route53/zone.go), not the domain or `/hostedzone/` path. Only named, explicitly public zones without a linked service qualify. Check the delegation separately. Private zones can have inline or separately managed VPC associations; record sets remain separate.

The reservation covers every module instance at the same configuration address, even a resource with zero instances or one mapped to another account or region. For example, `module.env[0].aws_vpc.main` also reserves `module.env.aws_vpc.main` and `module.env[1].aws_vpc.main`. Numeric keys are limited to 15 decimal digits.

An exact state match alone is not enough. Defaults, service-linked and Identity Center reserved roles, cluster-managed DB instances, DocumentDB and Neptune engines, and conflicting controller evidence preclude proposals. For IAM roles and RDS clusters, verify that the named object has not been replaced or renamed since discovery. No other catalog type gains import or move support just because its state ID is also a valid importer ID.

Other `withheld` reasons are `unverified_ownership_or_coverage`, `unproven_import_id`, `ambiguous_state_ownership`, `cross_state_move`, `tainted_source`, `different_resource_type`, and `source_has_siblings`. Invalid inputs or conflicting targets fail before any report is printed. An offline report cannot authenticate the files or verify live configuration. Review the corresponding configuration and a fresh plan before deciding whether to use a block.

### Why other valid import IDs are withheld

The [AWS 6.75.0 importers](https://github.com/hashicorp/terraform-provider-aws/tree/v6.75.0/internal/service) accept the following keys. That does not resolve these ownership and configuration gaps:

| Resource | Import key and remaining check |
| --- | --- |
| ECR repository and lifecycle policy | Both use the full repository name. `DescribeRepositories` does not say whether a creation template, replication or a pull-through cache rule created the repository, and inventory reads neither those rules nor repository tags. The policy observation includes a rule count, not the retention rules to review. |
| IAM instance profile | The profile name imports the current role binding. `ListInstanceProfiles` omits tags, so a path and role do not show whether EKS or a node controller such as Karpenter reconciles the profile. |
| NAT and egress-only gateways | Neither API returns the owner of a `nat-…` or `eigw-…`, so ownership stays unknown. Associated EIPs, network interfaces and subnets cannot supply it: a participant can create a NAT gateway in a shared subnet. |
| VPC endpoint and endpoint service | `vpce-…` identifies the endpoint. The requester-managed flag does not cover every service: GuardDuty [creates endpoints in the account](https://docs.aws.amazon.com/guardduty/latest/ug/using-iac-with-gdu-automated-agents-runtime-monitoring.html), and inventory records neither tags nor the service name to exclude them. Route table, subnet and security group associations can be managed separately. For `vpce-svc-…`, the provider also reads allowed principals, which can be managed separately. |
| DynamoDB table and legacy global table | Both import by name. A caller-owned table without replicas can still be created and used at run time by an application, such as a stream consumer's lease table; `DescribeTable` returns no creator and inventory does not read tags. Provisioned capacity can also belong to Application Auto Scaling. A regional observation does not establish ownership of the global replica set. |
| SQS queue | The importer needs the queue URL, not the inventory ARN. Queue attributes identify no creator, and inventory does not read tags that could reveal a service or controller. |
| S3 bucket | The name imports, and `ListBuckets` returns only caller-owned buckets. It does not identify buckets that CloudFormation, Elastic Beanstalk or other services created. |
| CloudWatch log group | The name imports. Names under `/aws/` have unknown ownership, but services and agents also create groups elsewhere, such as `API-Gateway-Execution-Logs_…`. A writer can recreate a deleted group under the same name. |
| Launch template | `lt-…` is immutable, and tags identify EKS, Karpenter and CloudFormation. Without such a tag ownership stays unknown: the API returns an actor, not an owner. |
| VPN and customer gateways | `vgw-…` and `cgw-…` import, and the responses include tags. Neither names an owner, so ownership stays unknown even if the tags name no manager. |
| Backup vault | The name imports and the ARN names the account, but `ListBackupVaults` omits tags, so a CloudFormation stack or controller cannot be excluded. A vault can be recreated under the same name. |
| MSK configuration | The ARN imports and names the account, but `ListConfigurations` omits tags, so a CloudFormation stack or controller cannot be excluded. |
| ECS capacity provider | The ARN imports and names the account. ECS returns tags only on request, and inventory does not request them, so ownership stays unknown. |
| Elastic IP | `eipalloc-…` imports. The API returns the owner of the attached interface, not of the allocation, and an omitted service-managed flag is not recorded as such. |
| KMS key | The key ID is immutable, and inventory excludes AWS-managed keys, replicas and pending deletion. `DescribeKey` does not return tags, so a key created by CloudFormation or a controller looks the same as any other customer-managed key. |
| DB and cluster parameter groups | Both import by name. The describe responses omit tags, so inventory cannot identify a CloudFormation or controller owner. Names can be reused after deletion. |
| DB subnet group | The name imports as an RDS, DocumentDB or Neptune resource, and the observation identifies neither the service nor, without tags, a controller. |
| Aurora cluster instance | The identifier imports but can be changed. Inventory does not identify readers that Application Auto Scaling adds and removes. |
| EKS cluster and node group | The cluster importer uses its name but [assumes bootstrap settings](https://github.com/hashicorp/terraform-provider-aws/blob/v6.75.0/internal/service/eks/cluster.go) that reads cannot fully recover. `cluster:group` identifies a node group, not who reconciles its desired capacity or launch template. |
| EKS add-on and identity provider config | `cluster:addon` and `cluster:config` identify children. Listing names does not establish ownership of add-on configuration, pod associations or OIDC settings. |
| EKS access entry and policy association | `cluster:principal-arn` and `cluster#principal-arn#policy-arn` do not distinguish automatic grants from deliberate access management. A principal and access scope do not prove ownership. |
| ELBv2 load balancer, target group, listener and rule | Each uses its ARN under either provider spelling. Controller tags can veto a proposal, but missing tags do not prove independent ownership. Listener and rule authentication can also require an unrecoverable client secret. |
| ELBv2 listener certificate and target attachment | `listener-arn_certificate-arn` does not prove separate ownership from the listener controller. A registration can belong to ECS, Auto Scaling or a controller, and its ownership stays unknown even when state matches. |
