# SPDX-License-Identifier: Apache-2.0
"""Bucket access lists. The provider accepts a canned name or the grants, not both."""

from aws_api import ACCOUNT, REGION, XML, api_case


def case(key):
    # Dotted names force path-style requests.
    canned, granted, private = (f"fixture.{name}.example.test" for name in ("downloads", "partner", "internal"))
    control = f"{ACCOUNT}.s3-control.{REGION}.amazonaws.com"
    tags = {f"/v20180820/tags/arn:aws:s3:::{bucket}" for bucket in (canned, granted, private)}
    owner, partner = "1" * 64, "2" * 64
    everyone = "http://acs.amazonaws.com/groups/global/AllUsers"
    namespace = "http://s3.amazonaws.com/doc/2006-03-01/"

    def grant(kind, value, permission):
        field = "URI" if kind == "Group" else "ID"
        return f"""<Grant><Grantee xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance" xsi:type="{kind}">
          <{field}>{value}</{field}></Grantee><Permission>{permission}</Permission></Grant>"""

    full = grant("CanonicalUser", owner, "FULL_CONTROL")
    grants = {canned: full + grant("Group", everyone, "READ"),
              granted: full + grant("CanonicalUser", partner, "READ") + grant("CanonicalUser", partner, "READ_ACP"), private: full}
    preferred = "<OwnershipControls><Rule><ObjectOwnership>BucketOwnerPreferred</ObjectOwnership></Rule></OwnershipControls>"
    configs = {"accelerate": "<AccelerateConfiguration/>", "logging": "<BucketLoggingStatus/>", "notification": "<NotificationConfiguration/>",
               "requestPayment": "<RequestPaymentConfiguration><Payer>BucketOwner</Payer></RequestPaymentConfiguration>",
               "versioning": "<VersioningConfiguration/>", "ownershipControls": preferred}
    missing = {"cors": "NoSuchCORSConfiguration", "encryption": "ServerSideEncryptionConfigurationNotFoundError",
               "lifecycle": "NoSuchLifecycleConfiguration", "object-lock": "ObjectLockConfigurationNotFoundError",
               "policy": "NoSuchBucketPolicy", "publicAccessBlock": "NoSuchPublicAccessBlockConfiguration",
               "replication": "ReplicationConfigurationNotFoundError", "website": "NoSuchWebsiteConfiguration"}
    collections = {"analytics": "Analytics", "intelligent-tiering": "IntelligentTiering", "inventory": "Inventory", "metrics": "Metrics"}

    def handle(method, host, path, query, body):
        if body:
            return None
        if host == control:
            known = method == "GET" and path in tags and not query
            return (200, "<ListTagsForResourceResult><Tags/></ListTagsForResourceResult>", XML) if known else None
        if path == "/" and method == "GET" and query.get("x-id") == ["ListBuckets"]:
            entries = "".join(f"<Bucket><Name>{name}</Name><BucketRegion>{REGION}</BucketRegion></Bucket>" for name in grants)
            return 200, f'<ListAllMyBucketsResult xmlns="{namespace}"><Buckets>{entries}</Buckets></ListAllMyBucketsResult>', XML
        bucket = path.strip("/")
        if bucket not in grants:
            return None
        if method == "HEAD" and not query:
            return 200, b"", {"x-amz-bucket-region": REGION}
        for param, kind in collections.items():
            operation = f"ListBucket{kind}Configurations"
            if query == {param: [""], "x-id": [operation]}:
                return 200, f"<{operation}Result><IsTruncated>false</IsTruncated></{operation}Result>", XML
        if method != "GET" or len(query) != 1 or next(iter(query.values())) != [""]:
            return None
        param = next(iter(query))
        if param == "acl":
            return 200, (f'<AccessControlPolicy xmlns="{namespace}"><Owner><ID>{owner}</ID></Owner>'
                         f"<AccessControlList>{grants[bucket]}</AccessControlList></AccessControlPolicy>"), XML
        if param in configs:
            return 200, configs[param], XML
        if param in missing:
            return 404, f"<Error><Code>{missing[param]}</Code><Message>Not configured</Message></Error>", XML
        return None

    def identity(kind, attrs):
        if kind == "aws_s3_bucket_acl" and attrs["bucket"] == granted:
            found = sorted((entry["permission"], entry["grantee"][0]["id"]) for entry in attrs["access_control_policy"][0]["grant"])
            if found != [("FULL_CONTROL", owner), ("READ", partner), ("READ_ACP", partner)]:
                raise RuntimeError("bucket access list lost a grant")
        return attrs["id"]

    def check_hcl(files):
        text = "\n".join(files.values())
        # The default access list is not configuration.
        if text.count('resource "aws_s3_bucket_acl"') != 2 or text.count("access_control_policy") != 1 or text.count("public-read") != 1:
            raise RuntimeError("each access list needs either a name or its grants")

    buckets = sorted(grants)
    result = api_case(
        key, "s3", "s3", handle, extra_hosts=[control],
        expected={"aws_s3_bucket": buckets, "aws_s3_bucket_acl": [f"{canned},public-read", granted],
                  "aws_s3_bucket_ownership_controls": buckets},
        discovery=["ListBuckets", "acl"], reads=["acl", "ownershipControls"])
    result.update(identity=identity, check_hcl=check_hcl,
                  request_name=lambda host, path, query: "ListBuckets" if path == "/" else next(iter(query), path))
    return result
