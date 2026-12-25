# Review blue, green and the rollback route

Run from this directory with a local binary on `PATH`. All data is synthetic.
The offline CLI workflow runs each command below against `bilateral.json`.

Use a Kubernetes-capable build. Expect **3**. Keep blue’s controller-managed target group binding and Ingress until traffic is independently verified. The shared database and worker role are not cluster state. Both sides have managed capacity but the workers change purchase model.

```sh
terraformer migration-review --source source.json --destination destination.json --mapping \
  mapping.json --context network.json --context iam.json --state state1.json --bind \
  1:aws:111111111111:us-east-1 --kubernetes-file objects.json --cluster-arn \
  arn:aws:eks:us-east-1:111111111111:cluster/blue --destination-state green-state.json \
  --destination-bind 1:aws:111111111111:us-east-1 --destination-context network.json \
  --destination-context iam.json --show-identities --detailed-exitcode
```

Expect **3** in reverse too. The Kubernetes export belongs to the source only, so reverse the directed mapping and supply green’s own list. Follow HTTPRoute → Gateway → GatewayClass and the Service backend. The Helm capacity release and Argo-tracked workload do not prove ready nodes, accepted routes, or successful External Secrets reconciliation. Keep blue available for rollback; do not assume its target group receives green traffic.

```sh
terraformer migration-review --source destination.json --destination source.json --mapping \
  rollback.json --context network.json --context iam.json --state green-state.json --bind \
  1:aws:111111111111:us-east-1 --kubernetes-file green-objects.json --cluster-arn \
  arn:aws:eks:us-east-1:111111111111:cluster/green --destination-state state1.json \
  --destination-bind 1:aws:111111111111:us-east-1 --destination-context network.json \
  --destination-context iam.json --show-identities --detailed-exitcode
```
