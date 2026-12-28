# Amazon EFS inventory

Select these regional AWS types to match identifiers against existing state. A file system or an access point can qualify for an [adoption suggestion](adoption.md), if a scan with [`--inspect-managers`](inventory.md#looking-for-other-managers) finds no other manager in its tags or in a CloudFormation stack. The state keys follow [hashicorp/aws 6.75.0](https://github.com/hashicorp/terraform-provider-aws/tree/v6.75.0/internal/service/efs).

| Type | State key | Required EFS actions (`elasticfilesystem:`) | Settings | Relationships |
| --- | --- | --- | --- | --- |
| `aws_efs_file_system` | File system ID | `DescribeFileSystems` | Encryption flag, performance and throughput modes, provisioned throughput, One Zone flag | Regional KMS key from a key ARN |
| `aws_efs_access_point` | Access point ID | `DescribeAccessPoints` | Whether it enforces a POSIX user and a root directory other than `/` | Owning file system |
| `aws_efs_mount_target` | Mount target ID | `DescribeFileSystems`, `DescribeMountTargets` | IP address type | File system, subnet and VPC |
| `aws_efs_replication_configuration` | Source file system ID | `DescribeReplicationConfigurations` | Whether it crosses regions or accounts | Source and destination file systems, source account IAM role |

Mount target discovery queries only verified local parents. A denied child read makes the collection incomplete, even if other parents return targets. Subnet and VPC links are inferred because the network may be shared.

Scan the source region for replication. A destination-region view does not establish another configuration. Destination links require an explicit account and region; a missing destination owner leaves the source observation incomplete rather than assuming a local target. A file system marked `REPLICATING` is not claimed as an independently owned resource.

Only identifiers, ownership evidence and the settings above are retained. The reader does not request policy documents, and omits paths, POSIX identities, IP addresses, zone names, tags, tokens and status messages. For file systems it records the kind of manager that tags name, such as CloudFormation or a SageMaker domain. Two access points that both enforce a user can still use different users or directories. Links do not create observations of the referenced resources.
