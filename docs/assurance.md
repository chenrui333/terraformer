# Check a migration review in CI

`terraformer assess` runs the two-sided [migration review](migration-review.md)
from files you already collected, optionally compares it with your previous
private review, and prints a redacted verdict. It needs no network, credentials
or provider plugins, and changes nothing. A verdict helps a person decide what
to look at next. It never authorizes a migration, deletion or state change.

## Start with two inventories

Scan both accounts once with read-only credentials. Only this step contacts AWS.
Use a [standard or AWS build](migration-review.md#choose-a-binary) for it, and
your own profiles, regions and [types](inventory.md):

```sh
umask 077
terraformer inventory aws --profile old --region us-east-1 --types aws_vpc,aws_subnet --snapshot-version 2 > east.json
terraformer inventory aws --profile new --region us-west-2 --types aws_vpc,aws_subnet --snapshot-version 2 > west.json
```

Save this as `review.json` in the same directory:

```json
{
  "version": 1,
  "source": {"inventory": "east.json"},
  "destination": {"inventory": "west.json"}
}
```

```sh
terraformer assess --manifest review.json --max-age 24h --format markdown
```

The first verdict is `incomplete`. Its section "Missing, old or lapsing evidence"
says what to add next. Everything after the scan also works with the small
[`terraformer-review`](migration-review.md#choose-a-binary) build, which has no
cloud access.

## List the evidence

A manifest with every key looks like this:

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

| Key | What it is | How to get it |
|---|---|---|
| `inventory` | What exists on one side. The only required file. | `terraformer inventory aws --snapshot-version 2` |
| `states` | Who owns it. List every workspace once. | `terraform state pull > app.tfstate` in each workspace |
| `bindings` | Account and region of a state: `1:aws:ACCOUNT:REGION` for the first one. | Write one entry for each state that uses a single account and region. |
| `workspaces` | The same for states with several providers, used instead of `bindings`. | [Write a workspaces file](adoption.md#reusing-reviewed-workspace-bindings) |
| `context` | More inventories that only supply dependencies. | For example, a scan with `--region global --types aws_iam_role` |
| `mapping` | Which source resource became which destination resource. | [Write a pairs file](comparison.md#identify-counterparts) |
| `policy` | Exceptions that a person decided, such as running both sides. | [Write a decisions file](migration-review.md#record-retention-and-exclusions) |
| `previous` | The last private review, for telling new blockers from old ones. | [Keep the private report](#keep-the-private-report) |

Paths are relative to the directory that contains the manifest, not to your
shell. If `--manifest` names a link to a file, that is the link's directory.
`~` and variables are not expanded. The report lists whatever you leave out under
"Not supplied". Unknown, repeated or null keys are errors, and so is a listed file
that does not exist. An error names the key and the fix, but never the path.

JSON is the default format and contains every item. Markdown shows at most 20
items per list.

An editor or CI job can check a manifest against
[`assess-manifest-v1.schema.json`](schemas/assess-manifest-v1.schema.json).
[`assess-report-v1.schema.json`](schemas/assess-report-v1.schema.json) describes the
JSON report. Later releases can add properties and codes to the report. Ignore
those that you do not know.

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

### Find the resource behind a number

The report shows a type and a node number, never an identity. Write a private report
in the same run and look the number up there, for example source node 1:

```sh
umask 077
terraformer assess --manifest review.json --max-age 24h \
  --private-report current-review.json --format markdown
jq -r '.nodes[] | select(.number == 1) | .key' current-review.json
```

Use `.destination.nodes[]` for a destination node. Node numbers belong to one side
of one run. Never match numbers between runs.

### Reasons

| Reason | Meaning |
|---|---|
| `managed`, `shared`, `expected_difference`, `context_only`, `ready_for_review` | Information only. It has one owner, several dependents, a difference that `mapping` expects, or comes from `context`. |
| `missing_destination`, `unexpected_destination` | The resource was observed on one side only. |
| `configuration_drift` | A paired resource has a different setting. |
| `unresolved_identity` | Not paired with the other side. Add the pair to `mapping`. |
| `review_ownership` | No supplied state owns it. |
| `duplicate_ownership` | Two states or addresses of the same side own it. |
| `cross_state_conflict`, `other_side_owner` | State of the other side owns it, in addition to or instead of its own side. |
| `state_only` | State owns an object that the inventory does not contain. |
| `unknown_ownership`, `ownership_review`, `external` | AWS does not show that the account controls it, or shows that another party does. |
| `unsupported` | [State cannot be matched to it with certainty.](adoption.md#when-state-and-inventory-ids-differ) |
| `manual_migration` | Its state is tainted, deposed or otherwise needs a manual step. |
| `unverified_partition` | A version 1 global inventory does not record its AWS partition. |
| `blocked_dependency`, `cycle` | It depends on a blocked resource, or on itself through others. |
| `missing_dependency`, `inferred_dependency`, `insufficient_discovery`, `configuration_not_observed`, `no_observations`, `state_not_supplied`, `state_out_of_scope`, `policy_unmatched`, `policy_unverified` | Evidence is missing. The report explains each one that occurs. |
| `policy_active`, `policy_expired`, `policy_ambiguous` | A recorded decision applies. See below. |

### Missing or old evidence

The section "Missing, old or lapsing evidence" (`explanations` in JSON) says in
plain words what is missing and what to do. Three results are easy to misread:

* **No state** means unknown ownership, not unmanaged resources.
* **A type that was not fully scanned** can hide resources. Their absence from the
  report proves nothing.
* **Without `--max-age`**, old evidence looks the same as new. The report only says
  that the age was not checked.

### Policy decisions

A decision recorded in `policy` never removes a finding. Its status decides
whether it blocks by itself:

| Decision status | Effect on readiness |
|---|---|
| `active` | None. The decision matches a resource and has not expired. It is listed for a person to confirm, and the blocker gates pass. |
| `expired`, `ambiguous` | `blocked` |
| `unmatched`, `unverified` | `incomplete` |

A decision is valid through its `expires` date, in UTC. One that lapses within 14
days is marked "expires within 14 days" (`"expires_soon": true`) and explained. This
is only a notice: it fails no gate and does not change readiness. The report never
shows the date.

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

Pick one workflow, copy it, and replace:

* the all-zero `ref` with the full Terraformer commit that you reviewed;
* `./your-private-download` and `./your-private-upload` with commands for your own
  private storage. The download fills the directory with a manifest named
  `review.json` and the files that it lists;
* `migration-review` with a [protected environment](https://docs.github.com/actions/deployment/targeting-different-environments/using-environments-for-deployment)
  that holds the credentials for that storage.

| Goal | Workflow |
|---|---|
| Look at a migration once | [Assess on demand](#assess-on-demand) |
| Check changes to mappings and decisions | [Review a pull request](#review-a-pull-request) |
| Notice new problems, old evidence and lapsing decisions | [Reassess on a schedule](#reassess-on-a-schedule) |
| Notice any difference from an approved state | [Compare with a trusted baseline](#compare-with-a-trusted-baseline) |
| Stop a cutover | [Block a cutover](#block-a-cutover) |

These rules apply to all of them:

* Only the redacted Markdown leaves the runner, in the job summary. It still shows
  resource types, counts and findings. Use a private repository if those are
  sensitive.
* Never pass the evidence directory to `actions/upload-artifact` or `actions/cache`,
  post the private report as a comment, or enable shell tracing (`set -x`). Anyone
  who can read a public repository can download its artifacts.
* The storage commands hide their own output, which may name private paths. Test
  them outside CI first.
* On a self-hosted runner, `mkdir` fails if another job left the directory behind.
  Remove it by hand once you know why.

### Assess on demand

This prints the verdict and fails only if the assessment cannot be completed. The
"Assess" step needs neither network nor credentials.

```yaml
name: Migration assessment
on:
  workflow_dispatch:
permissions:
  contents: read
jobs:
  assess:
    runs-on: ubuntu-latest
    timeout-minutes: 15
    environment: migration-review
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
          cache: false
      - name: Build the offline review tool
        run: CGO_ENABLED=0 go build -o "$RUNNER_TEMP/terraformer-review" ./cmd/review
      - name: Fetch private evidence
        run: |
          umask 077
          mkdir "$EVIDENCE"
          ./your-private-download "$EVIDENCE" > /dev/null 2>&1
      - name: Assess
        run: |
          "$RUNNER_TEMP/terraformer-review" assess --manifest "$EVIDENCE/review.json" \
            --max-age 24h --format markdown >> "$GITHUB_STEP_SUMMARY"
      - name: Remove private evidence
        if: always()
        run: rm -rf "$EVIDENCE"
```

### Review a pull request

Keep the mapping and the decisions in `migration/` of a private repository, and the
inventories and states in private storage. The manifest there lists `pairs.json` and
`decisions.json`. This job replaces those two files with the proposed ones:

```yaml
name: Migration pull request
on:
  pull_request_target:
    paths:
      - migration/pairs.json
      - migration/decisions.json
permissions:
  contents: read
concurrency:
  group: migration-pull-request-${{ github.event.pull_request.number }}
  cancel-in-progress: true
jobs:
  assess:
    # Pull requests from forks never reach the private evidence.
    if: github.event.pull_request.head.repo.full_name == github.repository
    runs-on: ubuntu-latest
    timeout-minutes: 15
    environment: migration-review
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
          cache: false
      - name: Build the offline review tool
        run: CGO_ENABLED=0 go build -o "$RUNNER_TEMP/terraformer-review" ./cmd/review
      - uses: actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1 # v7.0.1
        with:
          ref: ${{ github.event.pull_request.head.sha }}
          path: proposed
          persist-credentials: false
      - name: Fetch private evidence
        run: |
          umask 077
          mkdir "$EVIDENCE"
          ./your-private-download "$EVIDENCE" > /dev/null 2>&1
      - name: Take two proposed files as data
        run: |
          umask 077
          for file in pairs.json decisions.json; do
            # A link could name another file on the runner.
            if [[ -L proposed/migration || -L proposed/migration/$file || ! -f proposed/migration/$file ]]; then
              echo "::error::migration/$file must be a regular file."
              exit 1
            fi
            cp "proposed/migration/$file" "$EVIDENCE/$file"
          done
          rm -rf proposed
      - name: Assess
        run: |
          "$RUNNER_TEMP/terraformer-review" assess --manifest "$EVIDENCE/review.json" \
            --max-age 72h --fail-on ownership-conflicts,incomplete-evidence \
            --format markdown >> "$GITHUB_STEP_SUMMARY"
      - name: Remove private evidence
        if: always()
        run: rm -rf "$EVIDENCE"
```

Everything in the pull request is untrusted:

* `pull_request_target` takes the workflow from the default branch, so a pull request
  cannot change these steps. That is only sound because no step runs anything from
  `proposed`. Never add a build, a script or an action from that directory.
* The manifest does not come from the pull request. It could list any file on the
  runner.
* Limit the environment to the default branch and require reviewers. Otherwise anyone
  who can push a branch could add a workflow that uses its credentials. An approval
  covers one commit; a new push starts another run.
* A proposed decision can clear a blocker. Read "Recorded decisions" in the summary,
  not only the result.

### Reassess on a schedule

A separate job with read-only AWS credentials should refresh the inventories and
states in private storage first. This one compares them with the last run:

```yaml
name: Scheduled migration assessment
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
    timeout-minutes: 15
    environment: migration-review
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
          cache: false
      - name: Build the offline review tool
        run: CGO_ENABLED=0 go build -o "$RUNNER_TEMP/terraformer-review" ./cmd/review
      - name: Fetch private evidence
        run: |
          umask 077
          mkdir "$EVIDENCE"
          ./your-private-download "$EVIDENCE" > /dev/null 2>&1
      - name: Assess
        id: assess
        run: |
          status=0
          "$RUNNER_TEMP/terraformer-review" assess --manifest "$EVIDENCE/review.json" \
            --max-age 24h --private-report "$EVIDENCE/current-review.json" \
            --fail-on new-blockers,stale-evidence \
            --format markdown >> "$GITHUB_STEP_SUMMARY" || status=$?
          # Only a completed assessment wrote this file: 0 passed, 7 failed a gate.
          if [[ $status == 0 || $status == 7 ]]; then
            echo 'complete=true' >> "$GITHUB_OUTPUT"
          fi
          exit "$status"
      - name: Store the private review for next time
        if: ${{ !cancelled() && steps.assess.outputs.complete == 'true' }}
        run: |
          ./your-private-upload "$EVIDENCE/current-review.json" > /dev/null 2>&1
      - name: Remove private evidence
        if: always()
        run: rm -rf "$EVIDENCE"
```

Have the upload replace the file that the manifest lists as `previous`. For the first
run, leave out that key and the `new-blockers` gate. Each stored review becomes the next
baseline, so a new blocker fails one run and recurs quietly after that. Decisions that
lapse within 14 days appear in the summary but do not fail the job.

### Compare with a trusted baseline

Use this when a person approved one state of the migration and any later difference
needs attention. Save the private report of the approved run as `baseline.json` in
private storage. Store the output of `sha256sum < baseline.json`, without the trailing
` -`, as the environment secret `MIGRATION_BASELINE_SHA256`. Someone who can only
write to the storage then cannot change what counts as approved.

```yaml
name: Migration baseline
on:
  workflow_dispatch:
  schedule:
    - cron: '0 7 * * 1-5'
permissions:
  contents: read
concurrency: migration-baseline
jobs:
  assess:
    runs-on: ubuntu-latest
    timeout-minutes: 15
    environment: migration-review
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
          cache: false
      - name: Build the offline review tool
        run: CGO_ENABLED=0 go build -o "$RUNNER_TEMP/terraformer-review" ./cmd/review
      - name: Fetch private evidence
        run: |
          umask 077
          mkdir "$EVIDENCE"
          ./your-private-download "$EVIDENCE" > /dev/null 2>&1
      - name: Check the baseline
        env:
          BASELINE_SHA256: ${{ secrets.MIGRATION_BASELINE_SHA256 }}
        run: |
          umask 077
          if [[ $(sha256sum < "$EVIDENCE/baseline.json") != "$BASELINE_SHA256  -" ]]; then
            echo '::error::The stored baseline is not the approved one.'
            exit 1
          fi
          # Compare with this file, whatever the stored manifest says.
          jq '.previous = "baseline.json"' "$EVIDENCE/review.json" > "$EVIDENCE/checked.json"
      - name: Assess
        run: |
          "$RUNNER_TEMP/terraformer-review" assess --manifest "$EVIDENCE/checked.json" \
            --max-age 24h --fail-on unreviewed-changes \
            --format markdown >> "$GITHUB_STEP_SUMMARY"
      - name: Remove private evidence
        if: always()
        run: rm -rf "$EVIDENCE"
```

The job never updates the baseline. After a person accepts a difference, replace the
file and the secret together. Both inventories must be newer than those in the baseline.

### Block a cutover

The second job runs only if the first passes. It fails on a blocker that the approved
baseline does not have, and on any resource with conflicting owners:

```yaml
name: Migration cutover
on:
  workflow_dispatch:
permissions:
  contents: read
concurrency: migration-cutover
jobs:
  assess:
    runs-on: ubuntu-latest
    timeout-minutes: 15
    environment: migration-review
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
          cache: false
      - name: Build the offline review tool
        run: CGO_ENABLED=0 go build -o "$RUNNER_TEMP/terraformer-review" ./cmd/review
      - name: Fetch private evidence
        run: |
          umask 077
          mkdir "$EVIDENCE"
          ./your-private-download "$EVIDENCE" > /dev/null 2>&1
      - name: Check the baseline
        env:
          BASELINE_SHA256: ${{ secrets.MIGRATION_BASELINE_SHA256 }}
        run: |
          umask 077
          if [[ $(sha256sum < "$EVIDENCE/baseline.json") != "$BASELINE_SHA256  -" ]]; then
            echo '::error::The stored baseline is not the approved one.'
            exit 1
          fi
          # Compare with this file, whatever the stored manifest says.
          jq '.previous = "baseline.json"' "$EVIDENCE/review.json" > "$EVIDENCE/checked.json"
      - name: Assess
        run: |
          status=0
          "$RUNNER_TEMP/terraformer-review" assess --manifest "$EVIDENCE/checked.json" \
            --max-age 4h --fail-on new-blockers,ownership-conflicts \
            --format markdown >> "$GITHUB_STEP_SUMMARY" || status=$?
          case $status in
            0) ;;
            7) echo '::error::A gate did not pass. Read the job summary.' ;;
            *) echo '::error::The assessment did not complete, so no gate was checked.' ;;
          esac
          exit "$status"
      - name: Remove private evidence
        if: always()
        run: rm -rf "$EVIDENCE"
  cutover:
    needs: assess
    runs-on: ubuntu-latest
    environment: production
    steps:
      - run: echo 'Replace this step with your own cutover.'
```

A passed gate does not authorize the cutover. Require reviewers on the `production`
environment, so that a person reads the summary first.
