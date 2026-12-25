# AWS data inventory

Select types explicitly in a regional scan. These observations do not read table rows, bucket objects, database contents, parameter values or secret values. They do not produce import-ready configuration.

```sh
terraformer inventory aws --profile audit --region us-east-1 --types aws_rds_cluster,aws_rds_cluster_instance,aws_db_parameter_group,aws_rds_cluster_parameter_group,aws_db_subnet_group,aws_db_proxy > database.json
terraformer inventory aws --profile audit --region us-east-1 --types aws_s3_bucket,aws_s3_bucket_replication_configuration > replication.json
```

`--types` selects whole collections, not individual names. A relationship does not trigger discovery of its target. To compare account or region boundaries, collect each target scope separately. Names alone do not establish ownership. Default-looking groups, global replicas, unsettled resources and objects without ownership evidence are not automatic adoption candidates.

A foreign owner in a validated resource ARN is recorded in `owner_account`, not treated as a caller-owned name. An ARN from the wrong partition or region makes the collection incomplete. For table, domain and replication detail reads, a per-item failure leaves coverage incomplete but does not hide later readable siblings.

| Type | Read permissions | Identity and scope |
| --- | --- | --- |
| `aws_db_subnet_group` | `rds:DescribeDBSubnetGroups` | Group name; VPC and subnet references. |
| `aws_db_parameter_group`, `aws_rds_cluster_parameter_group` | `rds:DescribeDBParameterGroups`, `rds:DescribeDBClusterParameterGroups`, respectively | Group name and family. Default, DocumentDB and Neptune families are not treated as customer-managed RDS groups. |
| `aws_rds_cluster_instance` | `rds:DescribeDBInstances` | Aurora engine filter; DB instance identifier, not the standalone DB resource ID. Links to its cluster, groups and encryption key. Multi-AZ DB cluster members are not Aurora instances. |
| `aws_db_proxy` | `rds:DescribeDBProxies` | Proxy name, engine family, TLS, networking and role. No authentication blocks, endpoints or target enumeration. |
| `aws_elasticache_replication_group` | `elasticache:DescribeReplicationGroups` | Regional group ID, engine, encryption, Multi-AZ and KMS reference. Prefer `storage_encryption_type` when available: a false legacy at-rest flag does not prove storage is unencrypted. Not individual nodes or global groups. |
| `aws_opensearch_domain` | `es:ListDomainNames`, `es:DescribeDomain` | Includes Elasticsearch engines with unknown management because a legacy Terraform resource may own them. State uses the ARN rather than the import name. Policies and endpoint URLs are excluded. |
| `aws_dynamodb_table` | `dynamodb:ListTables`, `dynamodb:DescribeTable` | Table name, reported billing mode, deletion protection and encryption key. Global replicas do not imply local management. |
| `aws_s3_bucket` | `s3:ListAllMyBuckets` | Caller-owned general purpose buckets in the requested region, by name. No per-bucket calls. |
| `aws_s3_bucket_replication_configuration` | `s3:ListAllMyBuckets`, `s3:GetReplicationConfiguration` | One owner-checked read per regional bucket. Source bucket name, configured rule count (including disabled rules), role and explicit destination KMS ARN links. Only `ReplicationConfigurationNotFoundError` establishes no configuration. |
| `aws_dms_replication_subnet_group` | `dms:DescribeReplicationSubnetGroups` | Group identifier. No owner ARN; read-only groups are external and other groups remain unverified. |
| `aws_dms_replication_instance` | `dms:DescribeReplicationInstances` | Instance identifier, class, version, Multi-AZ, subnet group, security groups and KMS reference. |
| `aws_dms_replication_config` | `dms:DescribeReplications` | **Incomplete even on success.** Only provisioned serverless replications can be observed this way. Reports configuration ARN and replication type, not all configurations. DMS-managed zero-ETL replications are external. |

DMS endpoint ARN suffixes are not Terraform identifiers. They remain references, not guessed state links. `DescribeEndpoints` and `DescribeReplicationConfigs` are deliberately excluded because they can return connection settings or full mappings. `aws_dms_replication_task` is unsupported: `DescribeReplicationTasks` does not guarantee suppression of `TableMappings`, `TaskData` or `LastFailureMessage` even with `WithoutSettings=true`.

The SDK receives incidental metadata that is never copied to inventory. This includes DMS instance Kerberos configuration text, key-cache secret identifiers and role ARNs (not key-cache contents), serverless CDC positions, recovery checkpoints, failure messages and stop reasons. RDS may return usernames, tags, proxy auth metadata and secret references; OpenSearch may return access policies, DynamoDB attribute names, and S3 replication filter prefixes or tags. Inventory never follows secret references.

KMS links use the account and region in the key or alias ARN. A short key ID does not establish destination scope. Destination references retain the bucket ARN and, when supplied, a comma followed by the configured account. Rules do not verify destination ownership or establish its region. No lookup is made to infer either. A failed detail read or later page makes a collection incomplete; do not infer absence from partial results.
