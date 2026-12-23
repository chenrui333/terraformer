# SPDX-License-Identifier: Apache-2.0
"""S3 migration settings without bucket policy, ACL, object or report reads."""

from aws_api import ACCOUNT, REGION, XML, api_case


def case(key):
    bucket = "fixture-migration"
    service = f"s3.{REGION}.amazonaws.com"
    host = f"{bucket}.{service}"
    destination = "arn:aws:s3:::fixture-reports"
    lock = """<ObjectLockConfiguration><ObjectLockEnabled>Enabled</ObjectLockEnabled>
      <Rule><DefaultRetention><Mode>GOVERNANCE</Mode><Days>30</Days></DefaultRetention></Rule></ObjectLockConfiguration>"""
    settings = {
        "analytics": ("Analytics", "analytics_configuration", "usage", f"""
          <StorageClassAnalysis><DataExport><OutputSchemaVersion>V_1</OutputSchemaVersion><Destination>
          <S3BucketDestination><Format>CSV</Format><BucketAccountId>{ACCOUNT}</BucketAccountId>
          <Bucket>{destination}</Bucket><Prefix>analysis/</Prefix></S3BucketDestination>
          </Destination></DataExport></StorageClassAnalysis>"""),
        "intelligent-tiering": ("IntelligentTiering", "intelligent_tiering_configuration", "cold", """
          <Status>Disabled</Status><Tiering><Days>90</Days><AccessTier>ARCHIVE_ACCESS</AccessTier></Tiering>
          <Tiering><Days>180</Days><AccessTier>DEEP_ARCHIVE_ACCESS</AccessTier></Tiering>"""),
        "inventory": ("Inventory", "inventory", "weekly", f"""
          <Destination><S3BucketDestination><AccountId>{ACCOUNT}</AccountId><Bucket>{destination}</Bucket>
          <Format>Parquet</Format><Prefix>weekly/</Prefix></S3BucketDestination></Destination>
          <IsEnabled>false</IsEnabled><IncludedObjectVersions>All</IncludedObjectVersions>
          <OptionalFields><Field>Size</Field></OptionalFields><Schedule><Frequency>Weekly</Frequency></Schedule>"""),
        "metrics": ("Metrics", "metric", "requests", ""),
    }

    def handle(method, hostname, path, query, body):
        if method != "GET" or body or path != "/":
            return None
        if hostname == service and query == {"max-buckets": ["1000"], "x-id": ["ListBuckets"]}:
            return 200, f"""<ListAllMyBucketsResult><Buckets><Bucket><Name>fixture-denied</Name></Bucket>
              <Bucket><Name>{bucket}</Name><BucketRegion>{REGION}</BucketRegion></Bucket></Buckets></ListAllMyBucketsResult>""", XML
        if hostname != host:
            return None
        if query == {"object-lock": [""]}:
            return 200, lock, XML
        for param, (kind, _, name, fields) in settings.items():
            tag = f"{kind}Configuration"
            config = f"<{tag}><Id>{name}</Id><Filter><Prefix>source/</Prefix></Filter>{fields}</{tag}>"
            if query == {param: [""], "x-id": [f"GetBucket{tag}"], "id": [name]}:
                return 200, config, XML
            listing = {param: [""], "x-id": [f"ListBucket{tag}s"]}
            if query == listing:
                return 200, (f"<List{tag}sResult><IsTruncated>true</IsTruncated>"
                             f"<NextContinuationToken>next</NextContinuationToken></List{tag}sResult>"), XML
            if query == {**listing, "continuation-token": ["next"]}:
                return 200, f"<List{tag}sResult><IsTruncated>false</IsTruncated>{config}</List{tag}sResult>", XML
        return None

    def operation(hostname, path, query):
        if hostname == host:
            return query.get("x-id", ["ObjectLock"])[0]
        return "ListBuckets" if hostname == service else path

    def identity(kind, attrs):
        if attrs["bucket"] != bucket:
            raise RuntimeError("configuration belongs to another bucket")
        if kind == "aws_s3_bucket_object_lock_configuration":
            retention = attrs["rule"][0]["default_retention"][0]
            if retention["mode"] != "GOVERNANCE" or retention["days"] != 30:
                raise RuntimeError("wrong object lock retention")
            return attrs["id"]
        if attrs["filter"][0]["prefix"] != "source/" or attrs["id"] != f'{bucket}:{attrs["name"]}':
            raise RuntimeError("configuration identity or filter changed")
        if kind == "aws_s3_bucket_inventory":
            if (attrs["enabled"] is not False or attrs["schedule"][0]["frequency"] != "Weekly"
                    or attrs["destination"][0]["bucket"][0]["bucket_arn"] != destination):
                raise RuntimeError("wrong inventory delivery")
        if kind == "aws_s3_bucket_analytics_configuration":
            export = attrs["storage_class_analysis"][0]["data_export"][0]
            if export["destination"][0]["s3_bucket_destination"][0]["bucket_arn"] != destination:
                raise RuntimeError("wrong analytics export")
        if kind == "aws_s3_bucket_intelligent_tiering_configuration":
            tiers = {item["access_tier"]: item["days"] for item in attrs["tiering"]}
            if attrs["status"] != "Disabled" or tiers != {"ARCHIVE_ACCESS": 90, "DEEP_ARCHIVE_ACCESS": 180}:
                raise RuntimeError("wrong archive tiers")
        return attrs["id"]

    expected = {f"aws_s3_bucket_{kind}": [f"{bucket}:{name}"] for _, kind, name, _ in settings.values()}
    expected["aws_s3_bucket_object_lock_configuration"] = [bucket]
    result = api_case(key, "s3", "s3", handle, extra_hosts=[host], expected=expected,
                      flags=[f"--filter=Type={kind};Name=bucket;Value={bucket}" for kind in expected],
                      discovery=["ListBuckets", "ObjectLock", *(f"ListBucket{k}Configurations" for k, *_ in settings.values())],
                      reads=["ObjectLock", *(f"GetBucket{k}Configuration" for k, *_ in settings.values())])
    result.update(identity=identity, request_name=operation)
    return result
