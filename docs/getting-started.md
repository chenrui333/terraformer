# Review AWS infrastructure without changing it

Start with one account, one region and one type. `inventory` needs an AWS-enabled binary and read access. `adopt` and `compare` read local files only. None of these commands imports resources, applies changes or writes state.

For an **offline walkthrough**, run from a source checkout with `terraformer` on `PATH`. Skip the two live commands below and use the example files from step 2. To exercise paginated discovery and access denial too, run `bash tests/cli/workflow.sh /path/to/terraformer default` with a static Linux default binary, Docker, OpenSSL and Python. Docker may first pull a pinned Python image. The test runs without external networking, serving regional STS and EC2 over loopback TLS with a temporary certificate and synthetic credentials.

## 1. Discover a narrow scope (live)

```sh
terraformer inventory aws --profile audit --region us-east-1 --types aws_vpc
```

Verify the account and region in the JSON before proceeding. This scan calls STS GetCallerIdentity and EC2 DescribeVpcs. Run `terraformer inventory --help` for the types in your build. For example, the default and infra builds can also collect `aws_internet_gateway` with EC2 DescribeInternetGateways; infra-core cannot. Scan `aws_iam_role` separately with `--region global`. See [inventory coverage](inventory.md).

## 2. Save a complete snapshot

Use a new private directory. State can contain credentials; snapshots and reports can expose infrastructure. Do not commit them. This live example keeps partial output separate and stops on failure:

```sh
umask 077
review=$(mktemp -d) || exit 1
terraformer inventory aws --profile audit --region us-east-1 --types aws_vpc > "$review/pending.json" &&
  mv "$review/pending.json" "$review/east.json" || exit 1
```

For the **offline** steps below, use the sanitized examples instead:

```sh
review=tests/cli/fixtures
```

For a real review, place independently verified copies of the relevant raw version 4 states in your private directory, and collect the second account with its own profile. Replace the example names, IDs and addresses throughout. Never mix real snapshots with example states or mappings.

## 3. Compare inventory with local state

```sh
terraformer adopt --inventory "$review/east.json" --state "$review/network.json"
```

The example has one managed VPC (`module.network.aws_vpc.app`) and one unmanaged VPC. Item numbers are one-based within a type sorted by ID. Check every relevant state before concluding that an object is unmanaged. Use raw Terraform or OpenTofu state, not a plan or `terraform show -json`. If an ARN is missing, verify **all** AWS aliases before using [a state binding](adoption.md). Never bind a mixed scope to force a match.

## 4. Investigate unmanaged and duplicate objects

```sh
terraformer adopt --inventory "$review/east.json" --state "$review/network.json" \
  --state "$review/legacy.json" --format json
```

The first VPC now has `duplicate_owners` in states 1 and 2. The second is still `unmanaged` in these files. Stop and reconcile ownership with the maintainers. Do not remove a state entry, assume a controller is absent, or import a second copy based on these results.

## 5. Compare two accounts with a reviewed mapping

```sh
terraformer compare "$review/east.json" "$review/west-account.json" --json
terraformer compare "$review/east.json" "$review/west-account.json" --mapping "$review/mapping.json" --json
```

The first report cannot infer cross-account identities. The second pairs `app` and `shared` in the specified direction, with two `expected` CIDR differences. The files represent different accounts in the **same** region. Review each pair and exact value independently. Do not suppress unexpected drift by copying observed values into the mapping. Missing coverage does not prove absence.

## 6. Request suggestions explicitly

For this separate example, assume `legacy.json` is a retired, non-authoritative copy and **only** `network.json` is active. Do not omit a live owner to obtain a suggestion. Verify the destination configuration, provider aliases and remote IDs first.

```sh
terraformer adopt --inventory "$review/east.json" --state "$review/network.json" \
  --target '1:aws_vpc.app=vpc-11111111111111111' \
  --target '1:aws_vpc.shared=vpc-11111111111111112'
```

Review the same-state `moved` and new `import` blocks against a fresh plan before making any change. No blocks are suggested without targets. If a suggestion is withheld, resolve the underlying ambiguity instead of bypassing it.

## 7. Review EKS dependencies across two inventories

