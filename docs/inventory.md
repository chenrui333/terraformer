# Read-only AWS inventory

```sh
terraformer inventory aws --profile audit --region us-west-2 --types aws_vpc,aws_subnet,aws_security_group > network.json
terraformer inventory aws --profile audit --region global --types aws_iam_role > roles.json
terraformer inventory aws --profile audit --region us-west-2 --types aws_db_instance,aws_rds_cluster > databases.json
```

These are the supported types. Each invocation reads only the collections named. No Terraform plugin, refresh, generated configuration, state, or output directory is involved. Keep snapshots private: names, network ranges and trusted principal identities reveal infrastructure. Role relationships list allowed principals, not effective access or trust conditions. Database snapshots describe configuration metadata, not contents.

Inventory uses one set of credentials for every page and checks the STS caller before and after the scan. Renew expired credentials and retry the whole scan. Remove custom endpoint overrides. For `--region global`, set the profile or SDK region to a region in the intended partition (default `us-east-1`). Inventory checks the partition at discovery time; version 1 does not record it separately for global IAM. Keep global snapshots from different partitions separate.

JSON version 1 identifies a resource by provider, account, region, type and ID. A complete collection with an empty list is an observed absence in that scope. An omitted type was not requested. `denied`, `unavailable` and `incomplete` are not evidence of absence. A failed scan returns nonzero even if partial JSON was emitted; a failed identity check discards the snapshot. Never replace a known-good snapshot without checking the exit status.

A failed later page makes a collection `incomplete` even if earlier pages were empty. Missing lists and IAM or RDS objects whose ARN does not match the scan also make the collection `incomplete`. A duplicate identity invalidates the snapshot. If stdout fails or the command is interrupted, discard the output.

Account ownership is not proof that a resource is unmanaged. Default network resources, service-linked roles, foreign-owned resources and cluster-managed database members are not independent adoption candidates. Network resources without enough evidence to rule out a default are marked `unknown` unless already known to be external. Neither a snapshot nor a comparison authorizes applying changes.
