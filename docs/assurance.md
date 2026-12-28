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
  "previous": "march-review.json",
  "history": ["january-review.json", "february-review.json"]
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
| `history` | The private reviews before that one, oldest first. | [Follow a migration over months](#follow-a-migration-over-months) |

Paths are relative to the directory that contains the manifest, not to your
shell. If `--manifest` names a link to a file, that is the link's directory.
Windows removes `link\..` from a path before it follows the link, other systems
follow it first. The evidence always comes from the folder of the manifest that
the system opened.
`~` and variables are not expanded. The report lists whatever you leave out under
"Not supplied". Unknown, repeated or null keys are errors, and so is a listed file
that does not exist. An error names the key and the fix, but never the path.

JSON is the default format and contains every item. Markdown shows at most 20
items per list, HTML 100.

An editor or CI job can check a manifest against
[`assess-manifest-v1.schema.json`](schemas/assess-manifest-v1.schema.json).
[`assess-report-v1.schema.json`](schemas/assess-report-v1.schema.json) describes the
JSON report. Later releases can add properties and codes to the report. Ignore
those that you do not know.

`--format html` writes one page that needs no network. See
[Read it in a browser](#read-it-in-a-browser).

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
| `handed_over` | Information only. Both sides are the same account and region, and exactly one destination state took it over. It needs no pair. If the two scans show different settings for it, that is still `configuration_drift`. A setting that neither scan has is missing evidence, as for a mapped pair. |
| `missing_destination`, `unexpected_destination` | The resource was observed on one side only. |
| `configuration_drift` | A paired resource has a different setting. |
| `unresolved_identity` | Not paired with the other side. Add the pair to `mapping`. A pair keeps it if one of its references leads out of the two inventories, for example from a cluster to a global role. No mapping can settle that. Compare the reference by hand. |
| `review_ownership` | No supplied state owns it. |
| `duplicate_ownership` | Two states or addresses of the same side own it. |
| `cross_state_conflict`, `other_side_owner` | State of the other side owns it, in addition to or instead of its own side. |
| `state_only` | State owns an object that the inventory does not contain. |
| `unknown_ownership`, `ownership_review`, `external` | AWS does not show that the account controls it, or shows that another party does. |
| `unsupported` | [State cannot be matched to it with certainty.](adoption.md#when-state-and-inventory-ids-differ) |
| `manual_migration` | Its state is tainted, deposed or otherwise needs a manual step. |
| `unverified_partition` | A version 1 global inventory does not record its AWS partition. |
| `blocked_dependency`, `cycle` | It depends on a blocked resource, or on itself through others. |
| `missing_dependency`, `inferred_dependency`, `insufficient_discovery`, `configuration_not_observed`, `no_observations`, `state_not_supplied`, `state_out_of_scope`, `policy_unmatched`, `policy_unverified`, `state_no_longer_supplied`, `scan_no_longer_supplied`, `owner_without_lineage` | Evidence is missing. The report explains each one that occurs. |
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

A decision recorded in `policy` never removes a finding. It states an intent, and proves
neither identity nor ownership. Its status decides whether it blocks by itself:

| Decision status | Effect on readiness |
|---|---|
| `active` | None. The decision matches a resource and has not expired. It is listed for a person to confirm, and fails no blocker gate by itself. |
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
but cannot be called resolved. The causes are:

* The resource is missing from the current inventory. It may have been deleted,
  or moved out of the scan.
* The evidence for this finding is incomplete now. For example, the scan of its
  type on either side, or a state that claimed it.
* The inventories are not newer than the previous ones, or a state that owns the
  resource has no lineage. In a handover, that can be a state of the other side.
* An earlier review had a scan or a state that is not listed now.

Otherwise, only the evidence for the finding itself counts. Problems of other
resources do not stop a blocker from being resolved. A finding about a whole side,
such as state for an object that discovery did not observe, needs complete scans and
states of both sides. Check the unconfirmed ones yourself. The blocker gates do not
count them. [Progress over several reviews](#follow-a-migration-over-months) uses the
same rules.

### New and recurring blockers

Findings are matched by resource, reason and detail, not by reason alone. A new
problem on an already blocked resource is therefore a new blocker: for example
drift in another field, another owner or another missing dependency. That
resource then appears under both new and recurring blockers. An owner is one
state address, so renaming the address of a duplicate owner also counts as new.

### At a glance

Markdown and HTML start with short answers. In JSON they are here:

| Question | JSON |
|---|---|
| What does the source still manage? | `plan.now.source_managed` |
| What already has a destination owner? | `plan.now.destination_owned` |
| What is shared? | `plan.now.shared` |
| What blocks retirement of the source? | `plan.retirement_blockers` |
| Which evidence is missing or old? | `explanations` |
| What changed since the previous assessment? | `new_blockers`, `recurring_blockers`, `resolved_blockers`, `unconfirmed_resolutions`, `plan.before` and `plan.ownership_changes` |
| What is still unverified? | `progress.findings` with the state `unverified`, and `progress.disappeared_resources` that are not `proven` |
| What has conflicting owners? | `ownership_conflicts` |
| Which groups have nothing that holds back a review? | `plan.groups` with `review` = `reviewable` |
| Which decisions expire soon? | `decisions` with `expires_soon` |
| Which dependencies cross the boundary? | `plan.verified_boundary_dependencies` and `plan.inferred_boundary_dependencies` |

JSON gives counts. Add `--resources` for one row per source resource under
`plan.resources`, with its status, owner, wave, group and reasons. It also lists the groups
that have nothing left to move, which are otherwise only counted. For 100,000 resources
this can add more than 20 MB. The HTML page always has these rows.

### Follow a migration over months

Keep the private report of every review that matters, for example one a month. List them
in `history`, from the oldest to the newest, with the last one as `previous`:

```sh
terraformer assess --manifest review.json --max-age 24h \
  --private-report april-review.json --format html > april.html
```

The order is yours to give. A review whose scan is older than the one before it is an
error that names its position, also if it is the current one. Reviews without a scan time
prove nothing new, and do not change what the next one must follow. So is one for another account, region or partition. For
several regions or accounts, keep one series for each pair of inventories.

The section "Progress" (`progress` in JSON) then follows every finding from the first
review to this one. A finding is one reason on one resource, or on a whole side:

| State | Meaning |
|---|---|
| `new` | Only this review reports it. |
| `recurring` | Earlier reviews report it too, and nothing showed that it was solved in between. |
| `returned` | It was solved, and is back. |
| `unverified` | It is not reported any more, but the evidence cannot show why. |
| `solved` | Newer and complete evidence no longer shows it. |
| `accepted` | The setting still differs, but `mapping` now expects that. |
| `resource_gone` | A newer and complete scan no longer shows the resource. Nothing shows who removed it. |

`solved` needs all of this: newer scans on both sides than those that last showed the
finding, a complete scan of its type on both sides, no scan or state that is missing since
any earlier review, and no other gap on the same resource. A later gap turns `solved`
back into `unverified`, and `last_confirmed_review` says when it was last proven. Every
state that owns the resource needs a lineage. A finding about a decision needs
at least one decision in `policy`, because an empty list looks like a forgotten file.

A scan or state that any listed review had and this one lacks makes the evidence incomplete,
even if `previous` lacked it too. To clear the gap, list it again. For a workspace that was
retired, list its empty state in one review. A new state that owns the same resources also
explains why the old one is missing.

`resource_gone` needs a scan that can prove it. For some types, AWS or Terraformer never
promises a complete list, for example Lambda aliases, SNS subscriptions, EC2 fleets, target
attachments and S3 bucket settings. When such a resource disappears, it stays `unverified`.
So does one of another account, which may only have stopped sharing it.

"Resources that disappeared" separates those that a complete scan no longer shows from
those that a missing, old or incomplete scan does not show. The second kind may still exist.

When you retire a source resource, its replacement gets the reason
`unexpected_destination`. If the series shows that the source resource existed and is gone,
the finding says so (`source_gone`). That needs a mapping that still names this pair. The
gates still count the finding.

A private report does not say which context scans were empty. If you use only the reports,
with `migration-diff`, such a scan looks missing. `assess` knows better if the manifest
still lists it.

### Before and now

"Before and now" compares the counts with the previous review, but only if both rest on
the same evidence. Otherwise it says "not comparable" for every row (`plan.comparable` is
`false`), and no difference shows progress. The tables below use four words:

| Word | Meaning |
|---|---|
| compared | Differences are real. |
| new | This review knows more than the previous one. Its own result is valid, but the numbers are not compared. |
| incomplete | Evidence is missing now, and the report says which. The numbers are not compared. |
| lost | Something from the previous review is not listed any more, but may still be there. This is `scan_no_longer_supplied` or `state_no_longer_supplied`. The readiness is `incomplete`, no gate passes and no blocker counts as resolved. |

For the scan of one type in one account and region:

| Previous review | This review | Main inventories | Context | Context, only shared resources |
|---|---|---|---|---|
| read | read | compared | compared | compared |
| read | empty | compared | compared | lost |
| read | denied | incomplete | incomplete | lost |
| read | not listed | lost | lost | lost |
| empty | read | compared | new | new |
| empty | empty | compared | compared | compared |
| empty | denied | incomplete | incomplete | incomplete |
| empty | not listed | lost | compared | compared |
| denied | read | new | new | new |
| denied | empty | new | new | new |
| denied | denied | incomplete | incomplete | incomplete |
| denied | not listed | lost | lost | lost |
| not listed | read | new | new | new |
| not listed | empty | new | compared | compared |
| not listed | denied | incomplete | incomplete | incomplete |
| not listed | not listed | compared | compared | compared |

The last column is for a `context` scan that shows only resources that other accounts share
with the scanned one. A private report names the owner of such a resource, not the account
that saw it. If the last one disappears, the review cannot tell that from a missing file.
Check that the resource is no longer shared, then use the new private report as `previous`.

"Denied" includes scans that were read only in part. A private report does not record an
empty `context` scan, so it looks like one that was not listed. A type can move from
`context` to the main inventory, but not the other way.

For a state, by what it held in the previous review:

| This review | sole owner | one of two owners | unseen resource | outside the scan | nothing |
|---|---|---|---|---|---|
| listed, unchanged | compared | compared | compared | compared, but incomplete | compared |
| listed, claim removed | compared | compared | compared | compared | compared |
| not listed | lost | lost | lost | lost | compared |
| not listed, a known state has the claim | lost | lost | lost | lost | compared |
| not listed, a new state has the claim | compared | compared | compared | incomplete | compared |
| not listed, resource gone from a complete scan | compared | compared | lost | lost | compared |

State for resources outside the scan always makes the evidence incomplete. As long as it
stays the same, it does not affect the numbers.

"Unseen" means that the state claims a resource that a complete scan does not show. A
"new state" has a lineage that the previous review did not have. To retire a workspace,
list its empty state in one review and use that review as the next `previous`.

### States without a lineage

Such a state never proves anything across reviews, because nothing shows that it is the
same one as before. If it owned a resource together with, before or after another state,
that resource stays in doubt: its owner is unknown, the limit is `owner_without_lineage`,
and `blockers`, `new-blockers` and `ownership-conflicts` are `not_evaluable`. The doubt ends
when two complete reviews in a row show exactly one owner that has a lineage, and that side
has no state without one in either review. A resource that no scan ever showed cannot meet
this. Confirm it by hand and start a new `history`.

A state without a lineage that is the only owner in every review causes no doubt. It also
never replaces a state that is not listed any more.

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
| `state_no_longer_supplied`, `scan_no_longer_supplied` | An earlier review had a scan or a state that is not listed now. See [Before and now](#before-and-now). |
| `owner_without_lineage` | A state without a lineage touched a conflict or a change of owner. See [States without a lineage](#states-without-a-lineage). |
| `too_many_findings` | One side has more than 100,000 findings that need individual tracking. The review stores their number instead of a partial list. |
| Others, such as `freshness_unverified` or `incomplete_coverage` | The same evidence gaps that `migration-diff` reports. |

With an age limit (the first two rows), no gate can pass, because every gate
reads both sides. A gate that finds a definite problem still fails. No blocker is
confirmed as resolved either. The limits
`state_only_without_coverage` and `unresolved_state_claims` affect only
`ownership-conflicts`. `owner_without_lineage` affects every gate that needs to know the
owner, but not `drift` and `stale-evidence`. Any other limit stops `new-blockers` and `unreviewed-changes` from passing. Evidence
gaps that were already in the previous review do not limit `new-blockers`.

## Plan the order

The report proposes an order for reviewing what still has to move (`plan` in JSON). It
reads the same evidence as the rest of the verdict. It is not an execution plan, and it
never says that applying or deleting anything is harmless.

* **Waves.** Prerequisites come first. A resource waits for the wave of everything that
  it needs. Resources whose replacement has an owner need no wave, and neither do those that
  a destination state took over within the same account and region. The same goes for resources
  that an active decision keeps (any classification except `dual_running` and `manual`)
  or that another party manages.
* **Groups.** No verified dependency leads from one group to another, so different people
  can review them. A prerequisite that several groups need is `shared` and belongs to none.
  The report says what a reviewer of each group finds first, also in what it needs from
  outside: missing evidence, open findings, a need for coordination, or nothing.
* **Sets.** Resources that need each other have no order. They move together.

A dependency is **verified** if AWS reported it with enough detail to identify the other
resource, and **inferred** if it was guessed from an incomplete reference. Only verified
dependencies decide waves, groups and sets. Inferred ones that would change the order are
listed on their own, with the change: something moves to a later wave, or both resources
move together. Confirm them before you rely on the order. The others are only counted by
type. A report lists at most 10,000 and says how many it left out.

A finished database snapshot does not need the database or the snapshot that it was made
from. AWS keeps it when they are deleted, so those links do not count as dependencies.

A **boundary** dependency leads to something that does not move along: a resource on the
other side, one that a decision keeps, one of another owner or from a `context`
inventory, or one that no inventory contains. It also includes the reverse: a resource
of another owner, or from a `context` inventory of either side, that needs a source
resource.

The `stage` numbers in a private report are different. They also count inferred
dependencies and resources that have already moved.

These reasons explain why a resource needs manual coordination or cannot be retired:

| Reason | Meaning |
|---|---|
| `moves_together` | It needs a resource that also needs it. |
| `inferred_prerequisite`, `possibly_needed` | It may need another resource, or be needed by one. |
| `unresolved_prerequisite` | It needs something that no inventory contains. |
| `outside_prerequisite`, `outside_consumer`, `needed_outside` | It depends on something that does not move along, or the reverse. |
| `unclear_owner` | The evidence does not show exactly one source owner. |
| `recorded_decision` | An active decision covers it. |
| `replacement_not_observed` | A scan is incomplete, so the replacement may already exist. Do not create it twice. |
| `no_replacement`, `replacement_not_owned`, `replacement_has_findings` | It has no mapped replacement, or that one lacks a single owner or has blockers. A resource that an active decision keeps needs no replacement. |
| `owned_by_destination` | A destination state claims this very resource. Do not delete it or create it again. |
| `needed_by_source`, `needed_by_destination` | A source or destination resource needs it, even if that one is already replaced. Retire consumers first. |
| `needed_by_kept` | A resource that an active decision keeps needs it, directly or through others. For example, a kept backup needs its key. |

"Before the source can go" (`plan.retirement_conditions`) turns these reasons into a list of
conditions. Each one is met, not met, or unknown because evidence is missing. All of them are
necessary, and none of them permits a deletion.

No scan or state shows some things at all. The report names the ones that matter for the
observed resources (`plan.not_visible`), so that you can ask their owners:

| Code | What nobody can see here |
|---|---|
| `clients` | Which applications still connect to a database, queue, function or other service. |
| `permissions` | What policies, trust conditions and grants allow, and which other accounts rely on that. |
| `data` | Whether both sides hold the same data, objects and recovery points. |
| `encrypted_data` | What else a key encrypts, such as backups and objects. |
| `name_resolution` | Where the registrar and the parent zone point, and which old answers are still cached. |
| `traffic` | Whether traffic still flows, and what is connected outside AWS. |

A resource without such a reason still needs a person to check traffic, data and users.
If `evidence_complete` is `false`, missing evidence can hide more dependencies.

The [walkthroughs](migration-walkthroughs.md) contain tested examples: a move between
accounts, an EKS replacement, a database, a DNS cutover, a shared network, an interrupted
move, a rollback, merged workspaces, a shared database and the retirement of an old account.

## Read it in a browser

```sh
terraformer assess --manifest review.json --max-age 24h --format html > review.html
```

Open the file. It loads nothing from the network and its own policy forbids it. The page
has the same sections as Markdown and two tables that you can search and filter: all
findings with their history, and all resources. Select a resource to see why it is in its
wave, what became of its findings, what it needs and what needs it. The lists of waves and
groups lead to their resources. Everything works with the keyboard. Printing includes the
first 2,000 rows of each table that match the filters.

With 20,000 resources on two sides, 20,000 findings and three reviews, the page has 1.5 MB
and opens in less than a second. `assess` needed 90 MiB of memory and half a second for it.
It keeps at most two reviews in memory, however many `history` lists.

No format contains identities, but each one shows part of your topology between numbered
resources:

* **Markdown** names inferred dependencies that would change the order, sets that move
  together, and counts and types of what crosses the boundary.
* **JSON** has the same without a limit on list length. `--resources` adds what each
  resource waits for and which destination resource replaces it.
* **HTML** also has every dependency.

Treat all three as internal if your topology is sensitive. That includes job summaries.

## Fail a build

Without `--fail-on`, a completed assessment exits 0 whatever it finds. Invalid
input or a failed write exits 1. Pass a comma-separated list of gates to exit 7
unless all of them pass. The full report is still printed.

| Gate | Fails on |
|---|---|
| `blockers` | Any blocker. An active decision is not one, but it does not clear the other findings of its resource either. A kept resource without a pair still fails this gate. |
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
`previous` next time. On Linux and macOS, only its owner can access the file. On
Windows it inherits the permissions of its folder, so use a private folder. It
never overwrites another file. It is written when a gate fails, but removed if
the command fails. It contains account IDs, resource IDs and fingerprints. Never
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

| Goal | Workflow |
|---|---|
| Check reviewed changes to mappings and decisions. **Start here.** | [Assess reviewed changes](#assess-reviewed-changes) |
| Look at a migration once | [Assess on demand](#assess-on-demand) |
| Notice new problems, old evidence and lapsing decisions | [Reassess on a schedule](#reassess-on-a-schedule) |
| Notice any difference from an approved state | [Compare with a trusted baseline](#compare-with-a-trusted-baseline) |
| Stop a cutover | [Block a cutover](#block-a-cutover) |
| Get a verdict before merge, in a private repository | [Review a pull request](#review-a-pull-request) |

### Protect the credentials first

Every workflow gets its credentials from an
[environment](https://docs.github.com/actions/reference/workflows-and-actions/deployments-and-environments).
An environment without limits protects nothing: anyone who can push a branch can add
a workflow that names it and send the evidence elsewhere. Before you store a
credential:

1. Create `migration-review` for the private storage, `production` for the cutover,
   and `migration-pull-request` if you use that workflow.
2. In **each** of them, set "Deployment branches and tags" to "Selected branches and
   tags" and add only your default branch. "Protected branches only" allows every
   branch while none is protected.
3. Require a reviewed pull request for every change to the default branch. Whoever can
   change it can change these workflows.
4. Add required reviewers to `production` and `migration-pull-request` if you can. Do
   not add them to `migration-review`, or scheduled runs wait for an approval.

A private repository needs GitHub Pro, Team or Enterprise for step 2, and Enterprise
for required reviewers. Without step 2, do not give these workflows access to private
evidence. Without required reviewers, whoever starts the cutover is the only approval.

### Adapt a workflow

Replace:

* the all-zero `ref` with the full Terraformer commit that you reviewed;
* `main` with your default branch;
* `./your-private-download` and `./your-private-upload` with commands for your own
  private storage. The download fills the directory with a manifest named
  `review.json` and the files that it lists.

A decisions file needs at least one decision. If you have none, delete
`decisions.json` from each file list and replace `.policy = "decisions.json"` with
`del(.policy)`.

These rules apply to all workflows:

* Whoever can write to the private storage can forge the inventories, states and
  manifest, and no workflow notices. In the on-demand and scheduled workflows they can
  also replace the mapping, the decisions and the previous review. Limit who can.
* Only the redacted Markdown leaves the runner, in the job summary. It still shows
  resource types, counts, findings and some dependencies between numbered resources. Use
  a private repository if those are sensitive.
* Never pass the evidence directory to `actions/upload-artifact` or `actions/cache`,
  post the private report as a comment, or enable shell tracing (`set -x`). Anyone
  who can read a public repository can download its artifacts.
* The storage commands hide their own output, which may name private paths. Test
  them outside CI first.
* Each job creates its own evidence directory in the runner's temporary directory and
  removes only that one.

### Assess reviewed changes

Keep the mapping and the decisions in `migration/` of a private repository, as
`pairs.json` and `decisions.json`. Both contain account and resource IDs. Keep the
inventories and states in private storage. This workflow runs after a change is merged,
so it reads only content that someone reviewed:

```yaml
name: Migration review
on:
  push:
    branches: [main]
    paths:
      - migration/pairs.json
      - migration/decisions.json
  workflow_dispatch:
permissions:
  contents: read
concurrency: migration-review
jobs:
  assess:
    runs-on: ubuntu-latest
    timeout-minutes: 15
    environment: migration-review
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
          path: reviewed
          persist-credentials: false
      - name: Fetch private evidence
        run: |
          umask 077
          EVIDENCE=$(mktemp -d "$RUNNER_TEMP/migration-evidence.XXXXXX")
          echo "EVIDENCE=$EVIDENCE" >> "$GITHUB_ENV"
          ./your-private-download "$EVIDENCE" > /dev/null 2>&1
          # A stored link could redirect a later write to the tool itself.
          if [[ -n $(find "$EVIDENCE" ! -type f ! -type d) ]]; then
            echo '::error::The stored evidence must be regular files.'
            exit 1
          fi
      - name: Take the two files as data
        run: |
          umask 077
          for file in pairs.json decisions.json; do
            # A link could name another file on the runner.
            if [[ -L reviewed/migration || -L reviewed/migration/$file || ! -f reviewed/migration/$file ]]; then
              echo "::error::migration/$file must be a regular file."
              exit 1
            fi
            cp "reviewed/migration/$file" "$EVIDENCE/$file"
          done
          rm -rf reviewed
          # Assess exactly these files, whatever the stored manifest says.
          jq '.mapping = "pairs.json" | .policy = "decisions.json"' \
            "$EVIDENCE/review.json" > "$EVIDENCE/checked.json"
      - name: Assess
        run: |
          "$RUNNER_TEMP/terraformer-review" assess --manifest "$EVIDENCE/checked.json" \
            --max-age 72h --fail-on ownership-conflicts,incomplete-evidence \
            --format markdown >> "$GITHUB_STEP_SUMMARY"
      - name: Remove private evidence
        if: ${{ always() && env.EVIDENCE != '' }}
        run: rm -rf "$EVIDENCE"
```

A failed run means that the merged files need a correction. It cannot undo the merge.
A commit message with `[skip ci]` or a similar instruction stops this workflow. No run
means not assessed: start it by hand.

When you review the pull request, read its diff. A changed pair or `expected` rule can
hide drift, which then appears only as `expected_difference` in the counts. Renewing an
expired decision clears its blocker. A new decision hides nothing.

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
          EVIDENCE=$(mktemp -d "$RUNNER_TEMP/migration-evidence.XXXXXX")
          echo "EVIDENCE=$EVIDENCE" >> "$GITHUB_ENV"
          ./your-private-download "$EVIDENCE" > /dev/null 2>&1
          # A stored link could redirect a later write to the tool itself.
          if [[ -n $(find "$EVIDENCE" ! -type f ! -type d) ]]; then
            echo '::error::The stored evidence must be regular files.'
            exit 1
          fi
      - name: Assess
        run: |
          "$RUNNER_TEMP/terraformer-review" assess --manifest "$EVIDENCE/review.json" \
            --max-age 24h --format markdown >> "$GITHUB_STEP_SUMMARY"
      - name: Remove private evidence
        if: ${{ always() && env.EVIDENCE != '' }}
        run: rm -rf "$EVIDENCE"
```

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
          EVIDENCE=$(mktemp -d "$RUNNER_TEMP/migration-evidence.XXXXXX")
          echo "EVIDENCE=$EVIDENCE" >> "$GITHUB_ENV"
          ./your-private-download "$EVIDENCE" > /dev/null 2>&1
          # A stored link could redirect a later write to the tool itself.
          if [[ -n $(find "$EVIDENCE" ! -type f ! -type d) ]]; then
            echo '::error::The stored evidence must be regular files.'
            exit 1
          fi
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
        if: ${{ always() && env.EVIDENCE != '' }}
        run: rm -rf "$EVIDENCE"
```

Have the upload replace the file that the manifest lists as `previous`. For the first
run, leave out that key and the `new-blockers` gate. Each stored review becomes the next
baseline, so a new blocker fails one run and recurs quietly after that. Decisions that
lapse within 14 days appear in the summary but do not fail the job. Nobody approves
these baselines. Do not base a cutover on this result.

### Compare with a trusted baseline

Use this when a person approved one state of the migration and any later difference
needs attention. Put three files in private storage: the private report of the approved
run as `baseline.json`, and the mapping and decisions that it used as `pairs.json` and
`decisions.json`. In that directory, run:

```sh
sha256sum baseline.json pairs.json decisions.json | sha256sum
```

Save the 64 characters that it prints, without the ` -`, as the secret
`MIGRATION_APPROVED_SHA256` of the `migration-review` environment. Someone who can only
write to the storage then cannot replace any of the three files unnoticed. They can
still forge the current inventories, states and manifest.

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
          EVIDENCE=$(mktemp -d "$RUNNER_TEMP/migration-evidence.XXXXXX")
          echo "EVIDENCE=$EVIDENCE" >> "$GITHUB_ENV"
          ./your-private-download "$EVIDENCE" > /dev/null 2>&1
          # A stored link could redirect a later write to the tool itself.
          if [[ -n $(find "$EVIDENCE" ! -type f ! -type d) ]]; then
            echo '::error::The stored evidence must be regular files.'
            exit 1
          fi
      - name: Check the approved files
        env:
          APPROVED_SHA256: ${{ secrets.MIGRATION_APPROVED_SHA256 }}
        run: |
          umask 077
          cd "$EVIDENCE"
          if [[ $(sha256sum baseline.json pairs.json decisions.json | sha256sum) != "$APPROVED_SHA256  -" ]]; then
            echo '::error::The stored baseline, mapping and decisions are not the approved ones.'
            exit 1
          fi
          # Use exactly these files, whatever the stored manifest says.
          jq '.previous = "baseline.json" | .mapping = "pairs.json" | .policy = "decisions.json"' \
            review.json > checked.json
      - name: Assess
        run: |
          "$RUNNER_TEMP/terraformer-review" assess --manifest "$EVIDENCE/checked.json" \
            --max-age 24h --fail-on unreviewed-changes \
            --format markdown >> "$GITHUB_STEP_SUMMARY"
      - name: Remove private evidence
        if: ${{ always() && env.EVIDENCE != '' }}
        run: rm -rf "$EVIDENCE"
```

The job never updates the baseline. After a person accepts a difference, or changes the
mapping or a decision, replace the files and the secret together. Both inventories must
be newer than those in the baseline.

### Block a cutover

The second job runs only if the first passes. The first fails on a blocker that the
approved baseline does not have, and on any resource with conflicting owners:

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
    outputs:
      checked: ${{ steps.assess.outputs.checked }}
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
          EVIDENCE=$(mktemp -d "$RUNNER_TEMP/migration-evidence.XXXXXX")
          echo "EVIDENCE=$EVIDENCE" >> "$GITHUB_ENV"
          ./your-private-download "$EVIDENCE" > /dev/null 2>&1
          # A stored link could redirect a later write to the tool itself.
          if [[ -n $(find "$EVIDENCE" ! -type f ! -type d) ]]; then
            echo '::error::The stored evidence must be regular files.'
            exit 1
          fi
      - name: Check the approved files
        env:
          APPROVED_SHA256: ${{ secrets.MIGRATION_APPROVED_SHA256 }}
        run: |
          umask 077
          cd "$EVIDENCE"
          if [[ $(sha256sum baseline.json pairs.json decisions.json | sha256sum) != "$APPROVED_SHA256  -" ]]; then
            echo '::error::The stored baseline, mapping and decisions are not the approved ones.'
            exit 1
          fi
          # Use exactly these files, whatever the stored manifest says.
          jq '.previous = "baseline.json" | .mapping = "pairs.json" | .policy = "decisions.json"' \
            review.json > checked.json
      - name: Assess
        id: assess
        run: |
          # The next job measures from here, before the evidence is read.
          echo "checked=$(date +%s)" >> "$GITHUB_OUTPUT"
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
        if: ${{ always() && env.EVIDENCE != '' }}
        run: rm -rf "$EVIDENCE"
  cutover:
    needs: assess
    runs-on: ubuntu-latest
    timeout-minutes: 15
    environment: production
    steps:
      - name: Check the age of the assessment
        env:
          CHECKED: ${{ needs.assess.outputs.checked }}
        run: |
          if [[ ! $CHECKED =~ ^[0-9]+$ ]] || (( $(date +%s) - CHECKED > 3600 )); then
            echo '::error::The assessment is missing or more than an hour old. Start a new run.'
            exit 1
          fi
      - name: Cut over
        run: echo 'Replace this step with your own cutover.'
```

Keep the age check as the first step of whichever job acts. An approval can take up to
30 days, and "Re-run failed jobs" reuses the old verdict. With these limits, a cutover
starts at most 5 hours after the inventories were completed. If it stops partway, scan
both sides again and start a new run.

A passed gate does not authorize the cutover. The approver must read the summary first.

### Review a pull request

Use this only in a private repository, and only if you need a verdict before merge.
Otherwise [assess reviewed changes](#assess-reviewed-changes) does the same work without
reading anything unreviewed. GitHub blocks `pull_request_target` in public repositories
by default. The files are laid out as for that workflow.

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
    runs-on: ubuntu-latest
    timeout-minutes: 15
    environment: migration-pull-request
    steps:
      - name: Reject forks and public repositories
        if: ${{ !github.event.repository.private || github.event.pull_request.head.repo.full_name != github.repository }}
        run: |
          echo '::error::This check assesses only branches of a private repository.'
          exit 1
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
          EVIDENCE=$(mktemp -d "$RUNNER_TEMP/migration-evidence.XXXXXX")
          echo "EVIDENCE=$EVIDENCE" >> "$GITHUB_ENV"
          ./your-private-download "$EVIDENCE" > /dev/null 2>&1
          # A stored link could redirect a later write to the tool itself.
          if [[ -n $(find "$EVIDENCE" ! -type f ! -type d) ]]; then
            echo '::error::The stored evidence must be regular files.'
            exit 1
          fi
      - name: Take the two files as data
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
          # Assess exactly these files, whatever the stored manifest says.
          jq '.mapping = "pairs.json" | .policy = "decisions.json"' \
            "$EVIDENCE/review.json" > "$EVIDENCE/checked.json"
      - name: Assess
        run: |
          "$RUNNER_TEMP/terraformer-review" assess --manifest "$EVIDENCE/checked.json" \
            --max-age 72h --fail-on ownership-conflicts,incomplete-evidence \
            --format markdown >> "$GITHUB_STEP_SUMMARY"
      - name: Remove private evidence
        if: ${{ always() && env.EVIDENCE != '' }}
        run: rm -rf "$EVIDENCE"
```

These people can still influence the verdict:

* **The author of the pull request.** A changed pair or `expected` rule can hide drift;
  it appears only as `expected_difference` in the counts. Renewing an expired decision
  clears its blocker; it is listed under "Recorded decisions". A passing check does not
  replace reading the diff of both files.
* **Whoever can write to the private storage**, through the inventories, states and
  manifest.
* **Whoever can change the default branch or the environment**, through this workflow
  and its credentials.

The author cannot change the steps, because `pull_request_target` takes the workflow
from the default branch. That is only sound because no step runs anything from
`proposed`. Never add a build, a script or an action from that directory. An approval
of the environment covers one commit. A new push starts another run.

Think before you make this a required check:

* Remove `paths` first. With it, a pull request that changes neither file never starts
  the workflow, and its required check stays pending. GitHub also ignores a match that is
  not among the first 3,000 changed files.
* Never move the first step into an `if:` of the job. GitHub reports a skipped job as
  successful, so a fork would pass without an assessment.
