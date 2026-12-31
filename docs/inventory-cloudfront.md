# CloudFront inventory

CloudFront is a global service. Scan it with `--region global`, separately from regional types. Set the profile or SDK region to a region in the intended partition (default `us-east-1`), and use snapshot version 2 to record that partition:

```sh
terraformer inventory aws --profile audit --region global --snapshot-version 2 \
  --types aws_cloudfront_distribution,aws_cloudfront_origin_access_control,aws_cloudfront_cache_policy,aws_cloudfront_origin_request_policy,aws_cloudfront_response_headers_policy > edge.json
```

| Type | Inventory ID | Read permission beyond caller verification |
| --- | --- | --- |
| `aws_cloudfront_distribution` | Distribution ID | `cloudfront:ListDistributions` |
| `aws_cloudfront_origin_access_control` | Origin access control ID | `cloudfront:ListOriginAccessControls` |
| `aws_cloudfront_cache_policy` | Cache policy ID | `cloudfront:ListCachePolicies` |
| `aws_cloudfront_origin_request_policy` | Policy ID | `cloudfront:ListOriginRequestPolicies` |
| `aws_cloudfront_response_headers_policy` | Policy ID | `cloudfront:ListResponseHeadersPolicies` |
| `aws_cloudfront_function` | Function name | `cloudfront:ListFunctions` |
| `aws_cloudfront_key_group` | Key group ID | `cloudfront:ListKeyGroups` |
| `aws_cloudfront_key_value_store` | Store UUID; `terraform import` takes the name | `cloudfront:ListKeyValueStores` |
| `aws_cloudfront_public_key` | Public key ID | `cloudfront:ListPublicKeys` |
| `aws_cloudfront_realtime_log_config` | Configuration ARN | `cloudfront:ListRealtimeLogConfigs` |
| `aws_cloudfront_monitoring_subscription` | Distribution ID | `cloudfront:ListDistributions`, `cloudfront:GetMonitoringSubscription` |

## What is recorded

- **Distributions:** deployment status, enabled and staging flags, price class, HTTP version, IPv6 and the web ACL name. The name comes from the web ACL's ARN; the rest of the ARN is not recorded, because its account and generated ID differ between accounts. A replacement web ACL with the same name is therefore not reported as drift. `web_acl_name` is `(not set)` without a web ACL and stays unrecorded for AWS WAF Classic, which reports only a generated ID. Distributions that are still deploying are included, although `terraformer import` skips them. Multi-tenant distributions (connection mode `tenant-only`) are left out because `aws_cloudfront_distribution` cannot manage them.
- **Origin access controls:** origin type, signing behavior and signing protocol.
- **Cache policies:** minimum, default and maximum TTL, compression flags, and whether headers, cookies and query strings are part of the cache key. The names of those headers, cookies and query strings are not recorded. A TTL that CloudFront omits stays unrecorded, because its default depends on the other TTLs.
- **Origin request policies:** how cookies, headers and query strings reach the origin, not their names.
- **Response headers policies:** whether CORS is configured, its credentials flag and maximum age, which security headers are set, the frame option, the HSTS maximum age, server timing, and the number of custom and removed headers. Origins, header names and header values are not recorded.
- **Functions:** runtime, status and number of key value stores, as the development stage reports them. The code is never requested.
- **Key groups and public keys:** the number of keys in a group, and a SHA-256 fingerprint of each public key.
- **Key value stores:** the status. Keys and values are never requested.
- **Real-time log configurations:** sampling rate, field names, number of endpoints, and links to the streams and roles.
- **Monitoring subscriptions:** whether real-time metrics are on. This needs one read per distribution, including those that only serve tenants. A distribution without a subscription has no row.

`ListDistributions` returns whole distributions, including **origin custom header values**, which are often shared secrets. Inventory discards them, along with origins, domain names, aliases, path patterns, comments, trusted signers and key groups. AWS has no permission that hides only the header values, so treat the scanning role as able to read them.

## Relationships

A distribution links to the origin access controls of its origins, the cache, origin request and response headers policies of its default and ordered cache behaviors, and its ACM certificate. The certificate link keeps the certificate's own region, usually `us-east-1`; scan `aws_acm_certificate` there to observe it. Origins, origin access identities, IAM server certificates, functions and continuous deployment policies are not linked, so a missing link does not show that a distribution has no such dependency.

## Ownership

- A distribution belongs to the account in its ARN. One that names another account is external.
- AWS-managed policies are external. CloudFront defines custom policies as created in the scanned account.
- CloudFront returns no owner for an origin access control, a key group or a public key, so their ownership is unknown.

The listings return no tags, so inventory cannot tell whether CloudFormation or another tool manages an object. None of these types produces import or move suggestions. All of these IDs match Terraform state directly.

A repeated or missing page, an inconsistent item count, an ARN from another partition or an unrecognized reference makes the collection incomplete. A denied first request is reported as `denied`. Neither is evidence of absence.
