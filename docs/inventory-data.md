# AWS data inventory

Select types explicitly in a regional scan. These observations do not read table rows, bucket objects, database contents, parameter values or secret values. They do not produce import-ready configuration.

```sh
terraformer inventory aws --profile audit --region us-east-1 --types aws_rds_cluster,aws_rds_cluster_instance,aws_db_parameter_group,aws_rds_cluster_parameter_group,aws_db_subnet_group,aws_db_proxy,aws_db_proxy_target > database.json
terraformer inventory aws --profile audit --region us-east-1 --types aws_s3_bucket,aws_s3_bucket_replication_configuration,aws_s3_bucket_server_side_encryption_configuration > replication.json
terraformer inventory aws --profile audit --region us-east-1 --types aws_s3_bucket_versioning,aws_s3_bucket_ownership_controls,aws_s3_bucket_public_access_block,aws_s3_bucket_policy > bucket-controls.json
```

`--types` selects whole collections, not individual names. A relationship does not trigger discovery of its target. To compare account or region boundaries, collect each target scope separately. Names alone do not establish ownership. Default-looking groups, global replicas, unsettled resources and objects without ownership evidence are not automatic adoption candidates.

A foreign owner in a validated resource ARN is recorded in `owner_account`, not treated as a caller-owned name. An ARN from the wrong partition or region makes the collection incomplete. For table, domain and replication detail reads, a per-item failure leaves coverage incomplete but does not hide later readable siblings.

| Type | Read permissions | Identity and scope |
| --- | --- | --- |
| `aws_db_subnet_group` | `rds:DescribeDBSubnetGroups` | Group name; VPC and subnet references. |
| `aws_db_parameter_group`, `aws_rds_cluster_parameter_group` | `rds:DescribeDBParameterGroups`, `rds:DescribeDBClusterParameterGroups`, respectively | Group name, family and `default.` name marker. Default, DocumentDB and Neptune families are not treated as customer-managed RDS groups. |
| `aws_db_instance`, `aws_rds_cluster` | `rds:DescribeDBInstances`, `rds:DescribeDBClusters`, respectively | Standalone DB resource ID or cluster identifier. Includes group membership and KMS links. Aurora members are linked as writers, readers, or members when no role is reported. |
| `aws_rds_cluster_instance` | `rds:DescribeDBInstances` | Aurora engine filter; DB instance identifier, not the standalone DB resource ID. Links to its cluster, groups and encryption key. Multi-AZ DB cluster members are not Aurora instances. |
| `aws_db_proxy` | `rds:DescribeDBProxies` | Proxy name, engine family, TLS, networking and role. No authentication blocks, endpoints or target enumeration. |
| `aws_db_proxy_target` | `rds:DescribeDBProxies`, `rds:DescribeDBProxyTargets` | `proxy/default/type/identifier`. Lists registrations under each verified proxy, not automatically attached cluster members. Links to proxy and cluster. Standalone target names are not DB resource IDs. |
| `aws_elasticache_replication_group` | `elasticache:DescribeReplicationGroups` | Regional ID, engine, encryption, Multi-AZ, failover, cluster mode, shard and member counts, member cluster links, global group reference and role. Prefer `storage_encryption_type` over the legacy at-rest flag. Global references do not establish a local owner. |
| `aws_opensearch_domain` | `es:ListDomainNames`, `es:DescribeDomain` | Domain ARN, node and zone configuration, node encryption, HTTPS, TLS policy and active custom certificate link. Legacy Elasticsearch engines have unknown management. No policies or endpoint URLs. |
| `aws_dynamodb_table` | `dynamodb:ListTables`, `dynamodb:DescribeTable` | Table name, reported billing mode, deletion protection and encryption key. Global replicas do not imply local management. |
| `aws_s3_bucket` | `s3:ListAllMyBuckets` | Caller-owned general purpose buckets in the requested region, preserving legacy `us-east-1` names. No per-bucket calls. |
| `aws_s3_bucket_versioning` | `s3:ListAllMyBuckets`, `s3:GetBucketVersioning` | Reported `status` and optional `mfa_delete`. An empty response produces no row, not a guessed disabled status. Inventory only: state can carry an expected owner suffix. |
| `aws_s3_bucket_ownership_controls` | `s3:ListAllMyBuckets`, `s3:GetBucketOwnershipControls` | Reported `object_ownership` rule. `OwnershipControlsNotFoundError` means no controls returned. |
| `aws_s3_bucket_public_access_block` | `s3:ListAllMyBuckets`, `s3:GetBucketPublicAccessBlock` | Bucket-level block and ignore flags only. Missing flags are not false. `NoSuchPublicAccessBlockConfiguration` means no bucket configuration. |
| `aws_s3_bucket_policy` | `s3:ListAllMyBuckets`, `s3:GetBucketPolicyStatus` | Only S3's `is_public` classification from `GetBucketPolicyStatus`, never the policy document. `NoSuchBucketPolicy` produces no row, not a private classification. |
| `aws_s3_bucket_replication_configuration` | `s3:ListAllMyBuckets`, `s3:GetReplicationConfiguration` | One owner-checked read per regional bucket. Source, total and enabled rule counts, enabled rules selecting KMS-encrypted objects, role and explicit replica KMS ARN links. Only `ReplicationConfigurationNotFoundError` establishes no configuration. |
| `aws_s3_bucket_server_side_encryption_configuration` | `s3:ListAllMyBuckets`, `s3:GetEncryptionConfiguration` | One owner-checked read per regional bucket. Effective algorithm, bucket key flag and explicit KMS key or alias ARN. Inventory only: SSE-S3 may be automatic, and state may include an expected owner suffix the API does not report. |
| `aws_dms_replication_subnet_group` | `dms:DescribeReplicationSubnetGroups` | Group identifier. No owner ARN; read-only groups are external and other groups remain unverified. |
| `aws_dms_replication_instance` | `dms:DescribeReplicationInstances` | Instance identifier, class, version, Multi-AZ, subnet group, security groups and KMS reference. |
| `aws_dms_replication_config` | `dms:DescribeReplications` | **Incomplete even on success.** Only provisioned serverless replications can be observed this way. Reports configuration ARN and replication type, not all configurations. DMS-managed zero-ETL replications are external. |

