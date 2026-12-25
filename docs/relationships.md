# Explore inventory relationships offline

`terraformer graph` reads local inventory snapshots and writes JSON (default), Graphviz DOT or Mermaid to stdout. It does not query providers or change state. Treat both input and output as sensitive: account and resource identifiers and relationship labels are visible.

```sh
terraformer graph --inventory network.json --inventory apps.json > graph.json
terraformer graph --inventory network.json --inventory apps.json \
  --root 'aws/123456789012/us-east-1/aws_vpc/vpc-0123456789abcdef0' --reverse --format dot > dependents.dot
```

Repeat `--inventory` for separate accounts, regions, or disjoint collections in the same scope. Overlapping provider/account/region/type collections are rejected, even if one is empty. **Keep AWS partitions separate.** Snapshot v1 does not record partition; `global` cannot distinguish IAM observations from different partitions. Choose inputs from the same observation window; a graph is not a point-in-time consistency check.

Copy a `nodes[].key` from JSON for `--root`. Omit the flag to select all nodes; an explicitly empty root is an error. Keys are `provider/account/region/type/id` with each component URL query escaped (`/` becomes `%2F`, space becomes `+`). The default traversal includes the root and all reachable dependencies. `--reverse` follows dependents instead. Edges always point from consumer to dependency. The selected graph includes edges between selected nodes, not just the traversal tree.

In builds with Kubernetes inventory support, add `--kubernetes-file list.json --cluster-arn ARN` to AWS inputs to link a local Kubernetes list. AWS targets must specify account and region explicitly. The cluster's EKS ARN supplies its AWS account for `cross_account`. Generated Secrets depend on their ExternalSecret (`generated-by`). When the list omits the Secret, this edge is inferred: the unresolved Secret still connects consumers to the controller but is not a migration step. A merge policy instead depends on an existing Secret.

For a shared AWS resource, an explicit `owner_account` on the participant's observation supplies the canonical account in the node key. A relative link in that participant's snapshot follows this mapping only for the same region, type and ID. Explicit target accounts are never rewritten. Coverage stays with the observing account. A participant alone establishes neither management nor permission to act: the graph reports `unknown` ownership unless the owner's own snapshot supplies the classification. Observations from different accounts must agree on name, configuration and resolved relationships; a conflict stops the report rather than hiding a dependency.

If the owner and participant report the same relative inferred link or legacy dependency on a shared resource, the graph uses the owner's view when the participant did not observe the target or both views mark it provider-managed. For example, a shared subnet can reference a VPC that the participant cannot read. The edge remains inferred. This does not override an explicit target account, a foreign owner mapping or a distinct local target.

Without an owner observation, two participants can agree on a relative inferred or legacy dependency without knowing who owns its target. For example, when both scan a shared subnet but neither scans its VPC, the report keeps an unresolved VPC reference in each participant's account. These are separate observations, not proof of two VPCs. Explicit target accounts, IAM principal ARNs and observed local targets retain their scopes; conflicting views still stop the report.

## Explain a path or narrow a review

```sh
subnet='aws/123456789012/us-east-1/aws_subnet/subnet-0123456789abcdef0'
vpc='aws/123456789012/us-east-1/aws_vpc/vpc-0123456789abcdef0'
terraformer graph --inventory network.json --root "$subnet" --to "$vpc"
terraformer graph --inventory network.json --root "$vpc" --reverse --depth 2 --format mermaid > dependents.mmd
terraformer graph --inventory network.json --inventory apps.json --shared-only --unresolved-only
```

- `--depth N` limits either direction to nodes at most N edges from `--root`. Zero selects just the root before filtering. Omit the limit for all reachable nodes.
- `--to KEY` explains one shortest path from `--root`, following `--reverse` and `--depth` when supplied. Ties use the lexicographically first sequence of full keys in traversal order. Inferred and cross-account edges count as one hop like any other edge. Unknown endpoints or no route within the requested direction and depth are errors, not evidence of independence.
- JSON `path` lists keys from the root to the destination, including both (one key when identical). DOT and Mermaid number nodes from `hop=0`. Read `edges` between consecutive keys for all supporting relations; in reverse, the later key is the consumer. All edges between path nodes remain visible, including back edges and self-links. Dashed arrows denote inference; labels flag cross-account references.
- `--shared-only` selects dependencies with at least two distinct direct consumers across all inputs. `--unresolved-only` selects nodes without an observation. Together they select unresolved shared dependencies. Both include direct consumers for context, but only within the traversal scope. A filter can remove the root or return an empty graph. Filters cannot be combined with `--to`.

Coverage, dependent counts, dependency order and cycle detection use the full input. Filters hide nodes and their edges, but a hidden intermediary still constrains migration order. A `cycle` group can show just one member if the others are hidden. Remove filters to review the entire cycle.

## Interpret the report

- `coverage` preserves collection statuses for all inputs, even with a root filter. Missing, denied, unavailable or incomplete collections cannot establish absence. A complete collection does not mean every possible relationship was collected. `unresolved` means no exact observation matched; it does not imply that the object is missing remotely.
- Typed links inherit omitted account and region from their source. Global targets require `global`. `cross_account` compares explicit or inherited accounts within one provider. `inferred` edges are dashed in DOT. Legacy dependencies are inferred: subnet and security group references target VPCs, and DB instance references target RDS clusters. Other legacy IDs remain unresolved with an empty type component, including IAM principals (IAM ARNs retain the referenced account). Names never establish a match.
- `dependents` counts distinct other direct consumers across **all** inputs, including inferred references. Multiple relations from the same consumer count once. Values above one indicate shared dependencies. Zero is not proof of disuse or ownership.
- `migration_order` groups observed nodes dependency-first within the selection, including inferred edges. A `cycle` group (including a self-link) must be reviewed together; its sorted members have no prescribed internal order. Unresolved targets remain visible but are not migration steps. Review missing dependencies, external ownership and inferred edges before acting. This report is neither an execution plan nor a safety assessment for removal.
