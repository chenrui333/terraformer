# SPDX-License-Identifier: Apache-2.0
"""Account-local public access settings and an owned VPC access point."""

from aws_api import ACCOUNT, XML, api_case


def case(key):
    region, name, bucket = "us-east-1", "fixture-private", "fixture-migration"
    host = f"{ACCOUNT}.s3-control.{region}.amazonaws.com"
    root = "/v20180820"
    block = f"{root}/configuration/publicAccessBlock"
    points = f"{root}/accesspoint"
    point = f"{points}/{name}"
    policy = f"{point}/policy"
    arn = f"arn:aws:s3:{region}:{ACCOUNT}:accesspoint/{name}"
    tags = f"{root}/tags/{arn}"
    vpc = "vpc-0123456789abcdef0"
    flags = """<PublicAccessBlockConfiguration><BlockPublicAcls>true</BlockPublicAcls>
        <IgnorePublicAcls>true</IgnorePublicAcls><BlockPublicPolicy>false</BlockPublicPolicy>
        <RestrictPublicBuckets>false</RestrictPublicBuckets></PublicAccessBlockConfiguration>"""
    bucket_owner = "210987654321"
    fields = f"""<Name>{name}</Name><Bucket>{bucket}</Bucket><BucketAccountId>{bucket_owner}</BucketAccountId>
        <AccessPointArn>{arn}</AccessPointArn><NetworkOrigin>VPC</NetworkOrigin>
        <VpcConfiguration><VpcId>{vpc}</VpcId></VpcConfiguration>"""

    local_name = "fixture-local"
    local = fields.replace(name, local_name).replace(bucket, "local-bucket").replace(bucket_owner, ACCOUNT)

    def handle(method, hostname, path, query, body):
        if method != "GET" or hostname != host or body:
            return None
        if path == points:
            if not query:
                foreign = fields.replace(name, "fixture-foreign").replace(f":{ACCOUNT}:", f":{bucket_owner}:")
                return 200, (f"<ListAccessPointsResult><AccessPointList><AccessPoint>{foreign}</AccessPoint></AccessPointList>"
                             "<NextToken>next</NextToken></ListAccessPointsResult>"), XML
            if query == {"nextToken": ["next"]}:
                return 200, (f"<ListAccessPointsResult><AccessPointList><AccessPoint>{fields}</AccessPoint>"
                             f"<AccessPoint>{local}</AccessPoint></AccessPointList></ListAccessPointsResult>"), XML
        if query:
            return None
        if path == block:
            return 200, flags, XML
        if path == point:
            return 200, f"<GetAccessPointResult>{fields}{flags}</GetAccessPointResult>", XML
        if path == point.replace(name, local_name):
            return 200, f"<GetAccessPointResult>{local}{flags}</GetAccessPointResult>", XML
        if path in (policy, policy.replace(name, local_name)):
            return 404, "<ErrorResponse><Error><Code>NoSuchAccessPointPolicy</Code></Error></ErrorResponse>", XML
        if path in (tags, tags.replace(name, local_name)):
            return 200, "<ListTagsForResourceResult><Tags><Tag><Key>Name</Key><Value>private</Value></Tag></Tags></ListTagsForResourceResult>", XML
        return None

    def identity(kind, attrs):
        config = attrs
        if kind == "aws_s3_access_point":
            expected_point = ((arn.replace(name, local_name), "local-bucket", ACCOUNT) if attrs["name"] == local_name
                              else (arn, bucket, bucket_owner))
            if ((attrs["arn"], attrs["bucket"], attrs["bucket_account_id"]) != expected_point
                    or attrs["vpc_configuration"][0]["vpc_id"] != vpc or attrs["tags"] != {"Name": "private"}):
                raise RuntimeError("wrong access point owner or VPC")
            config = attrs["public_access_block_configuration"][0]
        actual = tuple(config[field] for field in ("block_public_acls", "ignore_public_acls", "block_public_policy", "restrict_public_buckets"))
        if attrs["account_id"] != ACCOUNT or actual != (True, True, False, False):
            raise RuntimeError("wrong public access settings")
        return attrs["id"]

    expected = {"aws_s3_access_point": [f"{ACCOUNT}:{local_name}", f"{ACCOUNT}:{name}"], "aws_s3_account_public_access_block": [ACCOUNT]}
    result = api_case(key, "s3control", "s3", handle, extra_hosts=[host], region=region, expected=expected,
                      flags=[f"--filter=Type={kind};Name=account_id;Value={ACCOUNT}" for kind in expected],
                      discovery=[block, points, point, policy], reads=[block, point, policy, tags])
    result["identity"] = identity
    return result
