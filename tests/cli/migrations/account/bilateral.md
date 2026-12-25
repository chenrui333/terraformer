# Consolidate the application without moving the hub

Run from this directory with a local binary on `PATH`. All data is synthetic.
The offline CLI workflow runs each command below against `bilateral.json`.

Expect **3**. Network state 1 and application state 2 in 111111111111 are independent of application state 1 in 222222222222. The hub and transit gateway are the *same* retained objects, not two replacements. Follow both endpoints to the original PrivateLink publisher. The shared network account 444444444444 attaches to the hub and retains the audit database and private zone. Its zone association is a supplied inventory link, not proof of resolver access. Keep the archive key in 333333333333 and verify both replication roles before changing trust. Neither the archive nor DNS is owned by the application states.

```sh
terraformer migration-review --source source.json --destination destination.json --mapping \
  mapping.json --state state1.json --state state2.json --workspaces workspaces.json --context \
  context.json --context roles.json --context operator.json --context archive.json --context \
  shared.json --context dns.json --destination-state destination-state.json --destination-bind \
  1:aws:222222222222:us-east-1 --destination-context context.json --destination-context \
  archive.json --destination-context destination-roles.json --destination-context shared.json \
  --destination-context dns.json --show-identities --detailed-exitcode
```
