# Compare inventory snapshots

`terraformer compare` reads two independently collected AWS inventory JSON files. It makes no provider calls and writes no configuration or state. Run it separately for regional inventory and for IAM (`global`). Verify the origin, scope and freshness of both files before relying on a report. A snapshot is not authenticated by this command.

```sh
terraformer compare before.json after.json
terraformer compare staging.json production.json --mapping pairs.json --json
```

The report goes to stdout. A successful comparison exits zero, including when it finds drift. For automation inspect `findings[].kind`; malformed input or invalid mappings fail the command. The root import `--report` flag does not select comparison output.

## Identify counterparts

Within one account and region, only account-owned observations match automatically by resource type and exact provider ID. Across accounts or regions **nothing is paired automatically**, even if names or IDs coincide. Keep AWS partitions separate: version 1 global snapshots do not distinguish partitions. Supply reviewed correspondences from an independent source such as deployment records. A pair says that resources serve the same logical purpose, not that they are the same physical object or have the same owner.

Use explicit pairs for `external` and `unknown` observations even in one scope. This includes objects whose tags name [another manager](adoption.md#objects-that-another-tool-manages). Older snapshots recorded some of them as account-owned: scan both sides again with the same version. A shared resource with `owner_account` also requires the corresponding `left_owner` or `right_owner` on its pair. For example, if only the left VPC belongs to a third account, add `"left_owner": "333333333333"` to the network pair below. The mapping's top-level account remains the **observing** account. Do not set an owner for a row without `owner_account`.

Example `pairs.json`:

```json
{
  "left": {"account": "111111111111", "region": "us-east-1"},
  "right": {"account": "222222222222", "region": "us-east-1"},
  "pairs": [
    {
      "logical_id": "network", "type": "aws_vpc",
      "left": "vpc-left", "right": "vpc-right",
      "expected": [{"field": "cidr", "left": "10.1.0.0/16", "right": "10.2.0.0/16"}]
    },
    {
      "logical_id": "application", "type": "aws_subnet",
      "left": "subnet-left", "right": "subnet-right"
    }
  ]
}
```

Use snapshot `id`, not `name` (for DB instances, the immutable DB resource ID). Scope and value pairs are directional. Reversing the snapshots also requires reversing every pair and expected value. Compare two regional snapshots or two global snapshots, never one of each. Use only types valid in that scope. Duplicate JSON keys, misspelled mapping fields and endpoints with surrounding whitespace are rejected.

Logical IDs must be unique public labels matching `[a-z][a-z0-9_-]{0,62}`. Each typed endpoint may appear at most once per side. Explicit pairs take precedence over automatic ID matching. An `expected` rule applies only to the exact field and two distinct, non-empty string values on that pair. List each field at most once, using only the configuration column below. It cannot hide missing observations, relationship changes or other values.

Map dependency targets too. Subnets and security groups reference `aws_vpc`; DB instances reference `aws_rds_cluster`. IAM trusted principal literals are compared as sets, without stripping account IDs. To align different principal literals in a global mapping, add a pair such as `{"logical_id":"caller","type":"principal","left":"arn:aws:iam::111111111111:root","right":"arn:aws:iam::222222222222:root"}`. This applies to all role relationships in those scopes; `principal` does not denote a collected resource. Review these equivalences especially carefully.

Collect both ends of a resource relationship. For example, include `aws_vpc` on both sides when comparing subnets. A mapping identifies counterparts but cannot establish that either endpoint was observed. Even identical VPC IDs in two subnet records are insufficient without the VPC collections.

Typed `links` are compared as sets of relation, target type and resolved counterpart. Omitted scope uses the observing snapshot; a relative ID can follow a reviewed shared resource. Explicit accounts and regions must match the observed target's actual scope. A link to a different region, a global IAM target outside the regional snapshot, or a target with no exact row remains unresolved. A mapping alone cannot supply coverage. Neither relation names nor identifiers are printed.

A reader may observe a VPC, subnet or security group ID but not its owner. Such an `inferred` link counts as aligned only when both links resolve to corresponding rows in complete target collections and both owners are known. Each target must be account-owned or have an explicit foreign `owner_account` bound by the mapping. Matching IDs alone, a missing counterpart or an inferred change still gives `unknown`, not drift. Other inferred links remain `unknown`.

An unresolved link can explain a missing counterpart on that side. It does not erase a separate observed link on the same side. For example, if the left route table references one observed NAT gateway and one unresolved gateway, and the right has no such routes, the report shows both ambiguity and drift. Conflicting references for a single VPC or cluster remain ambiguous.

## Read the result

`compared` counts observed resource pairs. Findings include the type, field, reason and, when supplied, logical ID. `left` and `right` are **one-based positions after sorting each collection by ID**, not IDs or original file offsets. Zero in text or an omitted position in JSON means no corresponding row. Snapshot values, IDs, names, evidence, permission strings and unknown configuration keys are not printed. Keep mapping labels free of sensitive data; protect both snapshots and mappings.

- `expected`: a changed value matches a scoped rule.
- `drift`: different observed values or relationships, or a one-sided presence in complete collections. This does not prove deletion or establish which side is correct. For some types it is `unknown` instead, because a complete scan cannot prove absence: EBS snapshots; the [Lambda types read per function](inventory-compute.md) (aliases, function URLs, event invoke and provisioned concurrency configurations); and the [S3 settings](inventory-data.md) for acceleration, request payment, website, analytics, Intelligent-Tiering, inventory and metrics, because scans exclude directory buckets.
- `ambiguous`: a resource needs a mapping, a relationship has multiple possible targets, or a reference cannot be resolved in a complete collection. Check the source IDs as well as the mapping.
- `unknown`: a configuration value is missing on one side, empty or null (see [settings without a value](#settings-without-a-value)); a required VPC reference is missing; neither mapped endpoint was found; or a collection was missing, denied, unavailable or incomplete. For incomplete coverage the entire affected type is skipped, and relationships relying on it are unknown. Other observations remain comparable. Inspect collection status and recollect before drawing conclusions.

### Settings without a value

Snapshots record `(not set)` when a successful read shows that an optional setting has no value, or cannot apply to that variant. Examples are a queue without a redrive policy, a log group that never expires and the key type of a single-Region KMS key. This is ordinary evidence: `(not set)` on both sides is equal, and against a value it is drift. To approve such a change, use the literal `(not set)` as `left` or `right` in an `expected` rule. If the text of a real value is `(not set)` or begins with a quotation mark, the snapshot records it in quotes, as in `"(not set)"`.

Where AWS omits a setting that still has its documented default, the snapshot records the default instead: `STANDARD` for a DynamoDB table class, `off` for mutual authentication on a secure listener and `DEFAULT_ACTION_ORDER` for a Network Firewall policy.

A missing field is different. The reader could not establish a value, or an earlier version did not record it. It stays `unobserved` or `unknown`, and a migration review keeps the type at `insufficient_discovery`. For example, a flag that AWS leaves out of a response is not recorded as `false`, and one log type without a status leaves `enabled_log_types` unrecorded. Rescan both sides with the current version rather than editing an old snapshot. Incomplete or denied collections remain unknown whatever their rows contain.

## Review a migration

Try the synthetic cross-account EKS migration from the repository root:

```sh
terraformer compare cmd/testdata/compare/eks-east.json cmd/testdata/compare/eks-west.json \
  --mapping cmd/testdata/compare/eks-pairs.json --json --detailed-exitcode
```

The cluster version change is expected. The worker pool still needs review because its capacity type changed. The detailed exit code reports drift; omit `--detailed-exitcode` for a zero exit on a completed comparison. Both modes write the same JSON.

`migration` contains one row per resource type, sorted by type. Each row names the service, preserves `left_coverage` and `right_coverage`, and counts paired resources (`compared`) and pairs with non-account ownership on either side (`ownership_review`). The two files define the account and region group; keep those labels with your report without relying on them being printed.

`configuration` counts **fields across pairs**, not resources. `equal`, `expected`, `drift` and `unknown` separate equal observations, approved changes, other changes and missing or empty observations. A field absent on both sides counts as `unobserved` unless an `expected` rule names it. In that case the comparison reports `unknown` because neither value can be verified. Types without public configuration fields contribute no field counts.

`readiness` shows the first applicable review step, in priority order:

- `incomplete`: collect missing evidence or review inferred links.
- `resolve_identity`: verify mappings and unresolved targets.
- `review_changes`: inspect observed differences, including missing resources.
- `review_ownership`: verify external or unknown ownership independently.
- `no_pairs`: there were no observed pairs to assess.
- `partial_projection`: some catalog fields were absent on both sides.
- `observations_aligned`: no unexpected differences in the observed projection.

Always inspect the findings too. Readiness is not permission to migrate, delete, import or apply. For example, a mapped database with a reviewed version change can still need `resolve_identity` because its cluster reference does not resolve.

The available comparison fields come from each registered AWS inventory type. Examples:

| Type | Configuration | Relationships |
| --- | --- | --- |
| `aws_vpc` | `cidr`, `tenancy`, `secondary_cidrs` | — |
| `aws_subnet` | `cidr`, `zone_id`, `public_ip_on_launch`, `assign_ipv6_address_on_creation`, `enable_dns64`, `ipv6_native` | VPC |
| `aws_security_group` | `ingress_rule_count`, `egress_rule_count`, `public_ingress` | VPC |
| `aws_iam_role` | `path`, `max_session_seconds` | trusted principals |
| `aws_db_instance` | `engine`, `engine_version`, `instance_class`, `encrypted`, `multi_az`, `storage_type`, `parameter_group`, `option_group`, `backup_retention_period`, `deletion_protection`, `publicly_accessible`, `auto_minor_version_upgrade`, `iam_database_authentication_enabled`, `allocated_storage`, `max_allocated_storage`, `iops`, `network_type`, `enabled_log_exports` | cluster |
| `aws_rds_cluster` | `engine`, `engine_version`, `encrypted`, `port`, `parameter_group`, `backup_retention_period`, `deletion_protection`, `iam_database_authentication_enabled`, `engine_mode`, `storage_type`, `serverless_min_capacity`, `serverless_max_capacity`, `enabled_log_exports` | — |

The service pages linked from [AWS inventory](inventory.md) name the settings recorded for other types. Lists such as log types, CIDRs and namespaces are sorted and joined with commas, except node group instance types, which keep their order of preference.

Capacity that autoscaling adjusts is not a setting. Compare minimum and maximum sizes. The `desired_capacity` of an Auto Scaling group can differ between two correct deployments; review the difference or approve it with an `expected` rule. The `allocated_storage` of a database with a `max_allocated_storage` limit is `(not set)`, because RDS storage autoscaling changes it.

Some types have no comparable settings because the scan sees only their identity or relationships: `aws_ecs_cluster`, `aws_eks_addon`, `aws_iam_openid_connect_provider`, `aws_lb_listener_certificate`, `aws_msk_serverless_cluster`, `aws_route53_query_log` and `aws_s3_bucket`. Bucket settings are separate types.

Only observed fields are compared. No findings does not establish infrastructure parity: security group rules, effective IAM permissions and trust conditions, uncollected types and settings absent from both files are outside this comparison.
