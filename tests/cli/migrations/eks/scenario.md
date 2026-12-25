# Replace blue with green in a shared VPC

Which resources must stay in place while workloads move? Does the replacement
preserve worker capacity and both paths to IAM? From this directory, run a
Kubernetes-capable build:

```sh
terraformer migration-review --source source.json --destination destination.json \
  --mapping mapping.json --context network.json --context iam.json \
  --state state1.json --bind 1:aws:111111111111:us-east-1 \
  --kubernetes-file objects.json --cluster-arn arn:aws:eks:us-east-1:111111111111:cluster/blue \
  --show-identities --format json --detailed-exitcode
```

State 1 owns blue, both managed node groups and both add-ons. The scoped pairs
allow the 1.34 to 1.35 upgrade and the Pod Identity cluster rename, not the
workers’ switch from on-demand to Spot. The association ID includes the cluster;
a bare association ID is not state ownership evidence.

Expect 51 source graph edges: 18 from EKS, 16 from network and database
context, and 17 from the Kubernetes export. Check these dependency paths:

- Helm owns the NodePool and EC2NodeClass. The pool and Karpenter NodeClaim
  reference the class; role, subnet and security group matches are inferred.
- The Argo-tracked Deployment uses `shop/api` (Pod Identity) and the generated
  Secret. Follow Secret → ExternalSecret → SecretStore → `shop/store-reader`
  (IRSA). Argo rendering a chart does not prove Helm release ownership.
- The Ingress and controller-written TargetGroupBinding reference the same
  Service. The binding identifies the target group by ARN, not by name.
- Aurora and blue share subnets and a security group. The database is context,
  not a replacement candidate. The export proves neither a direct database
  connection nor that green has working credentials.

Exit 3 is intentional: the local object list cannot prove complete discovery,
and inferred dependencies require review even with all targets present.
