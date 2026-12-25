# Which network resources stay behind?

Run from this directory with the synthetic snapshots and raw v4 states:

```sh
terraformer migration-review --source source.json --destination destination.json \
  --mapping mapping.json --state state1.json --state state2.json --workspaces workspaces.json \
  --context context.json --context roles.json --context operator.json --context archive.json \
  --show-identities --format json --detailed-exitcode
```

The shared-network workspace (state 1) keeps the hub VPC and transit gateway in account 111111111111. The destination observes both as external with that same owner. Do not move them with the workload. State 2 owns the source application's dedicated VPC, attachment, PrivateLink endpoint and replicated events bucket. The mapped VPC and subnet CIDR changes are intentional.

Follow the endpoint to the retained PrivateLink service and its internal load balancer. Follow replication to the source role, its trusted operator in account 222222222222 and the archive bucket and KMS key in account 333333333333. The typed publisher, trust and archive links reflect independently reviewed identities, not guesses from service names or bucket ARNs.

Expect exit **3**. Context resolves these dependencies for the source graph only. The regional comparison cannot establish service, global role or remote archive parity. Verify destination connectivity, trust and replication before cutover; a reviewed pair does not transfer ownership.
