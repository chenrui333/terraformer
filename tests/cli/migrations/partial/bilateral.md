# Recollect independently after a failed handoff

Run from this directory with a local binary on `PATH`. All data is synthetic.
The offline CLI workflow runs each command below against `bilateral.json`.

Expect **3**. The May 11 destination predates the interrupted May 18 source. Both group reads failed. The still-observed source endpoint references the old network; confirm live consumers separately. Duplicate reports ownership is not resolved by a third claim in another account. Do not treat absent links as removal.

```sh
terraformer migration-review --source interrupted.json --destination stale.json --mapping \
  mapping.json --state state1.json --state state2.json --workspaces workspaces.json \
  --destination-state destination-state.json --destination-bind 1:aws:222222222222:us-east-1 \
  --show-identities --detailed-exitcode
```

Expect **3** after the May 19 recollection. Both group reads now resolve and both subnets are visible on the source. State 1 owns the source group but no supplied workspace owns its destination counterpart. The extra subnet, backfill gap and overlapping reports claims still require review. Times are operator evidence, not a CLI freshness guarantee.

```sh
terraformer migration-review --source fresh-source.json --destination fresh-destination.json \
  --mapping mapping.json --state state1.json --state state2.json --workspaces workspaces.json \
  --destination-state destination-state.json --destination-bind 1:aws:222222222222:us-east-1 \
  --show-identities --detailed-exitcode
```

Expect **4** and no report: two source buckets point to one destination. Correct the mapping rather than interpreting it as consolidation.

```sh
terraformer migration-review --source fresh-source.json --destination fresh-destination.json \
  --mapping conflict.json --state state1.json --state state2.json --workspaces workspaces.json \
  --destination-state destination-state.json --destination-bind 1:aws:222222222222:us-east-1 \
  --show-identities --detailed-exitcode
```
