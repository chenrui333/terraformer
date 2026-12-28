# Walk through successive migration captures

Use these rehearsals after reading [how a migration review works](migration-review.md). Each one follows a synthetic move from account 111111111111 to 222222222222 over several captures. Nothing here contacts AWS, reads a backend, changes state or switches traffic. The CLI regression runs every command on this page in order and checks the exit codes shown.

You need a checkout, bash, Python 3.9+ and a compiled `terraformer` on `PATH`. The [review-only build](migration-review.md#choose-a-binary) works too if you name or link it `terraformer`.

## Write the captures

From the repository root:

```sh
umask 077
checkout=$PWD
captures=$(mktemp -d)
python3 -B tests/cli/migrations/captures/run.py --write "$captures"
cd "$captures"
```

Each scenario has one numbered folder per capture. A folder holds a version 2 inventory, the workspace states and their reviewed bindings for each side, plus the mapping. Some also have a dependency-only context inventory or a policy. The [scenario files](../tests/cli/migrations/captures/) list the expected blockers for every capture.

A complete two-sided command looks like this. Expect exit **3**:

```sh
terraformer migration-review --mapping network/1-survey/mapping.json \
  --source network/1-survey/source.json --workspaces network/1-survey/source-workspaces.json \
  --state network/1-survey/source-state-1.json --state network/1-survey/source-state-2.json \
  --destination network/1-survey/destination.json \
  --destination-workspaces network/1-survey/destination-workspaces.json \
  --destination-state network/1-survey/destination-state-1.json \
  --destination-state network/1-survey/destination-state-2.json \
  --format markdown --detailed-exitcode
```

Define two helpers for the rest of the page. `review` collects the files in one folder. `progress` compares two captures using private, identity-bearing reviews that stay in those folders:

```sh
review() {
  local folder=$1 side flag file
  shift
  local args=(--mapping "$folder/mapping.json" --detailed-exitcode)
  for side in source destination; do
    flag=--
    if [ "$side" = destination ]; then flag=--destination-; fi
    args+=("--$side" "$folder/$side.json" "${flag}workspaces" "$folder/$side-workspaces.json")
    for file in "$folder/$side"-state-*.json; do args+=("${flag}state" "$file"); done
    for file in "$folder/$side"-context-*.json; do
      if [ -e "$file" ]; then args+=("${flag}context" "$file"); fi
    done
  done
  if [ -e "$folder/policy.json" ]; then args+=(--policy "$folder/policy.json"); fi
  terraformer migration-review "${args[@]}" "$@"
}
progress() {
  review "$1" --show-identities > "$1/review.json"
  review "$2" --show-identities > "$2/review.json"
  terraformer migration-diff --before "$1/review.json" --after "$2/review.json" --detailed-exitcode
}
```

Every report printed to the terminal below is redacted. The inventories, states and saved `review.json` files are not. Read the review and the diff separately: a diff exit of 0 means that nothing changed, not that nothing is blocked.

## Plan a move between accounts

`account-move/` moves a small application with [`assess`](assurance.md#plan-the-order), which proposes an order for reviewing what still has to move. Every folder has a manifest for it. Expect exit **0**:

```sh
terraformer assess --manifest account-move/1-survey/assess.json --format markdown
```

Read "Candidate waves" first. The database waits for its key, so it is in wave 2. It may also need the security group. RDS reports only the ID of that group, so the dependency is inferred. It did not decide the wave. Here it would not change it either, so it is only counted under "Other inferred dependencies". The two queues use each other as dead-letter queue and move together.

After the last wave nothing remains to move, but "What holds back retirement" is not empty. A person decided to run both databases, and the database still needs its key and network in the old account. Expect exit **0**:

```sh
terraformer assess --manifest account-move/3-both-running/assess.json --format markdown
```

In the last capture, a private zone of the new account is still attached to the old VPC. The zone is global, so a `context` inventory of the destination shows it. The VPC gets the reason `needed_outside`, and the dependency is listed across the boundary. Expect exit **0**:

```sh
terraformer assess --manifest account-move/4-zone-still-attached/assess.json --format markdown
```

## Replace an EKS cluster

`eks/` replaces a cluster, its node group, an add-on and a target group. The cluster comes before everything that runs in it. IAM roles are global, so they come from a `context` inventory and are listed as dependencies across the boundary. Check that each role exists in the new account first. Expect exit **0**:

```sh
terraformer assess --manifest eks/1-blue-only/assess.json --format markdown
```

Compare the last two captures in a browser. "Before and now" shows the progress, and the table of resources can be filtered by blockers that are new. Expect exit **0**:

```sh
terraformer assess --manifest eks/2-green-ready/assess.json --private-report eks/green-ready.json > eks/verdict.json
sed 's|"version": 1,|"version": 1, "previous": "../green-ready.json",|' \
  eks/3-green-serving/assess.json > eks/3-green-serving/compared.json
terraformer assess --manifest eks/3-green-serving/compared.json --format html > eks/review.html
```

## Move shared networking and a transit gateway

`network/` has a hub VPC, a transit gateway and a resource share. Core, edge and transit workspaces own different parts. During the build, both the core and transit states claim the new attachment. Expect exit **3**:

```sh
review network/2-build --format markdown
```

`assess` names what crosses the boundary. A new attachment in the destination still uses the old gateway, so the gateway cannot be retired yet, whatever else has moved. Expect exit **0**:

```sh
terraformer assess --manifest network/2-build/assess.json --format markdown
```

In the next capture the destination transit workspace also claims the old gateway through a provider alias. Look for `cross_state_conflict` and `state_out_of_scope`. Remove that claim before going further. Expect exit **3**:

```sh
progress network/2-build network/3-opposite-claim
```

EC2 does not report who owns a transit gateway route table, and its gateway link is inferred. The table therefore stays blocked on both sides to the end. Confirm its owner outside this tool. Render the cutover for a reviewer, with the recurring blockers under **Progress**:

```sh
review network/3-opposite-claim --show-identities > network/3-opposite-claim/review.json
review network/4-cutover --show-identities > network/4-cutover/review.json
terraformer migration-diff --before network/3-opposite-claim/review.json \
  --after network/4-cutover/review.json > network/4-cutover/progress.json
python3 -B "$checkout/tools/migration-html/render.py" network/4-cutover/review.json \
  network/4-cutover/review.html --progress network/4-cutover/progress.json
```

## Move Aurora with a reader and retained snapshots

`aurora/` restores a writer first, adds the reader, then fails over. The planned engine upgrade is an expected difference. The missing reader is not: it shows as drift on the cluster. Expect exit **3**:

```sh
review aurora/2-restored-writer --format markdown
```

After a destination failover the members match but the writer and reader roles do not. Check which instance takes writes before you continue. Expect exit **3**:

```sh
progress aurora/3-replicas-ready aurora/4-failover
```

The last capture drops the old cluster and keeps two snapshots under a retention decision. Their source cluster can no longer be observed, so they stay blocked. A retained snapshot is not a tested restore. Expect exit **3**:

```sh
review aurora/5-retained-snapshots --format summary
```

`rds-replica/` covers a standalone instance and its read replica. The copied snapshot names its source snapshot, not the source database, so its relationship needs a manual decision even once the replica is ready. Expect exit **6**:

```sh
review rds-replica/2-replicated --format summary
```

## Change S3 ownership and reverse replication

`s3-replication/` moves from `ObjectWriter` to `BucketOwnerEnforced`. That change is expected. When someone sets `BucketOwnerPreferred` instead, the approval no longer matches. Expect exit **3**:

```sh
progress s3-replication/1-forward-copy s3-replication/2-ownership-reverted
```

Replication is then reversed for rollback, and one bucket's rules cannot be read. The diff reports `observation_unavailable`, not a removed configuration. Expect exit **3**:

```sh
progress s3-replication/3-reverse-copy s3-replication/4-unread-rules
```

No capture in this scenario is clean. Matching two bucket names compares no settings, and a destination bucket ARN does not identify a region. Verify object counts, ownership and replication status in S3.

## Cut over Route 53 with zones in two accounts

`dns/` uses global inventories. An application workspace in the new account still writes a record in the old account's zone. Its claim appears as `other_side_owner` on the source record. Expect exit **3**:

```sh
review dns/1-new-zone --format markdown
```

When the records and TTLs agree, ownership still needs a decision because Route 53 does not say who controls a record. An NS record never links to the child zone in the other account; check the delegation yourself. Expect exit **6**:

```sh
review dns/3-cutover-ready --format summary
```

A denied zone read hides two destination records. Do not recreate them. Expect exit **3**:

```sh
progress dns/3-cutover-ready dns/4-zone-read-denied
```

`assess` puts the records back into a wave, because nothing shows that they have moved. The reason `replacement_not_observed` says to scan again first. Expect exit **0**:

```sh
terraformer assess --manifest dns/4-zone-read-denied/assess.json --format markdown
```

## Move a Lambda, SQS and EventBridge consumer

`events/` can never produce a clean review. Lambda observations come from AWS Config and are always incomplete. Queues match the URL in state, and rules match their bus and name, so ownership conflicts on them are visible. After deployment two destination states claim the jobs queue. Remove one claim before that queue takes traffic. The source state records the audit queue through an interface endpoint, which proves neither its account nor its region. That queue stays `unsupported`; do not treat it as unowned. Expect exit **3**:

```sh
review events/2-deployed-idle --format markdown
```

Next the rule is enabled on both sides, so both consumers may run. The destination events state also claims the source rule through a provider alias, shown as `cross_state_conflict`. The policy cannot verify a decision on the function. Expect exit **3**:

```sh
review events/3-both-dispatching --format markdown
```

After the source is removed, its queues are missing from complete scans. The function is only `observation_unavailable`. Confirm that it is gone with Lambda, and look for rule targets, which inventory does not collect. Expect exit **3**:

```sh
progress events/4-unrecorded-worker events/5-source-removed
```

## Resolve a target registration

`target-registration/` maps one address behind a load balancer. The source state omits its port, which could mean the target group's default, so it cannot be joined to the observed registration. The row is `unsupported` as well as `unknown_ownership`. Expect exit **6**:

```sh
review target-registration/1-port-omitted --format markdown
```

Once state records the port, the diff shows the new owner. The registration stays blocked because AWS does not report who manages it. Expect exit **2**:

```sh
progress target-registration/1-port-omitted target-registration/2-port-recorded
```

## Rule out a second claim

`unresolved-claims/` starts aligned. Then another source workspace records the jobs queue through an interface endpoint. The host does not prove the region, but the path names the account and queue. The jobs queue stays `managed` by the first state and also becomes `unsupported`. The notices queue is not affected. Expect exit **5**:

```sh
review unresolved-claims/2-second-claim --format markdown
```

An assessment does not accept the known owner as the only one. The gate reports `not_evaluable`. Expect exit **7**:

```sh
terraformer assess --manifest unresolved-claims/2-second-claim/assess.json --format markdown --fail-on ownership-conflicts
```

The same claim can come from a destination state, through a provider alias bound to the source account. It does not become an owner either. Expect exit **3**:

```sh
progress unresolved-claims/2-second-claim unresolved-claims/3-opposite-claim
```

If the path names a queue that was not observed, no row is marked. The review still reports `unsupported`, and the gate still reports `not_evaluable`. Expect exit **7**:

```sh
terraformer assess --manifest unresolved-claims/5-unobserved-queue/assess.json --format markdown --fail-on ownership-conflicts
```

## Recover from an interrupted move

`interrupted/` stops partway through its second wave. The source table scan ended early, the destination topic read was denied and two workspaces claim one table. Expect exit **3**:

```sh
progress interrupted/2-first-wave interrupted/3-interrupted
```

The rollback keeps the first wave and removes the second. One state still records a removed topic, shown as `destination_state_only`. The missing topics remain recurring blockers. Expect exit **6**:

```sh
review interrupted/4-partial-rollback --format summary
```

Clean up that state, then resume. The final capture aligns only after both topics exist and have one owner. Expect exit **0**:

```sh
review interrupted/6-resumed --format summary
```

## Roll back a move that two workspaces both claim

In `rollback-claims/` the source `data` workspace took two tables over from `core` before the move. The second wave created the destination carts table, then failed before recording it. That table has no owner. Expect exit **2**:

```sh
progress rollback-claims/1-first-wave rollback-claims/2-partly-applied
```

The rollback deletes the new table and restores the `core` state from a backup that is older than the split. Now `core` and `data` both claim the two source tables, and either workspace could change or destroy them. The gate counts two conflicts. Expect exit **7**:

```sh
terraformer assess --manifest rollback-claims/3-rolled-back/assess.json --format markdown --fail-on ownership-conflicts
```

Do not run a plan in either workspace yet. Remove the restored claim from `core`, one table at a time. After the first, the orders table has one owner but the gate still fails on carts. Expect exit **7**:

```sh
terraformer assess --manifest rollback-claims/4-one-claim-removed/assess.json --format markdown --fail-on ownership-conflicts
```

With both claims removed the gate passes. The rollback is complete but the migration is not: carts and notices still have no destination. Expect exit **0**:

```sh
terraformer assess --manifest rollback-claims/5-single-owners/assess.json --format markdown --fail-on ownership-conflicts
```

## Reject stale and conflicting evidence

`stale-evidence/` starts aligned. The second capture pairs a new source scan with the old destination file. The review alone still exits 0 because it does not judge the age of its inputs. The diff does not accept the reused scan. Expect exit **3**:

```sh
progress stale-evidence/1-current stale-evidence/2-reused-destination
```

A state with a different lineage does not match its reviewed workspace. No report is written. Investigate why the state was replaced before you change the binding. Expect exit **6**:

```sh
review stale-evidence/5-unreviewed-lineage 2> stale-evidence/lineage-error.txt
```

Once the new lineage is reviewed, the diff still records an ownership change. Expect exit **2**:

```sh
progress stale-evidence/4-recollected stale-evidence/6-replaced-lineage
```

A mapping that sends two sources to one destination is rejected. Expect exit **4**:

```sh
review stale-evidence/7-conflicting-map 2> stale-evidence/mapping-error.txt
```

## Dual run, then retire

`dual-running/` starts aligned, then records a deliberate dual run. Nothing changes between the next two captures, so the diff is quiet while both tables remain recurring blockers. Expect exit **0**:

```sh
progress dual-running/2-dual-running dual-running/3-still-dual
```

The review of that same capture is not clean. Expect exit **6**:

```sh
review dual-running/3-still-dual --format summary
```

To share the state of that capture without its private files, use [`assess`](assurance.md). An active decision is something for a person to confirm, not a blocker, so the verdict is `review` and the gate passes. Every folder has a manifest for it. Expect exit **0**:

```sh
terraformer assess --manifest dual-running/3-still-dual/assess.json --format markdown --fail-on blockers
```

An expired decision does not clear itself. Renew it or end the dual run. Expect exit **6**:

```sh
review dual-running/4-window-lapsed --format summary
```

After retirement one state still lists a deleted table. Cleaning that state changes the exit from 6 to 2. The destination objects have no source counterpart, so the review does not return to 0. Expect exit **2**:

```sh
review dual-running/8-state-cleaned --format summary
```

Removing the retired pairs from the mapping does not close the migration. It turns the same objects into unresolved identities. Keep the mapping as a record instead. Expect exit **6**:

```sh
review dual-running/9-pairs-removed --format summary
```

## Follow a whole move

The next five scenarios are read as a [series](assurance.md#follow-a-migration-over-months). This helper assesses the captures of a folder one after the other, each with all earlier ones, and prints the last report. Pass a number to stop there:

```sh
follow() {
  local folder older= step=0
  for folder in "$1"/[0-9]*; do
    step=$((step + 1))
    older=$older python3 -c 'import json, os, sys
folder, older = sys.argv[1], os.environ["older"].split()
manifest = json.load(open(folder + "/assess.json"))
if older:
    manifest.update(previous=older.pop(), history=older)
json.dump(manifest, open(folder + "/series.json", "w"))' "$folder"
    rm -f "$folder/private.json"
    terraformer assess --manifest "$folder/series.json" --as-of "2026-04-0${step}T12:00:00Z" \
      --private-report "$folder/private.json" --format markdown > "$folder/report.md"
    older="$older ../${folder##*/}/private.json"
    if [ "$step" = "${2:-}" ]; then break; fi
  done
  cat "$folder/report.md"
}
```

### Split an account that keeps the network

In `account-split/` a shop moves to a new account but still uses the shared VPC of the old one. A decision keeps the network. A partner account uses it too. After the shop is retired, its resources are `resource_gone`, and its replacements exist without a counterpart for that reason only. Then the decisions expire. "Progress" shows since when, and the VPC is back in the first wave, although three consumers still need it. Expect exit **0**:

```sh
follow account-split
```

### Merge the workspaces of one account

`workspace-merge/` brings three workspaces of one account under a new one. Nothing is moved or created. While both sides claim an object, neither may remove it. In the fourth capture somebody forgets the state of the `legacy` workspace. The conflicts that were solved before are now `unverified`, because that state could claim anything. Expect exit **0**:

```sh
follow workspace-merge 4
```

With every state listed and one owner for each object, all of them are `handed_over`. Expect exit **0**:

```sh
review workspace-merge/5-merged --format summary
```

"Before the source can go" still says that the destination claims every resource. Remove the old configuration, never the objects.

### Move a database with several consumers

A proxy, a read replica and a replica in another region use the database in `shared-database/`. The second region comes from a `context` scan, because an inventory covers one region. The shop moves first, and its cutover fails. Its missing destination has `returned`. Expect exit **0**:

```sh
follow shared-database 3
```

In the end only the last snapshot stays. It needs no database, but it needs its key, which gets the reason `needed_by_kept`. Applications that connect by host name appear nowhere. That is why the report names `clients` as something to ask about. Expect exit **0**:

```sh
follow shared-database
```

### Retire an old account

`legacy-retirement/` keeps a bucket and a backup vault. Two other exceptions expire. In the third capture the table scan is denied: the table disappears from the report, but nothing shows that it is gone. In the fourth one a state is not listed, so the second owner of a topic is `unverified`, not solved. Expect exit **0**:

```sh
follow legacy-retirement 4
```

Once that state is listed again without the claim, the conflict is `solved`. The last capture meets every condition except the decisions. Expect exit **0**:

```sh
follow legacy-retirement
```

### Copy roles that other accounts trust

`shared-identity/` compares global inventories. Another account trusts the old application role, and for a while a role of the new account does too. Both are listed across the boundary. The policies of a role are not read, so the report cannot say what it may do. Expect exit **0**:

```sh
follow shared-identity
```

## Clean up

The folder contains private reviews. Remove it when you finish:

```sh
cd "$checkout"
rm -r "$captures"
```
