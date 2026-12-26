# Check a migration review in CI

`terraformer assess` runs the two-sided [migration review](migration-review.md)
from files you already collected, optionally compares it with your previous
private review, and prints a redacted verdict. It needs no network, credentials
or provider plugins, and changes nothing. A verdict helps a person decide what
to look at next. It never authorizes a migration, deletion or state change.

## List the evidence

Put a version 1 manifest next to your private files:

```json
{
  "version": 1,
  "source": {
    "inventory": "east.json",
    "states": ["network.tfstate", "app.tfstate"],
    "workspaces": "east-workspaces.json",
    "context": ["east-iam.json"]
  },
  "destination": {
    "inventory": "west.json",
    "states": ["west.tfstate"],
    "bindings": ["1:aws:222222222222:us-west-2"]
  },
  "mapping": "pairs.json",
  "policy": "decisions.json",
  "previous": "previous-review.json"
}
```

Paths are relative to the directory that contains the manifest, not to your
shell. If `--manifest` names a link to a file, that is the link's directory.
Only the two inventories
are required. `states`, `bindings`, `workspaces` and `context` match the
`migration-review` flags for that side, and `mapping` and `policy` match its
`--mapping` and `--policy`. The report lists whatever you leave out under
"Not supplied". A listed file that does not exist is an error, as are unknown,
repeated or null keys.

```sh
umask 077
terraformer assess --manifest review.json --max-age 24h \
  --private-report current-review.json --format markdown
```