Each selected bucket control or policy type makes one detail read per listed regional bucket with `ExpectedBucketOwner` set to the caller account. A denied read or vanished bucket makes that collection incomplete. Ownership controls, public access block and policy can match state by bucket name; none of the four types suggests import. The observations do not distinguish AWS defaults from deliberate configuration or determine effective public access across account settings, ACLs and other access paths.

Network links without an explicit owner are inferred because the VPC, subnets and security groups may be shared. Option group references report memberships, including pending changes; they do not fetch option settings or imply ownership. Proxy target discovery skips target group configuration, which may contain initialization SQL. Cache members and option groups are references, not separately scanned types.

DMS endpoint ARN suffixes are not Terraform identifiers. They remain references, not guessed state links. `DescribeEndpoints` and `DescribeReplicationConfigs` are deliberately excluded because they can return connection settings or full mappings. `aws_dms_replication_task` is unsupported: `DescribeReplicationTasks` does not guarantee suppression of `TableMappings`, `TaskData` or `LastFailureMessage` even with `WithoutSettings=true`.

The SDK receives incidental metadata that is never copied to inventory. This includes DMS instance Kerberos configuration text, key-cache secret identifiers and role ARNs (not key-cache contents), serverless CDC positions, recovery checkpoints, failure messages and stop reasons. RDS may return usernames, tags, proxy auth metadata and secret references; OpenSearch may return access policies, DynamoDB attribute names, and S3 replication filter prefixes or tags. Inventory never follows secret references.

KMS links use the account and region in the key or alias ARN. A short key ID does not establish destination scope. Destination references retain the bucket ARN and, when supplied, a comma followed by the configured account. Rules do not verify destination ownership or establish its region. No lookup is made to infer either. A failed detail read or later page makes a collection incomplete; do not infer absence from partial results.
