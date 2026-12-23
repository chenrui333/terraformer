# Read-only AWS inventory

```sh
terraformer inventory aws --profile audit --region us-west-2 --types aws_vpc,aws_subnet,aws_security_group > network.json
terraformer inventory aws --profile audit --region global --types aws_iam_role > roles.json
terraformer inventory aws --profile audit --region us-west-2 --types aws_db_instance,aws_rds_cluster > databases.json
```

These are the supported types. Each invocation reads only the collections named and checks the STS caller account before and after the scan. No Terraform plugin, refresh, generated configuration, state, or output directory is involved. Keep snapshots private: names, network ranges and trusted principal identities reveal infrastructure. Role relationships list allowed principals, not effective access or trust conditions. Database snapshots describe configuration metadata, not contents.

JSON version 1 identifies a resource by provider, account, region, type and ID. A complete collection with an empty list is an observed absence in that scope. An omitted type was not requested. `denied`, `unavailable` and `incomplete` are not evidence of absence. A failed scan returns nonzero even if partial JSON was emitted; a failed identity check discards the snapshot. Never replace a known-good snapshot without checking the exit status.

Account ownership is not proof that a resource is unmanaged. Default network resources, service-linked roles, foreign-owned resources and cluster-managed database members are not independent adoption candidates. Neither a snapshot nor a comparison authorizes applying changes.
