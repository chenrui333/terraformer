# Review an infrastructure migration offline

Start with [discovery](inventory.md) and [adoption](adoption.md). Collect a new file for each account and region, check the process exit status before using it, and retain the previous snapshot. Use least-privilege read credentials only during discovery. For example, VPC inventory needs STS caller verification and `ec2:DescribeVpcs`. [Networking](inventory-network.md), [compute](inventory-compute.md), [load balancing](inventory-lb.md), [identity](inventory-identity.md) and [databases](inventory-data.md) list additional permissions and omissions.

`migration-review` reads local files and writes to stdout. It does not contact AWS, initialize a backend, download state, generate HCL or run Terraform. Keep snapshots, states and mappings private. Treat every input as a claim you must verify, not proof of origin or freshness.

## Check both sides of a move

```sh
terraformer migration-review --source east.json --destination west.json \
  --mapping pairs.json --state east.tfstate --bind 1:aws:111111111111:us-east-1 \
  --destination-state west.tfstate --destination-bind 1:aws:222222222222:us-west-2 \
  --destination-context west-network.json --format markdown --detailed-exitcode
```

Use repeated `--destination-state` flags with independent numbering starting at 1.
For mixed provider scopes use `--destination-workspaces` instead of destination
bindings. Never supply a backup as another workspace. Repeating a file or a known
lineage across sides stops the review. Separate lineage-less copies cannot be
identified reliably. Context supplies prerequisites, not state owners.

Destination state, destination context or a policy opts into JSON version 2. Without them, the original
version 1 report and source-only checks are unchanged. `destination` is a nested
review: its `source_item` is the item in the **destination** collection and its
state numbers refer only to destination files. `matches` pairs one-based sorted
collection positions by type for observed mappings. Different accounts can have
an independently managed pair with identical names. `cross_state_conflict`
instead identifies claims against the same scoped object; verify both lineages
and bindings. A missing state is incomplete evidence, not an empty workspace.
The top-level result covers both reviews. Use JSON or Markdown for both sides;
use `graph` for separate diagrams. No report establishes current traffic or
authorizes a cutover, deletion or state change.

## Record retention and exclusions

Add `--policy decisions.json` to the two-sided command above. Copy each
primary resource's **exact** AWS graph key from the corresponding side.
Keep this file private. Context-only nodes cannot authorize a decision.

```json
{
  "version": 1,
  "declarations": [
    {
      "side": "source",
      "partition": "aws",
      "key": "aws/111111111111/us-east-1/aws_vpc/vpc-11111111",
      "classification": "shared_network",
      "reason": "Other applications still depend on this network",
      "owner": "network-team",
      "expires": "2027-12-31",
      "reference": "review-12"
    }
  ]
}
```

Use `source` or `destination`. Classifications are `retained`, `shared_network`,
`shared_database`, `external_controller`, `excluded`, `deferred`, `dual_running`
and `manual`. The owner and reason are required; the reference and last
valid UTC date are optional. These are operator decisions, not verified
ownership. No declaration removes a resource, edge, conflict or comparison
finding. Every decision requires manual review (detailed exit 6 unless
incomplete evidence takes precedence). Duplicate declarations are ambiguous;
unmatched or unverified scopes require better evidence (exit 3). Rescan
global resources using snapshot v2 to establish the partition.

The report lists classification, status and a side-local node number, not
owner, reason or reference. Private reports include a linkable fingerprint of
each declaration so `migration-diff` can detect edits. Keep them restricted.
`recurring_blocker` means an object was blocked in both reviews. It can
appear even with exit 0. `configuration_changed` tracks changes to the
reported field, finding kind or paired identities, not the underlying raw
values. Two different out-of-policy values for the same field can still
produce identical findings. Check both detailed reports before taking action.

## Compare successive reviews

Keep the first bilateral review as a baseline. Collect version 2 snapshots on
each side for timestamp and partition evidence. Generate both reviews with
`--format json --show-identities` in a private directory (`umask 077`).
These files reveal graph keys, scope and stable fingerprints of state lineages.
A fingerprint is linkable, not anonymous. Redacted reports and legacy global
snapshots without partition evidence cannot safely be joined.

```sh
terraformer migration-diff --before previous-review.json --after current-review.json --detailed-exitcode
```

The version 1 change list omits keys unless you explicitly request
`--show-identities` again. Group by `side`, `service`, `type` and `stage`.
The two accounts, regions and partitions must stay fixed. Node numbers and
state flag order are not identities. A changed observed pairing can mean a
mapping edit or lost coverage; check the reviewed files. A new observation
need not be newly created. A missing observation in a complete scan is
not proof of deletion. Timestamps are supplied claims, not verified clocks.

