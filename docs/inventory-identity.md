# AWS identity, encryption and certificate inventory

Scan IAM separately with `--region global`. Use one explicit AWS region per scan for the other services. Select the exact resource types needed. These are observations, not a policy audit or an export of deployable configuration.

| Type | Inventory ID | Read permissions beyond caller verification |
| --- | --- | --- |
| `aws_iam_role` | Role name | `iam:ListRoles` |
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

- A role retains principal identifiers from `Allow` statements for comparison. Exact role and OIDC provider ARNs in the same partition also produce `trust_principal` links with the target account. These are references, **not** effective permissions. Inventory does not export conditions, external IDs, statement IDs or policy documents. Ambiguous trust statements make the collection incomplete.
- Policy inventory includes AWS-managed policies as external and records attachment and permissions-boundary usage counts when reported. Attachment scans list only attached permissions policies, then page through the selected entity kind for each policy. A denied child read marks the scan incomplete but does not hide attachments on other policies. The attachment points to both the principal and the policy; it does not imply management of either. User and group references do not provide user or group inventory. Attachment ownership is unknown. [Adoption](adoption.md) checks the principal and full policy ARN together, including for generated group attachment IDs. Inline policies, boundary assignments and inherited permissions are not collected.
- An instance profile links to its role when present. IAM may include trust documents inside role summaries; inventory discards them. OIDC inventory retains only the ARN, which itself includes the issuer identifier. It does not query issuer URLs or inspect audiences or trust settings.
- KMS records the manager and, when available, `multi_region_key_type` from `DescribeKey`. Customer-managed replicas, multi-Region keys without a known role and keys pending deletion have unknown ownership for `aws_kms_key`. Replicas link to a reported primary with the same account and key ID. A denied description or unrecognized manager leaves an unknown key and an incomplete collection. AWS-reserved aliases are external and may lack targets. Other aliases require a valid target key ID. No key policies or key material are read.
- Secrets and parameters link to explicitly reported KMS IDs or aliases. A KMS ARN preserves the target account and region. No default key is inferred. Secret inventory includes planned deletions (unknown ownership unless external), service-managed secrets, secrets whose tags name another manager such as External Secrets or CloudFormation, and regional replicas (external). Inventory records the kind of manager, not the tags. `tags-inspected` evidence means that the response reported tags and none named another manager. Links identify the primary secret in its original region, rotation function and external rotation role when reported. `rotation_schedule` holds the schedule expression, or the number of days when no expression is set. It is `(not set)` only when nothing in the response shows that rotation is configured. Parameter inventory records recognized data types and uses the default account-local scope; missing ARN evidence leaves ownership unknown. Neither collector requests values, versions, decryption or secret policies.
- ACM requests all SDK key algorithms and key-pair origins, including ACME. It scans Amazon N2 roots separately because the default query excludes them. If the N2 scan fails, the collection is incomplete. Inventory records status, certificate type, algorithm, key-pair origin, managing service, usage and renewal eligibility, not domains, validation records, certificate bodies or private keys. Management by a service in either query makes a certificate external.

IAM roles, customer-managed IAM policies, customer KMS aliases and secrets are eligible for [adoption suggestions](adoption.md), subject to ownership, coverage and destination checks. For policies use the full local ARN, not a display name or an AWS-managed policy with the same name. Reserved `alias/aws/` names and aliases without a verified target key ID are not candidates. Treat names, paths and ARNs as private infrastructure metadata. Missing lists, malformed identities, duplicate results within a query, interrupted pagination and failed child reads do not establish absence.
