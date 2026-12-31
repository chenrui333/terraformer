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
- The AWS provider [registers equivalent `aws_alb` and `aws_lb` resources](https://github.com/hashicorp/terraform-provider-aws/blob/main/internal/service/elbv2/service_package_gen.go). Load balancers, target groups, target attachments, listeners, listener rules and listener certificates match under either spelling. DocumentDB and Neptune subnet groups count as owners of the `aws_db_subnet_group` they share with RDS. Their parameter groups count as owners of the `aws_rds_cluster_parameter_group` or `aws_db_parameter_group` of the same name. `aws_kms_external_key`, `aws_kms_replica_key` and `aws_kms_replica_external_key` count as owners of the same `aws_kms_key` ID. The report keeps each original address. This does not authorize a move or import.
- An `aws_rds_cluster_instance` scan matches the cluster member's exact state ID. With an `aws_db_instance` scan, the same address also owns the DB instance identified by `dbi_resource_id`, not its mutable display name. It cannot be moved to `aws_db_instance`.
- The AWSCC provider and `aws_cloudcontrolapi_resource` can manage the same objects. The report does not compare their types. If the ID of such an object in a supplied state fits an inventory item, the item gets no block, and it is `unsupported` instead of `unmanaged`. An object of another type with the same name has the same effect.
- S3 bucket names are unique in a partition. If a supplied state is bound to another account or region but has a bucket of the same name, the binding or the state is wrong. The observed bucket gets no block and is `unsupported` instead of `unmanaged`.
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

- EC2 can hide the EBS snapshots of Fast Launch and other managed resources.
- SNS subscription lists omit the ARN while confirmation is pending. The [provider can already have the ARN](https://github.com/hashicorp/terraform-provider-aws/blob/v6.75.0/internal/service/sns/topic_subscription.go). The ARN identifies the topic account, not the subscriber. A foreign subscriber on a local topic remains external. A subscription to a foreign topic counts as out of scope only when the provider is bound to the subscriber, `owner_id` agrees and the topic is in the bound region and partition.
- EC2 lists an `instant` fleet only by ID, so scans miss these fleets. State that records the type `maintain` or `request` is still reported as `absent`.
- S3 notification, logging, CORS, Object Lock, acceleration, request payment, website, analytics, Intelligent-Tiering, inventory and metric scans and access point scans exclude directory buckets.
- Scans of Lambda aliases, function URLs, event invoke configurations and provisioned concurrency rely on a function count. AWS does not document its delay, and one function can replace another without changing it.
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

- An unmatched object can produce an `import` block for a VPC ID, subnet ID, security group ID, IAM role name or [EKS pod association](https://github.com/hashicorp/terraform-provider-aws/blob/v6.75.0/internal/service/eks/pod_identity_association.go) (`cluster,a-…`). An `aws_db_instance` matches by immutable DB resource ID; the optional display name does not establish a current importer identifier, so no DB instance import is proposed. No `aws_rds_cluster` import is proposed either. [The provider never reads](https://github.com/hashicorp/terraform-provider-aws/blob/v6.75.0/internal/service/rds/cluster.go) `manage_master_user_password`, `enable_global_write_forwarding` and `enable_local_write_forwarding`, so they are empty after an import. The first plan sets them and is always an update. For `false` the provider only records the value. For `true` it sends `ModifyDBCluster` with this setting to AWS. The importer also assumes `skip_final_snapshot = true`, so the plan changes this value to `false` if the configuration keeps the final snapshot.
- A customer-managed IAM policy can use its full ARN when the observed name and path match and the path is not reserved for service or platform management. A named, explicitly public Route 53 hosted zone can use its zone ID. Private zones and policies with incomplete identity evidence remain ineligible. Verify the policy document and zone configuration separately; these proposals identify the target, not configuration parity.
- One matching active owner can produce a `moved` block only in that same state, for the same resource type, with no taint, deposed object or sibling instance at the source. No cross-state moves are proposed.

EKS pod association, KMS alias, IAM policy, Route 53 zone and the regional targets below require a bound destination, explicit `caller-account` evidence and no conflicting controller evidence. The association's recorded cluster must agree with the ID. Add-on ownership, reserved `alias/aws/` names and missing or malformed target key IDs prevent proposals. Check that the alias has not been retargeted or recreated since discovery. A state instance with an unsupported identity of the same type also blocks proposals.

The types below support import and same-type moves only if a scan with [`--inspect-managers`](inventory.md#looking-for-other-managers) found no other manager in their tags or in a CloudFormation stack. Types marked "move only" have no import. Most of them need one more check:

| Target | Import key | Required evidence |
| --- | --- | --- |
| [`aws_secretsmanager_secret`](https://github.com/hashicorp/terraform-provider-aws/blob/v6.75.0/internal/service/secretsmanager/secret.go) | Secret ARN | The name agrees with the ARN. Service-managed secrets, replicas from another region or account and secrets pending deletion are excluded. The proposal covers neither the value, the policy nor rotation. |
| [`aws_internet_gateway`](https://github.com/hashicorp/terraform-provider-aws/blob/v6.75.0/internal/service/ec2/vpc_internet_gateway.go) | `igw-…` | Exactly one attached VPC that the **same inventory** shows as account-owned in a complete `aws_vpc` collection. This excludes a default VPC's gateway, which EC2 does not label. Check for a separate `aws_internet_gateway_attachment`. |
| [`aws_efs_file_system`](https://github.com/hashicorp/terraform-provider-aws/blob/v6.75.0/internal/service/efs/file_system.go) | `fs-…` | EFS reports the caller as owner and the file system is available. Replicas are excluded. Mount targets, access points, file system policies, backup policies and replication are separate resources. |

| [`aws_nat_gateway`](https://github.com/hashicorp/terraform-provider-aws/blob/v6.75.0/internal/service/ec2/vpc_nat_gateway.go), [`aws_egress_only_internet_gateway`](https://github.com/hashicorp/terraform-provider-aws/blob/v6.75.0/internal/service/ec2/vpc_egress_only_internet_gateway.go) | `nat-…`, `eigw-…` | EC2 does not name the owner. The **same inventory** must show the VPC as account-owned in a complete `aws_vpc` collection: [only the VPC owner can create these gateways](https://docs.aws.amazon.com/vpc/latest/userguide/vpc-share-limitations.html), also in a shared VPC. A NAT gateway must be available and zonal. The provider plans a change right after it imports a regional one. |
| [`aws_flow_log`](https://github.com/hashicorp/terraform-provider-aws/blob/v6.75.0/internal/service/ec2/vpc_flow_log.go) | `fl-…` | An active log of a whole VPC, with the same proof that the VPC is account-owned. Participants can create logs only for their own network interfaces. Logs of subnets, interfaces and transit gateways are not proposed. |
| [`aws_ec2_transit_gateway_route_table`](https://github.com/hashicorp/terraform-provider-aws/blob/v6.75.0/internal/service/ec2/transitgateway_route_table.go) | `tgw-rtb-…` | The **same inventory** must show the transit gateway as account-owned in a complete `aws_ec2_transit_gateway` collection. A default association or propagation table is excluded, because the gateway creates one. |
| [`aws_vpc_endpoint`](https://github.com/hashicorp/terraform-provider-aws/blob/v6.75.0/internal/service/ec2/vpc_endpoint.go) | `vpce-…` | The endpoint is available, is not requester-managed and serves a public AWS service. GuardDuty [creates its own endpoints](https://docs.aws.amazon.com/guardduty/latest/ug/using-iac-with-gdu-automated-agents-runtime-monitoring.html), so endpoints for that service are excluded. So are endpoints for private services, for which inventory records no name. |
| [`aws_vpc_endpoint_service`](https://github.com/hashicorp/terraform-provider-aws/blob/v6.75.0/internal/service/ec2/vpc_endpoint_service.go) | `vpce-svc-…` | The service is available. Check for separate `aws_vpc_endpoint_service_allowed_principal` resources. |
| [`aws_route_table`](https://github.com/hashicorp/terraform-provider-aws/blob/v6.75.0/internal/service/ec2/vpc_route_table.go), [`aws_network_acl`](https://github.com/hashicorp/terraform-provider-aws/blob/v6.75.0/internal/service/ec2/vpc_network_acl.go) | `rtb-…`, `acl-…` | Main route tables and default ACLs are excluded. State of `aws_default_route_table` and `aws_default_network_acl` counts as an owner. Check for separate `aws_route` and `aws_network_acl_rule` resources. |
| [`aws_vpc_dhcp_options`](https://github.com/hashicorp/terraform-provider-aws/blob/v6.75.0/internal/service/ec2/vpc_dhcp_options.go) | `dopt-…` | Recognizably custom settings. The association with a VPC is a separate resource. |
| [`aws_vpc_peering_connection`](https://github.com/hashicorp/terraform-provider-aws/blob/v6.75.0/internal/service/ec2/vpc_peering_connection.go), [`aws_ec2_transit_gateway_peering_attachment`](https://github.com/hashicorp/terraform-provider-aws/blob/v6.75.0/internal/service/ec2/transitgateway_peering_attachment.go) | `pcx-…`, `tgw-attach-…` | An active connection that this account requested from this region. The accepter's side has its own resource. |
| [`aws_ec2_transit_gateway`](https://github.com/hashicorp/terraform-provider-aws/blob/v6.75.0/internal/service/ec2/transitgateway_.go), [`aws_ec2_transit_gateway_vpc_attachment`](https://github.com/hashicorp/terraform-provider-aws/blob/v6.75.0/internal/service/ec2/transitgateway_vpc_attachment.go), [`aws_ec2_managed_prefix_list`](https://github.com/hashicorp/terraform-provider-aws/blob/v6.75.0/internal/service/ec2/vpc_managed_prefix_list.go) | `tgw-…`, `tgw-attach-…`, `pl-…` | EC2 names the caller as owner, and the object is available. Prefix lists of AWS and IPAM are excluded. |
| [`aws_networkfirewall_firewall`](https://github.com/hashicorp/terraform-provider-aws/blob/v6.75.0/internal/service/networkfirewall/firewall.go), [`aws_networkfirewall_firewall_policy`](https://github.com/hashicorp/terraform-provider-aws/blob/v6.75.0/internal/service/networkfirewall/firewall_policy.go) | Full ARN | Those that Firewall Manager creates are excluded by name and tag. |
| [`aws_lb`](https://github.com/hashicorp/terraform-provider-aws/blob/v6.75.0/internal/service/elbv2/load_balancer.go) | Full ARN | Active load balancers. Listeners, rules and target groups are separate resources. |
| [`aws_autoscaling_group`](https://github.com/hashicorp/terraform-provider-aws/blob/v6.75.0/internal/service/autoscaling/group.go) (move only) | None | An import would send an update to AWS, because the provider also sends settings that only state holds. Groups that EKS, ECS, Batch, CodeDeploy or an EC2 operator manage, and groups with Cluster Autoscaler tags, are excluded. Decide who changes the desired capacity before you apply a configuration. |
| [`aws_rds_cluster_instance`](https://github.com/hashicorp/terraform-provider-aws/blob/v6.75.0/internal/service/rds/cluster_instance.go) | Instance identifier | Available Aurora members. Readers that [Aurora Auto Scaling](https://docs.aws.amazon.com/AmazonRDS/latest/AuroraUserGuide/Aurora.Integrating.AutoScaling.html) adds are excluded. If a state has an Aurora or unknown instance as `aws_db_instance`, add that type to the scan: its resource ID shows whether it is this member, also after a rename. Verify that the instance has not been renamed since discovery. |
| [`aws_eks_node_group`](https://github.com/hashicorp/terraform-provider-aws/blob/v6.75.0/internal/service/eks/node_group.go) | `cluster:name` | Active node groups. An autoscaler can change the desired size. |
| [`aws_eks_fargate_profile`](https://github.com/hashicorp/terraform-provider-aws/blob/v6.75.0/internal/service/eks/fargate_profile.go) (move only) | None | Active profiles. The classic Crossplane provider and eksctl leave no tag on a profile, so no import is proposed. |
| [`aws_eks_cluster`](https://github.com/hashicorp/terraform-provider-aws/blob/v6.75.0/internal/service/eks/cluster.go) (move only) | None | The importer assumes that the cluster has the default add-ons. A wrong assumption replaces the cluster, so no import is proposed. |
| [`aws_api_gateway_rest_api`](https://github.com/hashicorp/terraform-provider-aws/blob/v6.75.0/internal/service/apigateway/rest_api.go), [`aws_apigatewayv2_api`](https://github.com/hashicorp/terraform-provider-aws/blob/v6.75.0/internal/service/apigatewayv2/api.go) | API ID | APIs that another service manages, and REST APIs that are not available, are excluded. Resources, routes, stages and a separate resource policy are not part of the API. |
| [`aws_efs_access_point`](https://github.com/hashicorp/terraform-provider-aws/blob/v6.75.0/internal/service/efs/access_point.go) | `fsap-…` | Available access points that the EFS CSI driver did not provision. |
| [`aws_s3_bucket`](https://github.com/hashicorp/terraform-provider-aws/blob/v6.75.0/internal/service/s3/bucket.go) † | Bucket name | Elastic Beanstalk [creates one bucket per region](https://docs.aws.amazon.com/elasticbeanstalk/latest/dg/AWSHowTo.S3.html). Names that start with `elasticbeanstalk-` are excluded. Bucket settings are separate resources. |
| [`aws_ecs_cluster`](https://github.com/hashicorp/terraform-provider-aws/blob/v6.75.0/internal/service/ecs/cluster.go) † | Cluster name | The `default` cluster, which ECS creates by itself, and clusters that AWS Batch runs are excluded by name. The cluster is active. The state ID is the ARN. |
| [`aws_ecs_capacity_provider`](https://github.com/hashicorp/terraform-provider-aws/blob/v6.75.0/internal/service/ecs/capacity_provider.go) † | Provider ARN | Active providers. ECS changes the desired capacity of the Auto Scaling group. |
| [`aws_backup_vault`](https://github.com/hashicorp/terraform-provider-aws/blob/v6.75.0/internal/service/backup/vault.go), [`aws_backup_plan`](https://github.com/hashicorp/terraform-provider-aws/blob/v6.75.0/internal/service/backup/plan.go) † | Vault name, plan ID | The default vault, vaults named `aws-…` or `aws/…` and the plan of EFS automatic backups are excluded. |
| [`aws_db_parameter_group`](https://github.com/hashicorp/terraform-provider-aws/blob/v6.75.0/internal/service/rds/parameter_group.go), [`aws_rds_cluster_parameter_group`](https://github.com/hashicorp/terraform-provider-aws/blob/v6.75.0/internal/service/rds/cluster_parameter_group.go) † | Group name | Default groups are excluded. |
| [`aws_cloudwatch_event_bus`](https://github.com/hashicorp/terraform-provider-aws/blob/v6.75.0/internal/service/events/bus.go), [`aws_cloudwatch_event_rule`](https://github.com/hashicorp/terraform-provider-aws/blob/v6.75.0/internal/service/events/rule.go) † | Bus name, `bus/rule` or `rule` | The default bus, partner buses and rules that a service manages are excluded. Targets are separate resources. |
| [`aws_scheduler_schedule_group`](https://github.com/hashicorp/terraform-provider-aws/blob/v6.75.0/internal/service/scheduler/schedule_group.go) † | Group name | Active groups other than `default`. |
| [`aws_eks_addon`](https://github.com/hashicorp/terraform-provider-aws/blob/v6.75.0/internal/service/eks/addon.go) † (move only) | None | Active add-ons. The classic Crossplane provider and eksctl leave no tag on an add-on, so no import is proposed. The scan reads the owner from the ARN. `aws-guardduty-agent` is excluded, because GuardDuty [can install and update it by itself](https://docs.aws.amazon.com/guardduty/latest/ug/using-iac-with-gdu-automated-agents-runtime-monitoring.html). |
| [`aws_eks_identity_provider_config`](https://github.com/hashicorp/terraform-provider-aws/blob/v6.75.0/internal/service/eks/identity_provider_config.go) † (move only) | None | Active OIDC configurations. No import is proposed, for the same reason as for add-ons. The scan reads the owner from the ARN. |
| [`aws_lambda_event_source_mapping`](https://github.com/hashicorp/terraform-provider-aws/blob/v6.75.0/internal/service/lambda/event_source_mapping.go) † | Mapping UUID | Enabled and disabled mappings. The function is a separate resource. |
| [`aws_route53_resolver_firewall_domain_list`](https://github.com/hashicorp/terraform-provider-aws/blob/v6.75.0/internal/service/route53resolver/firewall_domain_list.go), [`aws_route53_resolver_firewall_rule_group`](https://github.com/hashicorp/terraform-provider-aws/blob/v6.75.0/internal/service/route53resolver/firewall_rule_group.go), [`aws_route53_resolver_query_log_config`](https://github.com/hashicorp/terraform-provider-aws/blob/v6.75.0/internal/service/route53resolver/query_log_config.go) † | `rslvr-fdl-…`, `rslvr-frg-…`, `rqlc-…` | Complete objects of this account. Lists that AWS maintains and objects shared by another account are excluded. Rules and associations are separate resources. |
| [`aws_db_proxy`](https://github.com/hashicorp/terraform-provider-aws/blob/v6.75.0/internal/service/rds/proxy.go), [`aws_db_proxy_endpoint`](https://github.com/hashicorp/terraform-provider-aws/blob/v6.75.0/internal/service/rds/proxy_endpoint.go) † | Proxy name, `proxy/endpoint` | Available proxies and endpoints. The default endpoint is part of the proxy and is excluded. Target groups and targets are separate resources. |
| [`aws_dms_replication_subnet_group`](https://github.com/hashicorp/terraform-provider-aws/blob/v6.75.0/internal/service/dms/replication_subnet_group.go) † | Group name | The scan proves the owner with the ARN of the group. The status of the group is `Complete`. Read-only groups, the name `default` and names that start with `default-`, as DMS gives to its own groups, are excluded. |
| [`aws_sfn_state_machine`](https://github.com/hashicorp/terraform-provider-aws/blob/v6.75.0/internal/service/sfn/state_machine.go) † | Full ARN | Active state machines. Versions and aliases are separate resources. |
| [`aws_docdb_cluster`](https://github.com/hashicorp/terraform-provider-aws/blob/v6.75.0/internal/service/docdb/cluster.go), [`aws_neptune_cluster`](https://github.com/hashicorp/terraform-provider-aws/blob/v6.75.0/internal/service/neptune/cluster.go), [`aws_redshift_cluster`](https://github.com/hashicorp/terraform-provider-aws/blob/v6.75.0/internal/service/redshift/cluster.go) (move only) | None | Available clusters. An importer cannot recover the password or the settings of the final snapshot. |
| [`aws_docdb_cluster_instance`](https://github.com/hashicorp/terraform-provider-aws/blob/v6.75.0/internal/service/docdb/cluster_instance.go), [`aws_neptune_cluster_instance`](https://github.com/hashicorp/terraform-provider-aws/blob/v6.75.0/internal/service/neptune/cluster_instance.go) (move only) | None | Available instances. An RDS resource in a state can already manage the same instance, so no import is proposed. Readers that Neptune Auto Scaling adds are excluded. |

† The list response has no tags. The scan reads them for each object.

A supplied ARN must name the same object, not only the same account and region. RDS proxies and proxy endpoints are the exception. They match by name, because AWS generates the last part of their ARN and inventory does not record it. An ARN in the state is checked only for its account, region and kind of object, so compare the whole ARN yourself. Every import and move in this section, except for a secret, is also [planned without changes](../tests/providers/functional.py) by Terraform and OpenTofu with the pinned provider and a simulated AWS API.

There is one exception: the first plan after an `aws_secretsmanager_secret` import is an update of `recovery_window_in_days` and `force_overwrite_replica_secret`. AWS does not store these two settings. To apply them, the provider [only reads the secret again](https://github.com/hashicorp/terraform-provider-aws/blob/v6.75.0/internal/service/secretsmanager/secret.go) and records them in the state. The tests check that the plan contains no other change. They do not apply it.

### Objects that another tool manages

Importing an object that CloudFormation or a controller still reconciles gives it two owners. Where the discovery response already contains tags, inventory records **which kind of manager** they name, never the tags. A plain scan uses no additional AWS calls or permissions for this.

A missing tag alone is not evidence. CloudFormation [did not tag secrets](https://github.com/aws-cloudformation/cloudformation-coverage-roadmap/issues/194) before 2021 or [load balancers](https://github.com/aws-cloudformation/cloudformation-coverage-roadmap/issues/1434) before 2026, for example, and an older stack can still own such an object. So the types with "Tags and stacks **required**" also need the complete list of stack resources in the region, from a scan with [`--inspect-managers`](inventory.md#looking-for-other-managers). [A table below](#why-other-types-are-withheld) shows which managers tag each type today. For example, ACK does not tag its load balancer target groups, so those are not proposed.

A snapshot without this scan, also one from an earlier release, gives no suggestion for these types. Terraformer 0.22 still proposed `aws_secretsmanager_secret`, `aws_internet_gateway` and `aws_efs_file_system` by their tags alone.

| Type | Response with tags | Earlier exclusions | Now |
| --- | --- | --- | --- |
| `aws_vpc` | `DescribeVpcs` | Default VPC | Plus tags |
| `aws_subnet` | `DescribeSubnets` | Default subnet | Plus tags |
| `aws_security_group` | `DescribeSecurityGroups` | Default group, and groups named `k8s-elb-…` or `ElasticMapReduce-…`, which the Kubernetes cloud provider and EMR edit | Plus tags |
| `aws_db_instance` (move only) | `DescribeDBInstances` | Cluster members, DocumentDB, Neptune | Plus tags |
| `aws_rds_cluster` | `DescribeDBClusters` | DocumentDB, Neptune | Plus tags |
| `aws_eks_pod_identity_association` | `DescribePodIdentityAssociation` | EKS add-on owner | Plus tags |
| `aws_secretsmanager_secret` | `ListSecrets`, `DescribeSecret` | Owning service and replicas | Tags and stacks **required** |
| `aws_internet_gateway`, `aws_nat_gateway`, `aws_egress_only_internet_gateway`, `aws_flow_log`, `aws_vpc_endpoint`, `aws_vpc_endpoint_service`, `aws_route_table`, `aws_network_acl`, `aws_vpc_dhcp_options`, `aws_vpc_peering_connection`, `aws_ec2_managed_prefix_list`, `aws_ec2_transit_gateway` and its route tables and attachments | The EC2 `Describe` call that lists the type | See the previous table | Tags and stacks **required** |
| `aws_efs_file_system`, `aws_efs_access_point` | `DescribeFileSystems`, `DescribeAccessPoints` | Replicas | Tags and stacks **required** |
| `aws_docdb_cluster`, `aws_docdb_cluster_instance`, `aws_neptune_cluster`, `aws_neptune_cluster_instance`, `aws_redshift_cluster` (all move only) | The call that lists the type | See the previous table | Tags and stacks **required** |
| `aws_lb`, `aws_autoscaling_group`, `aws_rds_cluster_instance`, `aws_api_gateway_rest_api`, `aws_apigatewayv2_api` | `DescribeTags`, or the call that lists the type | See the previous table | Tags and stacks **required** |
| `aws_eks_cluster` (move only), `aws_eks_node_group`, `aws_eks_fargate_profile` (move only), `aws_networkfirewall_firewall`, `aws_networkfirewall_firewall_policy` | The `Describe` call for each object | See the previous table | Tags and stacks **required** |
| Types marked † in the previous table | None: the scan reads them for each object | See the previous table | Tags and stacks **required** |
| `aws_iam_role` | None: [`ListRoles`](https://docs.aws.amazon.com/IAM/latest/APIReference/API_ListRoles.html) omits tags | Service-linked and reserved paths and names, and `stacksets-exec-…` | Unchanged, always with a note |
| `aws_iam_policy` | None: [`ListPolicies`](https://docs.aws.amazon.com/IAM/latest/APIReference/API_ListPolicies.html) omits tags | AWS-managed policies, service and reserved paths | Unchanged, always with a note |
| `aws_kms_alias` (move only) | None: `ListAliases` has no tags | `alias/aws/` | Moves only, always with a note |
| `aws_route53_zone` | None: `ListHostedZones` has no tags | Linked services, private zones | Unchanged, always with a note |

Recognized managers are CloudFormation, Service Catalog, EKS, ECS, Auto Scaling, load balancer and other Kubernetes controllers, ACK, Cluster API, the Upbound provider of Crossplane, Karpenter, the EFS CSI driver, External Secrets, SageMaker domains, AWS Batch, Firewall Manager, GuardDuty, Data Lifecycle Manager, Network Firewall endpoints, and `managed-by` tags naming Pulumi, Helm or the CDK. A `managed-by` tag is compatible with a proposal only if its whole value names Terraform, OpenTofu, Terragrunt, HCP Terraform, Terraform Cloud or Terraform Enterprise. The object becomes `external` and **no block is proposed**, including for types that earlier releases proposed regardless of tags. If the manager no longer exists, remove its tags and scan again. Reserved `aws:` tags cannot be removed by hand; detach the resource from its stack first.

Some common tools leave no sign, so a scan cannot find them:

- **Crossplane:** the [Upbound provider](https://github.com/crossplane-contrib/provider-upjet-aws/blob/v2.11.0/config/overrides.go) tags objects whose Terraform type has a `tags` map, unless it runs with `--skip-default-tags`. An Auto Scaling group has none. The classic [`provider-aws`](https://github.com/crossplane-contrib/provider-aws/tree/v0.60.0) adds no tag of its own to the types proposed here.
- **ACK** tags all types proposed here that it manages, except KMS aliases. An operator can replace these default tags with `resourceTags`. If yours does, check the controllers yourself.
- **eksctl** creates clusters and node groups with a stack, but add-ons, identity providers, [Fargate profiles](https://github.com/eksctl-io/eksctl/blob/main/pkg/fargate/create.go) and [pod identity associations](https://github.com/eksctl-io/eksctl/blob/main/pkg/actions/podidentityassociation/tasks.go) without a stack or a tag of its own.
- **KMS aliases** have no tags, so no controller can mark one.

[A table below](#why-other-types-are-withheld) lists the types that such a tool can manage. **Every import of these types carries the note `manager_unverified`**, also after `--inspect-managers`, and a comment in the `import` block repeats it. Ask the owners of your Kubernetes clusters before you use the block. This reason does not apply to a move, which stays in the state that already owns the object.

The rule for new types: if the classic Crossplane provider is the only common tool without a sign, the import is proposed with the note. If a second common tool leaves no sign either, the import is withheld. So `aws_eks_addon`, `aws_eks_identity_provider_config`, `aws_eks_fargate_profile` and `aws_kms_alias` have moves only. For KMS aliases the tools are the classic Crossplane provider and [ACK](https://github.com/aws-controllers-k8s/kms-controller/blob/main/pkg/resource/alias/sdk.go). Terraformer 0.23 still proposed imports of Fargate profiles and KMS aliases.

`note: manager_unverified` accompanies every other proposal for which discovery did not rule out a manager, which needs `--inspect-managers`. The text output prints it before the block. Before using the block, check for a CloudFormation stack or controller that owns the object. The note appears when:

- the API does not report tags. These proposals existed before and have a stable identity and their own service exclusions, so they remain available. One extra call per role, policy, alias or zone would need new permissions for every scan;
- the scan did not read the CloudFormation stacks. Scan again with `--inspect-managers`;
- the response omitted the tag list or contained a tag without a key or the same key twice, or the snapshot predates this check. Scan again. Types marked **required** have no such exception and are withheld instead;
- a tag hints at a manager without identifying one, such as `managed-by=platform-team`, `kubernetes.io/cluster/…=owned` (which Terraform modules also set) or an unfamiliar `aws:` tag;
- the proposal is an import of a type that a common tool can manage without a sign.

Inspected tags never establish the owner. Every proposal with recorded evidence also needs `caller-account`. Management without tags, for example by a script, cannot be detected. An omitted tag list on a secret is not treated as "no tags": the [Secrets Manager API reference](https://docs.aws.amazon.com/secretsmanager/latest/apireference/API_SecretListEntry.html) makes the field optional without defining its absence.

Two global types also support targeted import and same-type moves. For example, after verifying the account, partition and destination configuration, supply `--bind 1:aws:123456789012:global` and one of:

- `--target '1:aws_iam_policy.read=arn:aws:iam::123456789012:policy/team/ReadOnlyAccess'`. Use the exact customer policy ARN. Its path and name must agree with inventory. AWS-managed policies and `/service-role/`, `/aws-service-role/` and `/aws-reserved/` paths do not qualify. The [provider reads the default policy version](https://github.com/hashicorp/terraform-provider-aws/blob/v6.75.0/internal/service/iam/policy.go); review that document independently because inventory omits it. A policy target does not cover attachments or permissions boundaries.
- `--target '1:aws_route53_zone.public=Z0123456789EXAMPLE'`. Use the [zone ID](https://github.com/hashicorp/terraform-provider-aws/blob/v6.75.0/internal/service/route53/zone.go), not the domain or `/hostedzone/` path. Only named, explicitly public zones without a linked service qualify. Check the delegation separately. Private zones can have inline or separately managed VPC associations; record sets remain separate.

The reservation covers every module instance at the same configuration address, even a resource with zero instances or one mapped to another account or region. For example, `module.env[0].aws_vpc.main` also reserves `module.env.aws_vpc.main` and `module.env[1].aws_vpc.main`. Numeric keys are limited to 15 decimal digits.

An exact state match alone is not enough. Defaults, service-linked and Identity Center reserved roles, cluster-managed DB instances and conflicting controller evidence preclude proposals. DocumentDB and Neptune databases get moves of their own types only, never of `aws_db_instance` or `aws_rds_cluster`. All these types name the same databases, so a move is withheld if any state holds the database under another type. For IAM roles and RDS clusters, verify that the named object has not been replaced or renamed since discovery. No other catalog type gains import or move support just because its state ID is also a valid importer ID.

Other `withheld` reasons are `unverified_ownership_or_coverage`, `unproven_import_id`, `ambiguous_state_ownership`, `cross_state_move`, `tainted_source`, `different_resource_type`, and `source_has_siblings`. Invalid inputs or conflicting targets fail before any report is printed. An offline report cannot authenticate the files or verify live configuration. Review the corresponding configuration and a fresh plan before deciding whether to use a block. `ambiguous_state_ownership` also applies to an object with a proved owner, if another state object could be the same one.

RDS, DocumentDB and Neptune types can name the same database, cluster or parameter group. If any state holds the object under another of these types, neither an import nor a move is proposed.

### Why other types are withheld

Each inventory type without a proposal has at least one of these reasons. The list is also available as [JSON](../internal/adoption/withheld.json), and a test compares it with the code.

<!-- withheld proposals: generated from internal/adoption/withheld.json -->

| Reason | Meaning | Imports | Moves |
| --- | --- | ---: | ---: |
| `composite_ownership` | Another resource type, or a block of the parent resource, can manage the same configuration. | 36 | 34 |
| `configuration` | The importer cannot recover a setting, or the scan cannot tell a chosen setting from a default. | 22 | 0 |
| `external_controller` | Another tool or an AWS service can manage the object without a sign of it: the scan reads no tags, a known manager does not tag this type, or a service changes it without a tag. | 123 | 119 |
| `identity` | The scan does not record the owner account, or its key is not the import ID. | 34 | 17 |
| `missing_fixture` | No fixture plans this type without changes with the pinned provider. | 1 | 0 |
| `no_importer` | The pinned provider cannot import this type. | 1 | 0 |
| `partial_discovery` | A complete scan can miss objects of this type, or the scan is never complete. | 32 | 3 |
| `sensitive_field` | The configuration can need a secret that AWS does not return. | 7 | 0 |
| `unreviewed` | The type itself plans without changes. No fixture plans its proposed blocks yet, and nobody has checked which managers tag it. | 2 | 2 |

| Type | Import | Move |
| --- | --- | --- |
| `aws_acm_certificate` | `external_controller`, `sensitive_field` | `external_controller` |
| `aws_appautoscaling_policy` | `external_controller` | `external_controller` |
| `aws_appautoscaling_target` | `external_controller` | `external_controller` |
| `aws_autoscaling_group` | `configuration` | proposed |
| `aws_autoscaling_policy` | `external_controller`, `identity` | `external_controller` |
| `aws_autoscaling_schedule` | `external_controller`, `identity` | `external_controller` |
| `aws_backup_selection` | `external_controller`, `identity` | `external_controller` |
| `aws_backup_vault_lock_configuration` | `configuration`, `external_controller` | `external_controller` |
| `aws_backup_vault_notifications` | `external_controller` | `external_controller` |
| `aws_backup_vault_policy` | `external_controller` | `external_controller` |
| `aws_cloudfront_cache_policy` | `external_controller` | `external_controller` |
| `aws_cloudfront_distribution` | `external_controller` | `external_controller` |
| `aws_cloudfront_function` | `configuration`, `external_controller` | `external_controller` |
| `aws_cloudfront_key_group` | `external_controller`, `identity` | `external_controller`, `identity` |
| `aws_cloudfront_key_value_store` | `external_controller`, `identity` | `external_controller` |
| `aws_cloudfront_monitoring_subscription` | `external_controller` | `external_controller` |
| `aws_cloudfront_origin_access_control` | `external_controller`, `identity` | `external_controller`, `identity` |
| `aws_cloudfront_origin_request_policy` | `external_controller` | `external_controller` |
| `aws_cloudfront_public_key` | `external_controller`, `identity` | `external_controller`, `identity` |
| `aws_cloudfront_realtime_log_config` | `external_controller` | `external_controller` |
| `aws_cloudfront_response_headers_policy` | `external_controller` | `external_controller` |
| `aws_cloudtrail` | `external_controller` | `external_controller` |
| `aws_cloudwatch_composite_alarm` | `external_controller` | `external_controller` |
| `aws_cloudwatch_event_archive` | `external_controller` | `external_controller` |
| `aws_cloudwatch_log_group` | `external_controller` | `external_controller` |
| `aws_cloudwatch_metric_alarm` | `external_controller` | `external_controller` |
| `aws_customer_gateway` | `identity` | `identity` |
| `aws_db_cluster_snapshot` | `external_controller` | `external_controller` |
| `aws_db_event_subscription` | `external_controller` | `external_controller` |
| `aws_db_instance` | `identity` | proposed |
| `aws_db_instance_role_association` | `external_controller` | `external_controller` |
| `aws_db_option_group` | `external_controller`, `sensitive_field` | `external_controller` |
| `aws_db_proxy_default_target_group` | `configuration`, `external_controller` | `external_controller` |
| `aws_db_proxy_target` | `external_controller` | `external_controller` |
| `aws_db_snapshot` | `external_controller` | `external_controller` |
| `aws_db_subnet_group` | `composite_ownership`, `external_controller` | `composite_ownership`, `external_controller` |
| `aws_dms_event_subscription` | `external_controller` | `external_controller` |
| `aws_dms_replication_config` | `external_controller` | `external_controller` |
| `aws_dms_replication_instance` | `external_controller` | `external_controller` |
| `aws_docdb_cluster` | `configuration` | proposed |
| `aws_docdb_cluster_instance` | `composite_ownership` | proposed |
| `aws_dynamodb_global_table` | `composite_ownership`, `identity` | `composite_ownership`, `identity` |
| `aws_dynamodb_table` | `composite_ownership`, `external_controller` | `composite_ownership`, `external_controller` |
| `aws_ebs_snapshot` | `composite_ownership`, `partial_discovery` | `composite_ownership` |
| `aws_ebs_volume` | `composite_ownership` | `composite_ownership` |
| `aws_ec2_fleet` | `external_controller`, `identity`, `partial_discovery` | `external_controller`, `identity` |
| `aws_ec2_transit_gateway_policy_table` | `identity` | `identity` |
| `aws_ec2_transit_gateway_policy_table_association` | `external_controller`, `identity` | `external_controller`, `identity` |
| `aws_ec2_transit_gateway_prefix_list_reference` | `external_controller`, `identity` | `external_controller`, `identity` |
| `aws_ec2_transit_gateway_route` | `composite_ownership`, `identity`, `partial_discovery` | `composite_ownership`, `identity` |
| `aws_ec2_transit_gateway_route_table_association` | `composite_ownership`, `identity` | `composite_ownership`, `identity` |
| `aws_ec2_transit_gateway_route_table_propagation` | `composite_ownership`, `identity`, `partial_discovery` | `composite_ownership`, `identity` |
| `aws_ecr_lifecycle_policy` | `external_controller` | `external_controller` |
| `aws_ecr_replication_configuration` | `external_controller` | `external_controller` |
| `aws_ecr_repository` | `external_controller` | `external_controller` |
| `aws_ecs_cluster_capacity_providers` | `composite_ownership` | `composite_ownership` |
| `aws_ecs_service` | `external_controller`, `identity` | `external_controller` |
| `aws_ecs_task_definition` | `external_controller` | `external_controller` |
| `aws_efs_mount_target` | `external_controller` | `external_controller` |
| `aws_efs_replication_configuration` | `external_controller` | `external_controller` |
| `aws_eip` | `external_controller` | `external_controller` |
| `aws_eks_access_entry` | `external_controller` | `external_controller` |
| `aws_eks_access_policy_association` | `external_controller` | `external_controller` |
| `aws_eks_addon` | `external_controller` | proposed |
| `aws_eks_cluster` | `configuration` | proposed |
| `aws_eks_fargate_profile` | `external_controller` | proposed |
| `aws_eks_identity_provider_config` | `external_controller` | proposed |
| `aws_elasticache_cluster` | `composite_ownership`, `external_controller` | `composite_ownership`, `external_controller` |
| `aws_elasticache_global_replication_group` | `external_controller` | `external_controller` |
| `aws_elasticache_parameter_group` | `external_controller` | `external_controller` |
| `aws_elasticache_replication_group` | `external_controller` | `external_controller` |
| `aws_elasticache_serverless_cache` | `external_controller` | `external_controller` |
| `aws_elasticache_subnet_group` | `external_controller` | `external_controller` |
| `aws_elasticache_user` | `external_controller`, `sensitive_field` | `external_controller` |
| `aws_elasticache_user_group` | `composite_ownership`, `external_controller` | `composite_ownership`, `external_controller` |
| `aws_elb` | `external_controller` | `external_controller` |
| `aws_iam_account_password_policy` | `unreviewed` | `unreviewed` |
| `aws_iam_group` | `external_controller` | `external_controller` |
| `aws_iam_group_policy` | `composite_ownership` | `composite_ownership` |
| `aws_iam_group_policy_attachment` | `composite_ownership` | `composite_ownership` |
| `aws_iam_instance_profile` | `external_controller` | `external_controller` |
| `aws_iam_openid_connect_provider` | `external_controller` | `external_controller` |
| `aws_iam_role_policy` | `composite_ownership` | `composite_ownership` |
| `aws_iam_role_policy_attachment` | `composite_ownership` | `composite_ownership` |
| `aws_iam_saml_provider` | `external_controller` | `external_controller` |
| `aws_iam_user` | `external_controller` | `external_controller` |
| `aws_iam_user_policy` | `composite_ownership` | `composite_ownership` |
| `aws_iam_user_policy_attachment` | `composite_ownership` | `composite_ownership` |
| `aws_instance` | `unreviewed` | `unreviewed` |
| `aws_kinesis_stream` | `external_controller` | `external_controller` |
| `aws_kms_alias` | `external_controller` | proposed |
| `aws_kms_key` | `external_controller` | `external_controller` |
| `aws_lambda_alias` | `external_controller`, `identity`, `partial_discovery` | `external_controller` |
| `aws_lambda_function` | `configuration`, `external_controller`, `partial_discovery` | `external_controller`, `partial_discovery` |
| `aws_lambda_function_event_invoke_config` | `external_controller`, `identity`, `partial_discovery` | `external_controller` |
| `aws_lambda_function_url` | `external_controller`, `partial_discovery` | `external_controller` |
| `aws_lambda_provisioned_concurrency_config` | `external_controller`, `partial_discovery` | `external_controller` |
| `aws_launch_configuration` | `external_controller` | `external_controller` |
| `aws_launch_template` | `identity` | `identity` |
| `aws_lb_listener` | `external_controller`, `sensitive_field` | `external_controller` |
| `aws_lb_listener_certificate` | `external_controller` | `external_controller` |
| `aws_lb_listener_rule` | `external_controller`, `sensitive_field` | `external_controller` |
| `aws_lb_target_group` | `external_controller` | `external_controller` |
| `aws_lb_target_group_attachment` | `composite_ownership`, `external_controller`, `partial_discovery` | `composite_ownership`, `external_controller` |
| `aws_msk_cluster` | `external_controller`, `partial_discovery` | `external_controller`, `partial_discovery` |
| `aws_msk_configuration` | `external_controller` | `external_controller` |
| `aws_msk_serverless_cluster` | `external_controller`, `partial_discovery` | `external_controller`, `partial_discovery` |
| `aws_neptune_cluster` | `configuration` | proposed |
| `aws_neptune_cluster_instance` | `composite_ownership` | proposed |
| `aws_network_interface` | `composite_ownership` | `composite_ownership` |
| `aws_networkfirewall_rule_group` | `external_controller` | `external_controller` |
| `aws_opensearch_domain` | `external_controller`, `identity`, `sensitive_field` | `external_controller` |
| `aws_opensearch_outbound_connection` | `external_controller` | `external_controller` |
| `aws_placement_group` | `external_controller` | `external_controller` |
| `aws_ram_principal_association` | `external_controller`, `identity`, `partial_discovery` | `external_controller` |
| `aws_ram_resource_association` | `external_controller`, `identity`, `partial_discovery` | `external_controller` |
| `aws_ram_resource_share` | `external_controller` | `external_controller` |
| `aws_rds_cluster` | `configuration` | proposed |
| `aws_rds_cluster_endpoint` | `external_controller` | `external_controller` |
| `aws_rds_cluster_role_association` | `composite_ownership` | `composite_ownership` |
| `aws_rds_global_cluster` | `external_controller` | `external_controller` |
| `aws_redshift_cluster` | `configuration` | proposed |
| `aws_route53_delegation_set` | `external_controller` | `external_controller` |
| `aws_route53_health_check` | `external_controller` | `external_controller` |
| `aws_route53_query_log` | `external_controller` | `external_controller` |
| `aws_route53_record` | `external_controller`, `identity` | `external_controller` |
| `aws_route53_resolver_config` | `configuration`, `external_controller` | `external_controller` |
| `aws_route53_resolver_dnssec_config` | `external_controller` | `external_controller` |
| `aws_route53_resolver_endpoint` | `external_controller` | `external_controller` |
| `aws_route53_resolver_firewall_config` | `configuration`, `external_controller` | `external_controller` |
| `aws_route53_resolver_firewall_rule` | `external_controller` | `external_controller` |
| `aws_route53_resolver_firewall_rule_group_association` | `external_controller` | `external_controller` |
| `aws_route53_resolver_query_log_config_association` | `external_controller` | `external_controller` |
| `aws_route53_resolver_rule` | `external_controller` | `external_controller` |
| `aws_route53_resolver_rule_association` | `external_controller` | `external_controller` |
| `aws_route_table_association` | `external_controller`, `identity` | `external_controller` |
| `aws_s3_access_point` | `external_controller`, `partial_discovery` | `external_controller` |
| `aws_s3_bucket_accelerate_configuration` | `composite_ownership`, `partial_discovery` | `composite_ownership` |
| `aws_s3_bucket_analytics_configuration` | `external_controller`, `partial_discovery` | `external_controller` |
| `aws_s3_bucket_cors_configuration` | `composite_ownership`, `configuration`, `partial_discovery` | `composite_ownership` |
| `aws_s3_bucket_intelligent_tiering_configuration` | `external_controller`, `partial_discovery` | `external_controller` |
| `aws_s3_bucket_inventory` | `external_controller`, `partial_discovery` | `external_controller` |
| `aws_s3_bucket_lifecycle_configuration` | `composite_ownership`, `configuration`, `partial_discovery` | `composite_ownership` |
| `aws_s3_bucket_logging` | `composite_ownership`, `configuration`, `partial_discovery` | `composite_ownership` |
| `aws_s3_bucket_metric` | `external_controller`, `partial_discovery` | `external_controller` |
| `aws_s3_bucket_notification` | `external_controller`, `partial_discovery` | `external_controller` |
| `aws_s3_bucket_object_lock_configuration` | `composite_ownership`, `configuration`, `partial_discovery` | `composite_ownership` |
| `aws_s3_bucket_ownership_controls` | `configuration`, `external_controller` | `external_controller` |
| `aws_s3_bucket_policy` | `composite_ownership`, `configuration`, `partial_discovery` | `composite_ownership` |
| `aws_s3_bucket_public_access_block` | `configuration`, `external_controller` | `external_controller` |
| `aws_s3_bucket_replication_configuration` | `composite_ownership` | `composite_ownership` |
| `aws_s3_bucket_request_payment_configuration` | `composite_ownership`, `configuration`, `partial_discovery` | `composite_ownership` |
| `aws_s3_bucket_server_side_encryption_configuration` | `composite_ownership`, `configuration`, `partial_discovery` | `composite_ownership` |
| `aws_s3_bucket_versioning` | `composite_ownership`, `configuration`, `partial_discovery` | `composite_ownership` |
| `aws_s3_bucket_website_configuration` | `composite_ownership`, `partial_discovery` | `composite_ownership` |
| `aws_scheduler_schedule` | `external_controller` | `external_controller` |
| `aws_sns_topic` | `external_controller` | `external_controller` |
| `aws_sns_topic_subscription` | `external_controller`, `partial_discovery` | `external_controller` |
| `aws_sqs_queue` | `external_controller`, `identity` | `external_controller` |
| `aws_ssm_parameter` | `external_controller`, `sensitive_field` | `external_controller` |
| `aws_vpc_dhcp_options_association` | `external_controller`, `identity` | `external_controller` |
| `aws_vpc_endpoint_connection_notification` | `identity` | `identity` |
| `aws_vpc_endpoint_service_allowed_principal` | `composite_ownership`, `missing_fixture`, `no_importer`, `partial_discovery` | `composite_ownership` |
| `aws_vpc_security_group_egress_rule` | `composite_ownership`, `identity` | `composite_ownership`, `identity` |
| `aws_vpc_security_group_ingress_rule` | `composite_ownership`, `identity` | `composite_ownership`, `identity` |
| `aws_vpn_gateway` | `identity` | `identity` |
| `aws_wafv2_ip_set` | `external_controller`, `identity` | `external_controller` |
| `aws_wafv2_web_acl` | `external_controller`, `identity` | `external_controller` |

| Type vetted by tags | CloudFormation type with system tags | ACK resource with default tags |
| --- | --- | --- |
| `aws_api_gateway_rest_api` | `AWS::ApiGateway::RestApi` | `apigateway/rest_api` |
| `aws_apigatewayv2_api` | `AWS::ApiGatewayV2::Api` | `apigatewayv2/api` |
| `aws_autoscaling_group` | `AWS::AutoScaling::AutoScalingGroup` | `autoscaling/auto_scaling_group` |
| `aws_backup_plan` | `AWS::Backup::BackupPlan` | `backup/backup_plan` |
| `aws_backup_vault` | `AWS::Backup::BackupVault` | `backup/backup_vault` |
| `aws_cloudwatch_event_bus` | `AWS::Events::EventBus` | `eventbridge/event_bus` |
| `aws_cloudwatch_event_rule` | `AWS::Events::Rule` | `eventbridge/rule` |
| `aws_db_parameter_group` | `AWS::RDS::DBParameterGroup` | `rds/db_parameter_group` |
| `aws_db_proxy` | `AWS::RDS::DBProxy` | `rds/db_proxy` |
| `aws_db_proxy_endpoint` | `AWS::RDS::DBProxyEndpoint` | none |
| `aws_dms_replication_subnet_group` | `AWS::DMS::ReplicationSubnetGroup` | none |
| `aws_docdb_cluster` | `AWS::DocDB::DBCluster` | `documentdb/db_cluster` |
| `aws_docdb_cluster_instance` | `AWS::DocDB::DBInstance` | `documentdb/db_instance` |
| `aws_ec2_managed_prefix_list` | `AWS::EC2::PrefixList` | `ec2/managed_prefix_list` |
| `aws_ec2_transit_gateway` | `AWS::EC2::TransitGateway` | `ec2/transit_gateway` |
| `aws_ec2_transit_gateway_peering_attachment` | `AWS::EC2::TransitGatewayPeeringAttachment` | none |
| `aws_ec2_transit_gateway_route_table` | `AWS::EC2::TransitGatewayRouteTable` | none |
| `aws_ec2_transit_gateway_vpc_attachment` | `AWS::EC2::TransitGatewayVpcAttachment` | `ec2/transit_gateway_vpc_attachment` |
| `aws_ecs_capacity_provider` | `AWS::ECS::CapacityProvider` | `ecs/capacity_provider` |
| `aws_ecs_cluster` | `AWS::ECS::Cluster` | `ecs/cluster` |
| `aws_efs_access_point` | `AWS::EFS::AccessPoint` | `efs/access_point` |
| `aws_efs_file_system` | `AWS::EFS::FileSystem` | `efs/file_system` |
| `aws_egress_only_internet_gateway` | `AWS::EC2::EgressOnlyInternetGateway` | `ec2/egress_only_internet_gateway` |
| `aws_eks_addon` | `AWS::EKS::Addon` | `eks/addon` |
| `aws_eks_cluster` | `AWS::EKS::Cluster` | `eks/cluster` |
| `aws_eks_fargate_profile` | `AWS::EKS::FargateProfile` | `eks/fargate_profile` |
| `aws_eks_identity_provider_config` | `AWS::EKS::IdentityProviderConfig` | `eks/identity_provider_config` |
| `aws_eks_node_group` | `AWS::EKS::Nodegroup` | `eks/nodegroup` |
| `aws_flow_log` | `AWS::EC2::FlowLog` | `ec2/flow_log` |
| `aws_internet_gateway` | `AWS::EC2::InternetGateway` | `ec2/internet_gateway` |
| `aws_lambda_event_source_mapping` | `AWS::Lambda::EventSourceMapping` | `lambda/event_source_mapping` |
| `aws_lb` | `AWS::ElasticLoadBalancingV2::LoadBalancer` | `elbv2/load_balancer` |
| `aws_nat_gateway` | `AWS::EC2::NatGateway` | `ec2/nat_gateway` |
| `aws_neptune_cluster` | `AWS::Neptune::DBCluster` | none |
| `aws_neptune_cluster_instance` | `AWS::Neptune::DBInstance` | none |
| `aws_network_acl` | `AWS::EC2::NetworkAcl` | `ec2/network_acl` |
| `aws_networkfirewall_firewall` | `AWS::NetworkFirewall::Firewall` | `networkfirewall/firewall` |
| `aws_networkfirewall_firewall_policy` | `AWS::NetworkFirewall::FirewallPolicy` | `networkfirewall/firewall_policy` |
| `aws_rds_cluster_instance` | `AWS::RDS::DBInstance` | `rds/db_instance` |
| `aws_rds_cluster_parameter_group` | `AWS::RDS::DBClusterParameterGroup` | `rds/db_cluster_parameter_group` |
| `aws_redshift_cluster` | `AWS::Redshift::Cluster` | `redshift/cluster` |
| `aws_route53_resolver_firewall_domain_list` | `AWS::Route53Resolver::FirewallDomainList` | none |
| `aws_route53_resolver_firewall_rule_group` | `AWS::Route53Resolver::FirewallRuleGroup` | none |
| `aws_route53_resolver_query_log_config` | `AWS::Route53Resolver::ResolverQueryLoggingConfig` | none |
| `aws_route_table` | `AWS::EC2::RouteTable` | `ec2/route_table` |
| `aws_s3_bucket` | `AWS::S3::Bucket` | `s3/bucket` |
| `aws_scheduler_schedule_group` | `AWS::Scheduler::ScheduleGroup` | none |
| `aws_secretsmanager_secret` | `AWS::SecretsManager::Secret` | `secretsmanager/secret` |
| `aws_sfn_state_machine` | `AWS::StepFunctions::StateMachine` | `sfn/state_machine` |
| `aws_vpc_dhcp_options` | `AWS::EC2::DHCPOptions` | `ec2/dhcp_options` |
| `aws_vpc_endpoint` | `AWS::EC2::VPCEndpoint` | `ec2/vpc_endpoint` |
| `aws_vpc_endpoint_service` | `AWS::EC2::VPCEndpointService` | `ec2/vpc_endpoint_service_configuration` |
| `aws_vpc_peering_connection` | `AWS::EC2::VPCPeeringConnection` | `ec2/vpc_peering_connection` |

| Type with an import proposal and a note | Classic Crossplane controller | eksctl source |
| --- | --- | --- |
| `aws_api_gateway_rest_api` | `apigateway/restapi` | none |
| `aws_apigatewayv2_api` | `apigatewayv2/api` | none |
| `aws_db_parameter_group` | `rds/dbparametergroup` | none |
| `aws_ec2_transit_gateway` | `ec2/transitgateway` | none |
| `aws_ec2_transit_gateway_route_table` | `ec2/transitgatewayroutetable` | none |
| `aws_ec2_transit_gateway_vpc_attachment` | `ec2/transitgatewayvpcattachment` | none |
| `aws_ecs_cluster` | `ecs/cluster` | none |
| `aws_efs_access_point` | `efs/accesspoint` | none |
| `aws_efs_file_system` | `efs/filesystem` | none |
| `aws_eks_node_group` | `eks/nodegroup` | none |
| `aws_eks_pod_identity_association` | none | `pkg/actions/podidentityassociation/tasks.go` |
| `aws_flow_log` | `ec2/flowlog` | none |
| `aws_iam_policy` | `iam/policy` | none |
| `aws_iam_role` | `iam/role` | none |
| `aws_internet_gateway` | `ec2/internetgateway` | none |
| `aws_lb` | `elbv2/loadbalancer` | none |
| `aws_nat_gateway` | `ec2/natgateway` | none |
| `aws_rds_cluster_instance` | `rds/dbinstance` | none |
| `aws_rds_cluster_parameter_group` | `rds/dbclusterparametergroup` | none |
| `aws_route53_zone` | `route53/hostedzone` | none |
| `aws_route_table` | `ec2/routetable` | none |
| `aws_s3_bucket` | `s3/bucket` | none |
| `aws_secretsmanager_secret` | `secretsmanager/secret` | none |
| `aws_security_group` | `ec2/securitygroup` | none |
| `aws_sfn_state_machine` | `sfn/statemachine` | none |
| `aws_subnet` | `ec2/subnet` | none |
| `aws_vpc` | `ec2/vpc` | none |
| `aws_vpc_endpoint` | `ec2/vpcendpoint` | none |
| `aws_vpc_endpoint_service` | `ec2/vpcendpointserviceconfiguration` | none |
| `aws_vpc_peering_connection` | `ec2/vpcpeeringconnection` | none |

<!-- end of withheld proposals -->

The [AWS 6.75.0 importers](https://github.com/hashicorp/terraform-provider-aws/tree/v6.75.0/internal/service) accept the following keys. That does not resolve these ownership and configuration gaps:

| Resource | Import key and remaining check |
| --- | --- |
| ECR repository and lifecycle policy | Both use the full repository name. `DescribeRepositories` does not say whether a creation template, replication or a pull-through cache rule created the repository, and inventory reads neither those rules nor repository tags. The policy observation includes a rule count, not the retention rules to review. |
| IAM instance profile | The profile name imports the current role binding. `ListInstanceProfiles` omits tags, so a path and role do not show whether EKS or a node controller such as Karpenter reconciles the profile. |
| DynamoDB table and legacy global table | Both import by name. A caller-owned table without replicas can still be created and used at run time by an application, such as a stream consumer's lease table; `DescribeTable` returns no creator and inventory does not read tags. Provisioned capacity can also belong to Application Auto Scaling. A regional observation does not establish ownership of the global replica set. |
| SQS queue | The importer needs the queue URL, not the inventory ARN. Queue attributes identify no creator, and inventory does not read tags that could reveal a service or controller. |
| CloudWatch log group | The name imports. Names under `/aws/` have unknown ownership, but services and agents also create groups elsewhere, such as `API-Gateway-Execution-Logs_…`. A writer can recreate a deleted group under the same name. |
| Launch template | `lt-…` is immutable, and tags identify EKS, Karpenter and CloudFormation. Without such a tag ownership stays unknown: the API returns an actor, not an owner. |
| VPN and customer gateways | `vgw-…` and `cgw-…` import, and the responses include tags. Neither names an owner, so ownership stays unknown even if the tags name no manager. |
| MSK configuration | The ARN imports and names the account, but `ListConfigurations` omits tags, so a CloudFormation stack or controller cannot be excluded. |
| Elastic IP | `eipalloc-…` imports. The API returns the owner of the attached interface, not of the allocation, and an omitted service-managed flag is not recorded as such. |
| KMS key | The key ID is immutable, and inventory excludes AWS-managed keys, replicas and pending deletion. `DescribeKey` does not return tags, so a key created by CloudFormation or a controller looks the same as any other customer-managed key. |
| DB subnet group | The name imports as an RDS, DocumentDB or Neptune resource, and the observation identifies neither the service nor, without tags, a controller. |
| EKS cluster | The importer uses its name but [assumes bootstrap settings](https://github.com/hashicorp/terraform-provider-aws/blob/v6.75.0/internal/service/eks/cluster.go) that reads cannot fully recover. A move needs no import. |
| EKS add-on and identity provider config | `cluster:addon` and `cluster:config` identify children. Listing names does not establish ownership of add-on configuration, pod associations or OIDC settings. |
| EKS access entry and policy association | `cluster:principal-arn` and `cluster#principal-arn#policy-arn` do not distinguish automatic grants from deliberate access management. EKS creates entries for the cluster creator and for some of its own features. A principal and access scope do not prove ownership. |
| ELBv2 listener and rule | Each uses its ARN under either provider spelling. Controller tags can veto a proposal, but CodeDeploy and ECS deployments rewrite forwarding without leaving a tag. Authentication can also require an unrecoverable client secret. |
| ELBv2 listener certificate and target attachment | `listener-arn_certificate-arn` does not prove separate ownership from the listener controller. A registration can belong to ECS, Auto Scaling or a controller, and its ownership stays unknown even when state matches. |
| EC2 fleet | `fleet-…` imports, but the API names no owner, and a list omits `instant` fleets. |
| Endpoint service allowed principal | The [provider defines no importer](https://github.com/hashicorp/terraform-provider-aws/blob/v6.75.0/internal/service/ec2/vpc_endpoint_service_allowed_principal.go) and no resource identity. Its state ID is the permission ID, but it reads by service and principal, which that ID does not contain. `allowed_principals` of the service always reads the same principals, and nothing shows which of the two resources granted one. |
