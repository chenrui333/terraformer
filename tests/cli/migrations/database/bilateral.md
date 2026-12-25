# Check independent data and foundation owners

Run from this directory with a local binary on `PATH`. All data is synthetic.
The offline CLI workflow runs each command below against `bilateral.json`.

Expect **3**. The destination reverses the workspace order. Only the application proxy has a destination owner; the reports proxy also loses TLS. Cache redundancy drift and incomplete DMS coverage remain blockers. Review both proxy registrations against Aurora and the separate RDS export reader against its key and parameter group. The option group is an observed name, not a separate ownership decision. Target and reader snapshots are context, not state evidence. Neither secret references nor a tracked proxy target prove credentials or replication health.

```sh
terraformer migration-review --source source.json --destination destination.json --mapping \
  mapping.json --state state1.json --state state2.json --workspaces workspaces.json --context \
  context.json --context source-targets.json --destination-state foundation.json \
  --destination-bind 1:aws:222222222222:us-east-1 --destination-state data.json \
  --destination-bind 2:aws:222222222222:us-east-1 --destination-context \
  destination-context.json --destination-context destination-targets.json --show-identities \
  --detailed-exitcode
```
