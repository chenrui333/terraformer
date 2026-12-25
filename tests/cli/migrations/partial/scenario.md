# Did the workspace handoff finish?

Run from this directory:

```sh
terraformer migration-review --source source.json --destination destination.json \
  --mapping mapping.json --state state1.json --state state2.json --workspaces workspaces.json \
  --show-identities --format json --detailed-exitcode
```

The VPC has moved to the application workspace (state 2) and its destination CIDR change is approved. Both states still claim the reports bucket. Neither owns the backfill bucket, and its reviewed counterpart is absent from a complete destination listing.

The source subnet listing stopped after one page. A second subnet in the legacy state is not proof of a deletion. The endpoint's subnet link is inferred, and the security group read was denied. A state entry for that group cannot replace the missing observation.

Expect exit **3**, not a clean review or just a duplicate-owner verdict. Recollect the full subnet list and security groups, verify the endpoint links and reconcile the two bucket owners before relying on the comparison.