Exit 0 means no detected change, **not** a clean migration; recurring blockers
may remain. Exit 2 indicates changes, 3 insufficient evidence (including
unknown freshness or lineage), and 1 invalid input or execution failure.
Without detailed exits, completed comparisons return 0. Review retained or
excluded infrastructure using `--policy`: no exception removes blockers from this
report. Context nodes are not primary resources; inspect their graphs separately.

Repeat `--before` to follow findings through a longer series, from the oldest
review to the newest. The output then also has a `series` with the same content as
[`progress` in `assess`](assurance.md#follow-a-migration-over-months). The events and the
exit code always describe the last two reviews. A review with an older scan than
the one before it, or of another account, region or partition, is an error.

```sh
terraformer migration-diff --before january.json --before february.json --after march.json
```

`blocker_resolved` means that newer and complete evidence no longer shows anything that
held this resource back. It says nothing about other resources.

To run both steps in CI and share only a redacted verdict, use
[`terraformer assess`](assurance.md). It also proposes [an order](assurance.md#plan-the-order)
for what still has to move, which counts only verified dependencies.

## Choose a binary

| Build | AWS discovery | Offline Kubernetes list and correlation | Offline AWS graph, comparison, state review | GCS publication and recovery |
|---|---|---|---|---|
| Standard all-in-one | Full | Yes | Yes | Yes |
| Published single-provider | AWS binary only | Kubernetes binary only | Yes | Yes |
| `go run ./build -profile infra` | Full | No | Yes | No |
| `go run ./build -profile infra -aws-core` | Reduced | No | Yes | No |
| `go run ./build -profile cluster` (Kubernetes and Helm) | No | Yes | Yes | No |
| [Published `terraformer-review`](review-binary.md) | No | No | Yes | No |

Run these commands from the repository root. For `infra` or `cluster`, add `-with vault,okta` for the optional providers. Run `inventory --help` on a discovery build to check what it can collect. A reduced catalog can review saved inventories of types it cannot collect itself. Use a standard binary if you also need bucket recovery. The review commands never perform publication.

For a review machine, [install `terraformer-review`](review-binary.md#get-it) and substitute it for `terraformer` in the `graph`, `compare`, `adopt`,
`migration-review`, `migration-diff`, [`assess`](assurance.md) and [`upgrade-review`](upgrade-review.md) examples. The flags, report formats and detailed exit codes
are shared. This binary does not include cloud SDKs, `inventory`, `import`,
`plan`, `recover`, or Kubernetes list linking. Use a Kubernetes-enabled build
for the EKS example. Running the binary needs only your local inputs. See
[Review-only binary](review-binary.md) for source builds and Windows notes.

To check the dependency boundary and compare JSON and exit codes against an
existing binary, run `bash build/check-review.sh ./terraformer` with `jq` installed.

## Start without any state

Use `terraformer adopt --inventory network.json --state empty.tfstate --bind 1:aws:111111111111:us-east-1` with an **actual verified empty** local version 4 snapshot for a new workspace. Never create an empty replacement for a missing state. If you do not have the authoritative files, omit `--state` from `migration-review` and expect an incomplete ownership assessment. Before adopting any item, verify its remote identity, controlling system and target provider. Use [explicit review targets](adoption.md#explicit-review-targets) only after collecting the existing owners.

## Try four complete examples

From a checkout, put the compiled binary on `PATH` and enter the example directory. Run the command in its `scenario.md`. Each `expected.json` records the arguments, exact edge count, owner state numbers, selected reasons and expected detailed exit. CI exercises them with networking disabled.

* [Consolidate AWS accounts](../tests/cli/migrations/account/scenario.md): identify a shared VPC and its consumers before planning a move. Keep the shared network under its current owner until every participant is reviewed.
* [Replace an EKS cluster](../tests/cli/migrations/eks/scenario.md): correlate a user-supplied Kubernetes list with source EKS and IAM observations. The cluster ARN is your assertion, not a live identity check. Check Argo CD, Helm and controller ownership separately from references.
* [Assess a database move](../tests/cli/migrations/database/scenario.md): inspect Aurora, cache, replication, encryption and role dependencies. Missing DMS configuration cannot be recovered from a reference to a secret.
* [Resume a partial move](../tests/cli/migrations/partial/scenario.md): resolve overlapping state ownership without interpreting an interrupted subnet scan as deletion.

For example, from `tests/cli/migrations/partial`:

```sh
terraformer migration-review --source source.json --destination destination.json \
  --mapping mapping.json --state state1.json --state state2.json --workspaces workspaces.json \
  --format markdown --detailed-exitcode
```

Expect exit 3. The reports bucket has two state owners, the approved VPC CIDR change is expected, and there is still incomplete discovery. Do not ignore the duplicate because the process reported incomplete evidence first.

Work through [successive captures](migration-walkthroughs.md) to practise a whole move: shared networking, databases, buckets, DNS, event consumers, an interrupted handoff, stale evidence and a long dual run.

## Interpret the evidence

`configuration_not_observed` means this type has no comparable configuration fields. Matching two bucket names, for example, does not compare encryption or versioning. Review their separate collections. Likewise, equal rule counts on two security groups do not establish equal rules. A known dependency can contribute to review stages without establishing ownership. Inferred dependencies hold the consumer for inspection, even if the rest of the comparison aligned.

Use [the versioned JSON schema](../tests/cli/migrations/review-v1.schema.json) for integration. A migration review requires distinct, explicitly mapped replacements even within one account and region. A second sighting of the source is not a replacement. For ordinary same-object drift checks, use `compare` instead. A context file cannot turn an empty source into evidence of a successful move.

`--source` is the only inventory matched to **source** state files. Supply every relevant raw state with repeated `--state`, and bind providers via the reviewed `--workspaces` file described in [multi-workspace adoption](adoption.md), or use `--bind` for a verified single-scope file. A missing file is an error. Omitting all states gives an incomplete report. Files you did not list cannot be detected. Do a separate ownership review of destination state before importing anything.

`--destination` is the comparison side only. `--mapping` uses the same directed pairs and expected field values as [compare](comparison.md); names never imply cross-account identity. `--context` adds another source-side dependency snapshot, for example global roles, not another state or destination. Do not supply overlapping collections. `--kubernetes-file` and `--cluster-arn` go together and require Kubernetes support. No automatic cluster access is attempted.

JSON version 1 is the default. It omits raw node keys, state addresses, account labels and configuration values. Use `--show-identities` only in a trusted review: graph keys contain identifiers and account information. Node numbers are stable **within the same inputs**, not persistent identities. `source_item` and destination positions count from one within each sorted type. If both sides are the same account and region, an object that exactly one destination state took over is `handed_over` and needs no pair. `states` refers to `--state` order. `changes` separates expected differences, drift, ambiguity and unknown observations. Read the full report, not just the first outcome.

`stage` is a dependency-first **review** batch, not execution order. Zero means unresolved. Equal positive stages may be reviewed together; a nonzero `cycle` groups inseparable observations. A few parents also list children that cannot exist without them: Aurora and cache members, and the default route tables of a transit gateway. When both directions were observed, a migration review keeps only the child's dependency. It also leaves out what a finished database snapshot was made from, because AWS keeps the snapshot without it, and trusted principals that are not exact role or OIDC provider ARNs. `graph` still shows both. Shared nodes have multiple distinct direct dependents. Dotted edges are inferred, never an ordering instruction. An external or unresolved prerequisite can block consumers. Context nodes do not receive source ownership decisions. `ready_for_review` means the supplied observations aligned, never that a change is safe.

Use a key from `--show-identities` with `--impact KEY` to return all potential reverse dependents, including inferred paths, excluding the root. An empty list does not establish disuse. Unobserved workloads, omitted APIs and incomplete snapshots can all hide dependencies. For direct exploration see [graph](relationships.md). Use `--format summary` for CI, `markdown` for a review table or `dot` / `mermaid` for ordinal-only dependency diagrams. Arrows point from consumers to prerequisites.

Completed reviews exit 0 by default. `--detailed-exitcode` returns 0 for aligned observations, 2 for unowned objects or drift, 3 for incomplete evidence, 4 for invalid mappings, 5 for unsupported state and 6 for ambiguity or manual review. Incomplete evidence takes precedence over ambiguity, unsupported types and drift. Ambiguity takes precedence over unsupported state, and that over drift. A `managed` row that is also `unsupported` has a proved owner and a [possible second claim](adoption.md#when-state-and-inventory-ids-differ). Alone it exits 5. If another resource depends on it, that resource has a `blocked_dependency` and the review exits 6. Invocation or I/O failures exit 1; discard any partial output. Never use the result as permission to delete, apply or change state.
