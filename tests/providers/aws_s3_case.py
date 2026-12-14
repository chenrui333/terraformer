# SPDX-License-Identifier: Apache-2.0

from aws_api import ACCOUNT, REGION, XML, api_case


def case(key):
    # A dotted name forces HTTPS path-style addressing, separating ListBuckets
    # from bucket reads even when the runner records only the request path.
    bucket = "fixture.inventory.example.test"
    control = f"{ACCOUNT}.s3-control.{REGION}.amazonaws.com"
    tag_path = f"/v20180820/tags/arn:aws:s3:::{bucket}"
    owner = "1" * 64
    namespace = "http://s3.amazonaws.com/doc/2006-03-01/"
    configs = {
        "acl": f"""<AccessControlPolicy xmlns="{namespace}"><Owner><ID>{owner}</ID></Owner>
          <AccessControlList><Grant><Grantee xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance" xsi:type="CanonicalUser">
          <ID>{owner}</ID></Grantee><Permission>FULL_CONTROL</Permission></Grant></AccessControlList></AccessControlPolicy>""",
        "accelerate": "<AccelerateConfiguration/>",
        "logging": "<BucketLoggingStatus/>",
        "notification": "<NotificationConfiguration/>",
        "requestPayment": "<RequestPaymentConfiguration><Payer>BucketOwner</Payer></RequestPaymentConfiguration>",
        "versioning": "<VersioningConfiguration/>",
        "publicAccessBlock": """<PublicAccessBlockConfiguration><BlockPublicAcls>true</BlockPublicAcls>
          <BlockPublicPolicy>true</BlockPublicPolicy><IgnorePublicAcls>true</IgnorePublicAcls>
          <RestrictPublicBuckets>true</RestrictPublicBuckets></PublicAccessBlockConfiguration>""",
        "encryption": """<ServerSideEncryptionConfiguration><Rule><ApplyServerSideEncryptionByDefault>
          <SSEAlgorithm>AES256</SSEAlgorithm></ApplyServerSideEncryptionByDefault>
          <BucketKeyEnabled>false</BucketKeyEnabled></Rule></ServerSideEncryptionConfiguration>""",
    }
    missing = {
        "cors": "NoSuchCORSConfiguration", "lifecycle": "NoSuchLifecycleConfiguration",
        "object-lock": "ObjectLockConfigurationNotFoundError", "ownershipControls": "OwnershipControlsNotFoundError",
        "policy": "NoSuchBucketPolicy", "replication": "ReplicationConfigurationNotFoundError",
        "website": "NoSuchWebsiteConfiguration",
    }
    collections = {
        "analytics": "Analytics", "intelligent-tiering": "IntelligentTiering",
        "inventory": "Inventory", "metrics": "Metrics",
    }

    def handle(method, host, path, query, body):
        if body:
            return None
        if host == control:
            if method == "GET" and path == tag_path and not query:
                return 200, ("<ListTagsForResourceResult><Tags><Tag><Key>Environment</Key>"
                             "<Value>fixture</Value></Tag></Tags></ListTagsForResourceResult>"), XML
            return None
        if method == "GET" and path == "/":
            if query.get("max-buckets") != ["1000"] or query.get("x-id") != ["ListBuckets"]:
                return None
            if "continuation-token" not in query:
                name, region, token = "fixture.other.example.test", "us-east-1", "<ContinuationToken>buckets-2</ContinuationToken>"
            elif query["continuation-token"] == ["buckets-2"]:
                name, region, token = bucket, REGION, ""
            else:
                return None
            return 200, f"""<ListAllMyBucketsResult xmlns="{namespace}"><Buckets><Bucket>
              <Name>{name}</Name><BucketRegion>{region}</BucketRegion>
              <CreationDate>2024-01-01T00:00:00Z</CreationDate></Bucket></Buckets>{token}</ListAllMyBucketsResult>""", XML
        if path not in (f"/{bucket}", f"/{bucket}/"):
            return None
        if method == "HEAD" and not query:
            return 200, b"", {"x-amz-bucket-region": REGION}
        if method != "GET":
            return None
        for param, kind in collections.items():
            operation = f"ListBucket{kind}Configurations"
            if query == {param: [""], "x-id": [operation]}:
                return 200, f"<{operation}Result><IsTruncated>false</IsTruncated></{operation}Result>", XML
        if len(query) != 1:
            return None
        param = next(iter(query))
        if query[param] != [""]:
            return None
        if param in configs:
            return 200, configs[param], XML
        if param in missing:
            return 404, f"<Error><Code>{missing[param]}</Code><Message>Not configured</Message></Error>", XML
        return None

    return api_case(
        key, "s3", "s3", handle, extra_hosts=[control],
        expected={"aws_s3_bucket": [bucket], "aws_s3_bucket_public_access_block": [bucket],
                  "aws_s3_bucket_server_side_encryption_configuration": [bucket]},
        discovery=["/"], reads=[tag_path],
    )
