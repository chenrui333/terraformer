# Ledger database migration

The cluster lists its writer and reader, and both instances reference the cluster. The graph retains that topology. Migration review counts only the instance-to-cluster prerequisites when both directions agree, so it stages the cluster first rather than reporting a cycle.

Which workspace owns the Aurora members and their shared dependencies? Does the destination preserve proxy TLS and cache availability? Can the replication cutover be reviewed from these snapshots alone?

```sh
terraformer migration-review --source source.json --destination destination.json \
  --mapping mapping.json --context context.json --state state1.json --state state2.json \
  --workspaces workspaces.json --show-identities --format json --detailed-exitcode
```

Expect **exit 3** and **43 edges**. State 1 owns the database, proxies, cache and DMS resources. State 2 owns the network, KMS key, secret metadata and S3 exports. Both members share the cluster, instance parameter group and subnet group. Their instance class changes and the secret’s new KMS ARN are expected. The reports proxy no longer requires TLS and the cache loses Multi-AZ; neither change is expected.

The two global IAM roles resolve source links only. Proxy state references a secret ARN, not a secret value; state does not create graph edges. The S3 replica key is explicit, but the bucket ARN alone cannot establish a destination region. The DMS serverless configuration has a state owner, yet `DescribeReplications` gives only partial coverage. Its two endpoint ARNs remain unresolved. Do not infer that unobserved configurations are absent.
