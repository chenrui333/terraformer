# CloudFront inventory

CloudFront is a global service. Scan it with `--region global`, separately from regional types. Set the profile or SDK region to a region in the intended partition (default `us-east-1`), and use snapshot version 2 to record that partition:

```sh
terraformer inventory aws --profile audit --region global --snapshot-version 2 \
  --types aws_cloudfront_distribution,aws_cloudfront_origin_access_control,aws_cloudfront_cache_policy > edge.json
```

| Type | Inventory ID | Read permission beyond caller verification |
| --- | --- | --- |
| `aws_cloudfront_distribution` | Distribution ID | `cloudfront:ListDistributions` |
| `aws_cloudfront_origin_access_control` | Origin access control ID | `cloudfront:ListOriginAccessControls` |
| `aws_cloudfront_cache_policy` | Cache policy ID | `cloudfront:ListCachePolicies` |

## What is recorded

- **Distributions:** deployment status, enabled and staging flags, price class, HTTP version, IPv6 and the web ACL name. The name comes from the web ACL's ARN; the rest of the ARN is not recorded, because its account and generated ID differ between accounts. A replacement web ACL with the same name is therefore not reported as drift. `web_acl_name` is `(not set)` without a web ACL and stays unrecorded for AWS WAF Classic, which reports only a generated ID. Distributions that are still deploying are included, although `terraformer import` skips them. Multi-tenant distributions (connection mode `tenant-only`) are left out because `aws_cloudfront_distribution` cannot manage them.
- **Origin access controls:** origin type, signing behavior and signing protocol.
- **Cache policies:** minimum, default and maximum TTL, compression flags, and whether headers, cookies and query strings are part of the cache key. The names of those headers, cookies and query strings are not recorded. A TTL that CloudFront omits stays unrecorded, because its default depends on the other TTLs.

`ListDistributions` returns whole distributions, including **origin custom header values**, which are often shared secrets. Inventory discards them, along with origins, domain names, aliases, path patterns, comments, trusted signers and key groups. AWS has no permission that hides only the header values, so treat the scanning role as able to read them.

## Relationships

A distribution links to the origin access controls of its origins, the cache policies of its default and ordered cache behaviors, and its ACM certificate. The certificate link keeps the certificate's own region, usually `us-east-1`; scan `aws_acm_certificate` there to observe it. Origins, origin access identities, IAM server certificates, functions and other CloudFront policies are not linked, so a missing link does not show that a distribution has no such dependency.

## Ownership

- A distribution belongs to the account in its ARN. One that names another account is external.
- AWS-managed cache policies are external. CloudFront defines custom policies as created in the scanned account.
- CloudFront returns no owner for an origin access control, so its ownership is unknown.

The listings return no tags, so inventory cannot tell whether CloudFormation or another tool manages an object. None of these types produces import or move suggestions. All three IDs match Terraform state directly.

A repeated or missing page, an inconsistent item count, an ARN from another partition or an unrecognized reference makes the collection incomplete. A denied first request is reported as `denied`. Neither is evidence of absence.