Use these separate offline examples from the checkout root. All five builds can review saved AWS snapshots, including the cluster builds that cannot collect them.

```sh
eks=cmd/testdata/compare
terraformer compare "$eks/eks-east.json" "$eks/eks-west.json" \
  --mapping "$eks/eks-pairs.json" --json --detailed-exitcode
```

Expect exit **2**: the cluster version change was approved, but the worker capacity changed from `ON_DEMAND` to `SPOT`. Run the next commands separately if your shell exits on nonzero status.

```sh
terraformer graph --inventory "$eks/eks-east.json" --inventory "$eks/eks-west.json"
terraformer graph --inventory "$eks/eks-east.json" --inventory "$eks/eks-west.json" \
  --root 'aws/111111111111/us-east-1/aws_eks_cluster/east-blue' --reverse --format dot
```

Copy the root key from the first report. Reverse traversal selects the eastern worker pool, not the similarly named western pool. The DOT arrow still points from worker pool to cluster. See [relationships](relationships.md).

## 8. Check workspace ownership and cluster references

This example uses a different account. Keep the states in the reviewed order: the [workspace mapping](adoption.md) pins each position to a state lineage.

```sh
ws=internal/adoption/testdata/workspaces
terraformer adopt --inventory "$ws/east.json" --state "$ws/platform.json" \
  --state "$ws/application.json" --mapping "$ws/workspaces.json" --format json --detailed-exitcode
```

Expect exit **6**. The summary counts the same duplicate VPC once in each workspace, not two distinct VPCs. Replace `east.json` with `west.json` for a clean review of one managed VPC and four out-of-scope instances.

If you swap the two states, the mapping still describes two positions but the lineages conflict. That also exits **6**, with a diagnostic instead of a report. Supplying only one state with this two-state mapping exits **4**.

With a default, cluster or cluster-identity binary, inspect the synthetic Kubernetes list and correlate it with the eastern snapshot:

```sh
objects=cmd/testdata/inventory/kubernetes.json
terraformer inventory kubernetes --file "$objects"
terraformer graph --inventory "$ws/east.json" --kubernetes-file "$objects" \
  --cluster-arn arn:aws:eks:us-east-1:123456789012:cluster/example-prod
```

The `shop/api` ServiceAccount references an IAM role that remains unresolved because no global IAM inventory was supplied. This does not prove the role is absent. For real exports, verify the list came from that cluster and contains every page before [correlating it](kubernetes.md#correlate-an-eks-export-offline).

## Automation

To compare the output of two Terraformer versions, see [upgrade-review](upgrade-review.md). It has its own exit codes.

By default a completed comparison or adoption report exits 0 even with findings. Failed commands and incomplete inventory scans exit 1. Add `--detailed-exitcode` to the individual command to distinguish outcomes. Capture the status before processing stdout; do not depend on diagnostic text.

| Code | Meaning | Next step |
| --- | --- | --- |
| 0 | Complete scan, clean review or only expected differences | Verify scope before using results. |
| 1 | Invocation, I/O or other execution failure | Fix the error on stderr; discard output. |
| 2 | Drift, unmanaged or absent objects | Review differences against the intended configuration. |
| 3 | Incomplete discovery, omitted supported type or unknown observation | Check permissions, requested types and pagination; rescan. |
| 4 | Invalid mapping document | Verify direction, scopes, unique pairs and expected fields. |
| 5 | Unsupported state or instances | Check raw state format and review unsupported resources separately. |
| 6 | Ambiguous identity or ownership | Verify accounts, aliases, mappings and owners before proceeding. |

If a state contains a VPC but the scan requested only subnets, `adopt` preserves the report label `coverage=unsupported` for the VPC. The detailed exit is **3**, not 5: include `aws_vpc` in the scan and rerun the review.

For completed reports, incomplete coverage takes priority over ambiguity, then unsupported instances, then drift. Read the full report for concurrent findings. A failed input validation produces no report. An incomplete inventory may emit partial JSON **and** a diagnostic; never promote that file to a baseline. Use `compare --json` or `adopt --format json` for machine-readable reports. `--report` is for imports only. To fail a build on an incomplete import, use [`import --strict`](import-outcome.md), which exits 8.
