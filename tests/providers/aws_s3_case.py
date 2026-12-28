# SPDX-License-Identifier: Apache-2.0

from aws_api import ACCOUNT, REGION, XML, adoptable, api_case


def case(key):
    # A dotted name forces HTTPS path-style addressing, separating ListBuckets
    # from bucket reads even when the runner records only the request path.
    bucket = "fixture.inventory.example.test"
    control = f"{ACCOUNT}.s3-control.{REGION}.amazonaws.com"
    tag_path = f"/v20180820/tags/arn:aws:s3:::{bucket}"
    owner = "1" * 64
    namespace = "http://s3.amazonaws.com/doc/2006-03-01/"
    source_key = f"arn:aws:kms:{REGION}:{ACCOUNT}:key/c780d554-9980-4c7a-8ebd-39b3765d2baf"
    replica_key = f"arn:aws:kms:us-east-1:{ACCOUNT}:key/b0d72cd6-b9ef-49e4-9510-85620fcdb97e"
    role = f"arn:aws:iam::{ACCOUNT}:role/fixture-replication"
    destination = "arn:aws:s3:::fixture.archive.example.test"
    configs = {
        "acl": f"""<AccessControlPolicy xmlns="{namespace}"><Owner><ID>{owner}</ID></Owner>
          <AccessControlList><Grant><Grantee xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance" xsi:type="CanonicalUser">
          <ID>{owner}</ID></Grantee><Permission>FULL_CONTROL</Permission></Grant></AccessControlList></AccessControlPolicy>""",
        "accelerate": "<AccelerateConfiguration/>",
        "logging": "<BucketLoggingStatus/>",
        "notification": "<NotificationConfiguration/>",
        "requestPayment": "<RequestPaymentConfiguration><Payer>BucketOwner</Payer></RequestPaymentConfiguration>",
        "versioning": "<VersioningConfiguration><Status>Enabled</Status></VersioningConfiguration>",
        "lifecycle": f"""<LifecycleConfiguration xmlns="{namespace}"><Rule><ID>expire-logs</ID>
          <Filter><Prefix>logs/</Prefix></Filter><Status>Enabled</Status>
          <Expiration><Days>90</Days></Expiration></Rule></LifecycleConfiguration>""",
        "replication": f"""<ReplicationConfiguration xmlns="{namespace}">
          <Role>{role}</Role><Rule><ID>archive</ID><Priority>10</Priority>
          <Filter><Prefix>archive/</Prefix></Filter><Status>Enabled</Status>
          <DeleteMarkerReplication><Status>Disabled</Status></DeleteMarkerReplication>
          <SourceSelectionCriteria><SseKmsEncryptedObjects><Status>Enabled</Status></SseKmsEncryptedObjects></SourceSelectionCriteria>
          <Destination><Bucket>{destination}</Bucket><StorageClass>STANDARD_IA</StorageClass>
          <EncryptionConfiguration><ReplicaKmsKeyID>{replica_key}</ReplicaKmsKeyID></EncryptionConfiguration>
          </Destination></Rule></ReplicationConfiguration>""",
        "publicAccessBlock": """<PublicAccessBlockConfiguration><BlockPublicAcls>true</BlockPublicAcls>
          <BlockPublicPolicy>true</BlockPublicPolicy><IgnorePublicAcls>true</IgnorePublicAcls>
          <RestrictPublicBuckets>true</RestrictPublicBuckets></PublicAccessBlockConfiguration>""",
        "encryption": f"""<ServerSideEncryptionConfiguration><Rule><ApplyServerSideEncryptionByDefault>
          <SSEAlgorithm>aws:kms</SSEAlgorithm><KMSMasterKeyID>{source_key}</KMSMasterKeyID></ApplyServerSideEncryptionByDefault>
          <BucketKeyEnabled>true</BucketKeyEnabled></Rule></ServerSideEncryptionConfiguration>""",
    }
    missing = {
        "cors": "NoSuchCORSConfiguration",
        "object-lock": "ObjectLockConfigurationNotFoundError", "ownershipControls": "OwnershipControlsNotFoundError",
        "website": "NoSuchWebsiteConfiguration", "tagging": "NoSuchTagSet",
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
            if query.get("bucket-region") == [REGION]:  # Adoption asks for one region.
                name, region, token = bucket, REGION, ""
            elif "continuation-token" not in query:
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
        if param == "policy":
            return 200, {"Version": "2012-10-17", "Statement": [{
                "Sid": "RequireTLS", "Effect": "Deny", "Principal": "*", "Action": "s3:GetObject",
                "Resource": f"arn:aws:s3:::{bucket}/*", "Condition": {"Bool": {"aws:SecureTransport": "false"}},
            }]}
        if param == "lifecycle":
            return 200, configs[param], {**XML, "x-amz-transition-default-minimum-object-size": "all_storage_classes_128K"}
        if param in configs:
            return 200, configs[param], XML
        if param in missing:
            return 404, f"<Error><Code>{missing[param]}</Code><Message>Not configured</Message></Error>", XML
        return None

    def identity(kind, attrs):
        if kind == "aws_s3_bucket_replication_configuration":
            rule = attrs["rule"][0]
            dest = rule["destination"][0]
            if (attrs["role"] != role or attrs["bucket"] != bucket or rule["filter"][0]["prefix"] != "archive/"
                    or rule["priority"] != 10 or rule["delete_marker_replication"][0]["status"] != "Disabled"
                    or rule["source_selection_criteria"][0]["sse_kms_encrypted_objects"][0]["status"] != "Enabled"
                    or dest["bucket"] != destination or dest["storage_class"] != "STANDARD_IA"
                    or dest["encryption_configuration"][0]["replica_kms_key_id"] != replica_key):
                raise RuntimeError("replication selection, ownership or destination key changed")
        elif kind == "aws_s3_bucket_server_side_encryption_configuration":
            rule = attrs["rule"][0]
            if not rule["bucket_key_enabled"] or rule["apply_server_side_encryption_by_default"][0]["kms_master_key_id"] != source_key:
                raise RuntimeError("lost source bucket key")
        return attrs["id"]

    def check_hcl(files):
        text = "\n".join(files.values())
        if text.count(replica_key) != 1 or text.count(source_key) != 1 or text.count(role) != 1:
            raise RuntimeError("missing or duplicated split bucket configuration")

    result = api_case(
        key, "s3", "s3", handle, extra_hosts=[control],
        expected={"aws_s3_bucket": [bucket], "aws_s3_bucket_public_access_block": [bucket],
                  "aws_s3_bucket_policy": [bucket], "aws_s3_bucket_versioning": [bucket],
                  "aws_s3_bucket_lifecycle_configuration": [bucket],
                  "aws_s3_bucket_replication_configuration": [bucket],
                  "aws_s3_bucket_server_side_encryption_configuration": [bucket]},
        discovery=["/", "replication", "encryption"], reads=[tag_path, "replication", "encryption"],
    )
    def request_name(host, path, query):
        if host == f"sts.{REGION}.amazonaws.com":
            return "GetCallerIdentity"
        return next(iter(query)) if query.keys() & {"replication", "encryption"} else path

    result["request_name"] = request_name
    result["identity"] = identity
    result["check_hcl"] = check_hcl
    return adoptable(result, {"aws_s3_bucket": [bucket]}, inspect_tags=True)
