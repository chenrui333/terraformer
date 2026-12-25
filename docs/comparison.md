# Compare inventory snapshots

`terraformer compare` reads two independently collected AWS inventory JSON files. It makes no provider calls and writes no configuration or state. Run it separately for regional inventory and for IAM (`global`). Verify the origin, scope and freshness of both files before relying on a report. A snapshot is not authenticated by this command.

```sh
terraformer compare before.json after.json
terraformer compare staging.json production.json --mapping pairs.json --json
```

The report goes to stdout. A successful comparison exits zero, including when it finds drift. For automation inspect `findings[].kind`; malformed input or invalid mappings fail the command. The root import `--report` flag does not select comparison output.

## Identify counterparts

Within one account and region, the default key is resource type plus exact provider ID. Across accounts or regions **nothing is paired automatically**, even if names or IDs coincide. Supply reviewed correspondences from an independent source such as deployment records. A pair says that resources serve the same logical purpose, not that they are the same physical object or have the same owner.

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

## Read the result

`compared` counts observed resource pairs. Findings include the type, field, reason and, when supplied, logical ID. `left` and `right` are **one-based positions after sorting each collection by ID**, not IDs or original file offsets. Zero in text or an omitted position in JSON means no corresponding row. Snapshot values, IDs, names, evidence, permission strings and unknown configuration keys are not printed. Keep mapping labels free of sensitive data; protect both snapshots and mappings.

- `expected`: a changed value matches a scoped rule.
- `drift`: different observed values or relationships, or a one-sided presence in complete collections. This does not prove deletion or establish which side is correct.
- `ambiguous`: a resource needs a mapping, a relationship has multiple possible targets, or a reference cannot be resolved in a complete collection. Check the source IDs as well as the mapping.
- `unknown`: a configuration value is missing on one side, empty or null; a required VPC reference is missing; neither mapped endpoint was found; or a collection was missing, denied, unavailable or incomplete. For incomplete coverage the entire affected type is skipped, and relationships relying on it are unknown. Other observations remain comparable. Inspect collection status and recollect before drawing conclusions.

The public projection is limited to:

| Type | Configuration | Relationships |
| --- | --- | --- |
| `aws_vpc` | `cidr`, `tenancy` | — |
| `aws_subnet` | `cidr`, `zone_id`, `public_ip_on_launch` | VPC |
| `aws_security_group` | — | VPC |
| `aws_iam_role` | `path`, `max_session_seconds` | trusted principals |
| `aws_db_instance` | `engine`, `engine_version`, `instance_class`, `encrypted`, `multi_az`, `storage_type`, `parameter_group`, `option_group` | cluster |
| `aws_rds_cluster` | `engine`, `engine_version`, `encrypted`, `port`, `parameter_group` | — |

Only observed fields are compared. No findings does not establish infrastructure parity: security group rules, effective IAM permissions and trust conditions, uncollected types and settings absent from both files are outside this comparison.
