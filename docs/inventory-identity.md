# AWS identity, encryption and certificate inventory

Scan IAM separately with `--region global`. Use one explicit AWS region per scan for the other services. Select the exact resource types needed. These are observations, not a policy audit or an export of deployable configuration.

| Type | Inventory ID | Read permissions beyond caller verification |
| --- | --- | --- |
| `aws_iam_policy` | Managed policy ARN, including the path | `iam:ListPolicies` |
| `aws_iam_role_policy_attachment`, `aws_iam_user_policy_attachment`, `aws_iam_group_policy_attachment` | Principal name followed by `/` and the full policy ARN | `iam:ListPolicies`, `iam:ListEntitiesForPolicy` |
| `aws_iam_instance_profile` | Profile name | `iam:ListInstanceProfiles` |
| `aws_iam_openid_connect_provider` | Provider ARN | `iam:ListOpenIDConnectProviders` |
| `aws_kms_key` | Key UUID or `mrk-` ID | `kms:ListKeys`, `kms:DescribeKey` |
| `aws_kms_alias` | Full `alias/…` name | `kms:ListAliases` |
| `aws_secretsmanager_secret` | Secret ARN | `secretsmanager:ListSecrets` |
| `aws_ssm_parameter` | Exact parameter name, preserving any leading slash | `ssm:DescribeParameters` |
| `aws_acm_certificate` | Certificate ARN | `acm:ListCertificates` |

## What the relationships mean

- Policy inventory includes AWS-managed policies as external. Attachment scans list only attached permissions policies, then page through the selected entity kind for each policy. The attachment points to both the principal and the policy; it does not imply management of either. User and group references do not provide user or group inventory. Attachment ownership is unknown and Terraform's generated attachment state IDs do not match these pairs. Inline policies, permissions boundaries, inherited permissions and policy documents are not collected.
- An instance profile links to its role when present. IAM may include trust documents inside role summaries; inventory discards them. OIDC inventory retains only the ARN, which itself includes the issuer identifier. It does not query issuer URLs or inspect audiences or trust settings.
- KMS key ownership uses the key manager reported by `DescribeKey`, not the alias name. A denied description leaves an unknown key and an incomplete collection. AWS-reserved aliases are external and may lack targets. Other aliases point to their reported key IDs. Key inventory includes replicas and keys pending deletion; it does not select a Terraform key resource variant or read key policies or material.
- Secrets and parameters link to explicitly reported KMS IDs or aliases. A KMS ARN preserves the target account and region. No default key is inferred. Secret inventory includes planned deletions (unknown ownership unless external), service-managed secrets and regional replicas (external). Parameter inventory uses the default account-local scope; missing ARN evidence leaves ownership unknown. Neither collector requests values, versions, decryption or secret policies.
- ACM requests all key algorithms known to the SDK, not just the service's default filter. It records status, certificate type and algorithm, not domains, validation records, certificate bodies or private keys. Service-managed certificates are external.

Only instance profiles and KMS aliases in this group allow direct ID-based import suggestions. Matching an ID does not establish that a policy, key, certificate, parameter or secret can be reconstructed. Treat names, paths and ARNs as private infrastructure metadata. Missing lists, malformed identities, interrupted pagination and failed child reads do not establish absence.