JSON is the default format and contains every item. Markdown shows at most 20
items per list. You can also run this command from the small
[`terraformer-review`](migration-review.md#choose-a-binary) build.

## Read the verdict

| Readiness | Meaning |
|---|---|
| `incomplete` | Evidence is missing, fails the `--max-age` check or was completed after `--as-of`. There may also be blockers. |
| `blocked` | The evidence is complete and contains findings to resolve or accept. |
| `review` | Nothing found that prevents a human review. |

`change` compares with `previous`: `changed` means at least one definite
difference, `unknown` means the evidence cannot rule one out, and `not_compared`
means no previous review was supplied. It is separate from readiness. An
unchanged review can still be blocked, and its recurring blockers stay listed.

### Policy decisions

A decision recorded in `policy` never removes a finding. Its status decides
whether it blocks by itself:

| Decision status | Effect on readiness |
|---|---|
| `active` | None. The decision matches a resource and has not expired. It is listed for a person to confirm, and the blocker gates pass. |
| `expired`, `ambiguous` | `blocked` |
| `unmatched`, `unverified` | `incomplete` |

Any other problem on the same resource, such as duplicate owners, drift or a
missing dependency, still counts and stays listed. Resources that depend on one
with an active decision are not blocked by that decision, but are blocked if
the resource has another blocker. `migration-review --detailed-exitcode`
requires manual review even for active decisions (exit 6). Incomplete evidence,
including an unmatched or unverified declaration, takes precedence (exit 3).

### Resolved and unconfirmed blockers

`resolved_blockers` lists former blockers that are gone, with evidence to show
it. `unconfirmed_resolutions` lists former blockers that are no longer reported
but cannot be called resolved. There are three causes:

* The resource is missing from the current inventory. It may have been deleted,
  or moved out of the scan.
* The review still has another finding, a policy decision or an evidence gap.
  Fixing one of several blockers therefore lands here until the rest are done.
* The inventories are not newer than the previous ones, or a state has no
  lineage.

Findings about a whole side, such as state for an object that discovery did not
observe, always land here once they are gone. Check all of these yourself. The
blocker gates do not count them.

### New and recurring blockers

Findings are matched by resource, reason and detail, not by reason alone. A new
problem on an already blocked resource is therefore a new blocker: for example
drift in another field, another owner or another missing dependency. That
resource then appears under both new and recurring blockers. An owner is one
state address, so renaming the address of a duplicate owner also counts as new.

### Limits

"Limits" (`limits` in JSON) lists why finding nothing would prove nothing:

| Limit | Meaning |
|---|---|
| `stale_…`, `unverified_…` | Current evidence fails the `--max-age` check. |
| `contradictory_…` | Current evidence was completed after `--as-of`. This applies without `--max-age` too. |
| `state_only_without_coverage` | State claims an object that discovery did not observe, but the scan of its type was incomplete, denied or missing. The object may still exist. Not used for an object with two owners, which is a conflict. |
| `unresolved_state_claims` | State resources of a scanned type that cannot be matched to one object, or whose object a [complete scan can miss](adoption.md#when-state-and-inventory-ids-differ). Another owner may be hidden, even if no row is marked `unsupported`. A resource with several such instances counts once. |
| `new_evidence_gap` | Evidence is missing that the previous review had, or did not need. |
| `unmatched_findings` | Both reviews have such a finding, but they cannot be shown to be the same one. For example, the state has no lineage. |
| `too_many_findings` | One side has more than 100,000 findings that need individual tracking. The review stores their number instead of a partial list. |
| Others, such as `freshness_unverified` or `incomplete_coverage` | The same evidence gaps that `migration-diff` reports. |

With an age limit (the first two rows), no gate can pass, because every gate
reads both sides. A gate that finds a definite problem still fails. No blocker is
confirmed as resolved either. The limits
`state_only_without_coverage` and `unresolved_state_claims` affect only
`ownership-conflicts`. Any other limit stops `new-blockers` and `unreviewed-changes` from passing. Evidence
gaps that were already in the previous review do not limit `new-blockers`.

Node numbers belong to one side of one run. To find the resource, look up the
same number in the private report. Never match numbers between runs.

## Fail a build

Without `--fail-on`, a completed assessment exits 0 whatever it finds. Invalid
input or a failed write exits 1. Pass a comma-separated list of gates to exit 7
unless all of them pass. The full report is still printed.

| Gate | Fails on |
|---|---|
| `blockers` | Any blocker. An active decision is not one. |
| `new-blockers` | Blockers that `previous` did not have |
| `ownership-conflicts` | Duplicate owners, claims from both sides, or state for an object that a complete scan did not observe |
| `incomplete-evidence` | Missing evidence, inventories that fail `--max-age`, or inventories completed after `--as-of` |
| `stale-evidence` | Inventories older than `--max-age`, or completed after `--as-of` |
| `drift` | Differences that `mapping` does not expect |
| `unreviewed-changes` | Any difference from `previous`, including resolved blockers |

A gate that finds nothing, but lacks the evidence to rule it out, reports
`not_evaluable` and also fails. For example, `drift` cannot pass for resource
types that have no comparable fields, and `ownership-conflicts` cannot pass
without state for both sides. State for an unseen object is a conflict if a
complete scan missed it, or if two states or addresses claim it, whatever was
scanned. Other state for unscanned types or other scopes does not affect
`ownership-conflicts`; check for it under incomplete evidence. A resource marked
`unsupported` stops the gate from passing even if it has an owner, because
[another state object could be the same resource](adoption.md#when-state-and-inventory-ids-differ).
So does state for a scanned type that matches no resource, if its identity is
incomplete or a complete scan can miss the object.

`new-blockers` and `unreviewed-changes` need `previous`. They also need newer
version 2 inventories on both sides than the ones in that review, so running
twice on the same scan is `not_evaluable`. Only `--max-age` checks the age of
`context` inventories. `stale-evidence` needs `--max-age`.

Collection times come from version 2 inventories and are claims, not verified
clocks. A version 1 inventory is always unverified. Set `--as-of` to a fixed
RFC 3339 time to reproduce a report exactly, including decision expiry.

## Keep the private report

`--private-report` writes the same file as
`migration-review --show-identities`. Store it somewhere private and list it as
`previous` next time. The file is created with owner-only access and never
overwrites another file. It is written when a gate fails, but removed if the
command fails. It contains account IDs, resource IDs and fingerprints. Never
upload it as a build artifact or print it.

Each private review, whether written with `--private-report` or read as
`previous`, must be at most **512 MiB** (536,870,912 bytes of JSON, including
whitespace). If the review exceeds this limit, `assess` exits 1 without a
verdict or a new file. Reduce the scope of both sides and generate a matching
baseline for that scope. Changing the inventory version does not raise the
limit. For truncated or inconsistent reviews, recover an intact copy or
regenerate it from the original evidence.

The file also identifies individual findings by hash, under `claims`. These
hashes are **not anonymous**. Account IDs, ARNs and state addresses can be
guessed and then confirmed against a hash. Protect the hashes like the rest of
the file, and do not extract them for sharing.

Private reviews from versions without `assess` are accepted as `previous`, but
do not identify every finding. Recurring ones may then be `unmatched_findings`
until you store a new review. Older versions cannot read the new files. A
`previous` review with missing or contradictory fields is an error. This check
catches damage and careless edits, not deliberate forgery: anyone who can write
the file can choose what counts as recurring. Restrict who can replace it.

Global inventories, such as IAM roles, must be version 2 to be compared. A
version 1 global inventory does not record its AWS partition, so `assess` exits
1 if you use one with `--private-report` or `previous`. Rescan both sides with
`--snapshot-version 2`. You can still assess version 1 global inventories
without those two options. Regional version 1 inventories are accepted, but
their age stays unverified and `change` cannot be `none`.

## Run it in GitHub Actions

Only the redacted Markdown reaches the job summary. Everything else stays in the
runner's temporary storage. Replace the two storage steps with commands for
your own private storage, and the all-zero `ref` with the commit you reviewed.

```yaml
name: Migration assessment
on:
  workflow_dispatch:
  schedule:
    - cron: '0 6 * * 1-5'
permissions:
  contents: read
concurrency: migration-assessment
jobs:
  assess:
    runs-on: ubuntu-latest
    env:
      EVIDENCE: /tmp/migration-evidence
    steps:
      - uses: actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1 # v7.0.1
        with:
          repository: chenrui333/terraformer
          ref: '0000000000000000000000000000000000000000'
          persist-credentials: false
      - uses: actions/setup-go@d8cbb8045d7f43706b9177cceb36c1f91a6644d5 # v7.1.0
        with:
          go-version-file: go.mod
      - name: Build the offline review tool
        run: CGO_ENABLED=0 go build -o "$RUNNER_TEMP/terraformer-review" ./cmd/review
      - name: Fetch private evidence
        run: |
          umask 077
          mkdir "$EVIDENCE"
          ./your-private-download "$EVIDENCE" > /dev/null 2>&1
      - name: Assess
        run: |
          umask 077
          status=0
          "$RUNNER_TEMP/terraformer-review" assess --manifest "$EVIDENCE/review.json" \
            --max-age 24h --private-report "$EVIDENCE/current-review.json" \
            --fail-on new-blockers,ownership-conflicts,stale-evidence \
            --format markdown >> "$GITHUB_STEP_SUMMARY" || status=$?
          # Only a completed assessment wrote this file: 0 passed, 7 failed a gate.
          if [[ $status == 0 || $status == 7 ]]; then
            echo "NEXT_REVIEW=$EVIDENCE/current-review.json" >> "$GITHUB_ENV"
          fi
          exit "$status"
      - name: Store the private review for next time
        if: ${{ !cancelled() && env.NEXT_REVIEW != '' }}
        run: |
          ./your-private-upload "$NEXT_REVIEW" > /dev/null 2>&1
      - name: Remove private evidence
        if: always()
        run: rm -rf "$EVIDENCE"
```

* Do not add `actions/upload-artifact` or `actions/cache` for the evidence
  directory. Anyone who can read a public repository can download its artifacts.
* Do not run this on `pull_request` from forks, or enable shell tracing
  (`set -x`) in these steps.
* The storage commands hide their own output, which may name private paths. Test
  them outside CI first.
* The summary still shows resource types, counts and findings. Use a private
  repository if those are sensitive.
* Storing a review as the next `previous` accepts it as the baseline. If a
  person must see new blockers first, store it only after they approve the job.
