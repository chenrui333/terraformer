# SPDX-License-Identifier: Apache-2.0
"""An autoscaled table with every child, an on-demand table with a replica, and a retiring table."""
import json

import aws_case
from aws_api import ACCOUNT, REGION


REPLICA = "us-east-1"
DYNAMODB, SCALING, KMS = "DynamoDB_20120810", "AnyScaleFrontendService", "TrentService"


def case(key):
    base = aws_case.case(key)
    env = base["env"]
    del env["SQS_PREFIX"]
    sts = f"sts.{REGION}.amazonaws.com"
    services = {  # host to signing scope, target prefix and content type
        f"dynamodb.{REGION}.amazonaws.com": (REGION, "dynamodb", DYNAMODB, "1.0"),
        # Requests which name an ARN use the endpoint of its account.
        f"{ACCOUNT}.ddb.{REGION}.amazonaws.com": (REGION, "dynamodb", DYNAMODB, "1.0"),
        f"dynamodb.{REPLICA}.amazonaws.com": (REPLICA, "dynamodb", DYNAMODB, "1.0"),
        f"application-autoscaling.{REGION}.amazonaws.com": (REGION, "application-autoscaling", SCALING, "1.1"),
        f"kms.{REGION}.amazonaws.com": (REGION, "kms", KMS, "1.1"),
    }
    arn = f"arn:aws:dynamodb:{REGION}:{ACCOUNT}:table"
    stream = f"{arn}/events/stream/2024-01-01T00:00:00.000"
    customer = f"arn:aws:kms:{REGION}:{ACCOUNT}:key/11111111-2222-4333-8444-555555555555"
    managed = f"arn:aws:kms:{REGION}:{ACCOUNT}:key/99999999-2222-4333-8444-555555555555"
    kinesis = f"arn:aws:kinesis:{REGION}:{ACCOUNT}:stream"

    def attribute(name, kind="S"):
        return {"AttributeName": name, "AttributeType": kind}

    def keys(hash_key, range_key=None):
        schema = [{"AttributeName": hash_key, "KeyType": "HASH"}]
        return schema + ([{"AttributeName": range_key, "KeyType": "RANGE"}] if range_key else [])

    def capacity(read, write):
        return {"ReadCapacityUnits": read, "WriteCapacityUnits": write, "NumberOfDecreasesToday": 0}

    tables = {
        "events": {
            "AttributeDefinitions": [attribute("pk"), attribute("at", "N"), attribute("user"), attribute("score", "N")],
            "KeySchema": keys("pk", "at"), "ProvisionedThroughput": capacity(12, 5),
            "GlobalSecondaryIndexes": [{
                "IndexName": "by-user", "KeySchema": keys("user", "at"), "IndexStatus": "ACTIVE",
                "Projection": {"ProjectionType": "INCLUDE", "NonKeyAttributes": ["title", "kind"]},
                "ProvisionedThroughput": capacity(4, 2), "IndexArn": f"{arn}/events/index/by-user"}],
            "LocalSecondaryIndexes": [{
                "IndexName": "by-score", "KeySchema": keys("pk", "score"), "Projection": {"ProjectionType": "KEYS_ONLY"}}],
            "StreamSpecification": {"StreamEnabled": True, "StreamViewType": "NEW_AND_OLD_IMAGES"},
            "LatestStreamArn": stream, "LatestStreamLabel": "2024-01-01T00:00:00.000",
            "SSEDescription": {"Status": "ENABLED", "SSEType": "KMS", "KMSMasterKeyArn": customer},
        },
        "sessions": {
            "AttributeDefinitions": [attribute("id"), attribute("owner")], "KeySchema": keys("id"),
            "BillingModeSummary": {"BillingMode": "PAY_PER_REQUEST"}, "ProvisionedThroughput": capacity(0, 0),
            "OnDemandThroughput": {"MaxReadRequestUnits": 100, "MaxWriteRequestUnits": 40},
            # Traffic raised this; it is not configuration.
            "WarmThroughput": {"ReadUnitsPerSecond": 15000, "WriteUnitsPerSecond": 5000, "Status": "ACTIVE"},
            "GlobalSecondaryIndexes": [{
                "IndexName": "by-owner", "KeySchema": keys("owner"), "IndexStatus": "ACTIVE", "Projection": {"ProjectionType": "ALL"},
                "ProvisionedThroughput": capacity(0, 0), "OnDemandThroughput": {"MaxReadRequestUnits": 50, "MaxWriteRequestUnits": 20},
                "WarmThroughput": {"ReadUnitsPerSecond": 13000, "WriteUnitsPerSecond": 4000, "Status": "ACTIVE"}}],
            "StreamSpecification": {"StreamEnabled": True, "StreamViewType": "NEW_AND_OLD_IMAGES"},
            "LatestStreamArn": f"{arn}/sessions/stream/2024-02-01T00:00:00.000", "LatestStreamLabel": "2024-02-01T00:00:00.000",
            "Replicas": [{"RegionName": REPLICA, "ReplicaStatus": "ACTIVE"}], "GlobalTableVersion": "2019.11.21",
            "DeletionProtectionEnabled": True, "TableClassSummary": {"TableClass": "STANDARD_INFREQUENT_ACCESS"},
        },
        "retiring": {"TableStatus": "DELETING"},
    }
    for name, table in tables.items():
        tables[name] = {"TableName": name, "TableArn": f"{arn}/{name}", "TableStatus": "ACTIVE", "TableId": name,
                        "CreationDateTime": 1700000000, "DeletionProtectionEnabled": False, "ItemCount": 7, **table}

    def document(resource):
        # Not an interpolation in the generated configuration.
        return json.dumps({"Version": "2012-10-17", "Statement": [{
            "Sid": "Reader", "Effect": "Allow", "Principal": {"AWS": f"arn:aws:iam::{ACCOUNT}:root"},
            "Action": "dynamodb:Describe*", "Resource": resource,
            "Condition": {"StringEquals": {"aws:PrincipalTag/table": "${aws:ResourceTag/table}"}}}]})

    policies = {f"{arn}/events": document(f"{arn}/events"), stream: document(stream)}

    def dynamodb(region, action, request):
        name = request.get("TableName")
        if region == REPLICA:
            if request != {"TableName": "sessions"}:
                return None
            if action == "DescribeTable":
                return {"Table": {**tables["sessions"], "TableArn": f"arn:aws:dynamodb:{REPLICA}:{ACCOUNT}:table/sessions",
                                  "LatestStreamArn": f"arn:aws:dynamodb:{REPLICA}:{ACCOUNT}:table/sessions/stream/replica",
                                  "LatestStreamLabel": "replica"}}
            if action != "DescribeContinuousBackups":
                return None
        if action == "ListTables" and request == {}:
            return {"TableNames": ["events", "retiring"], "LastEvaluatedTableName": "retiring"}
        if action == "ListTables" and request == {"ExclusiveStartTableName": "retiring"}:
            return {"TableNames": ["sessions"]}
        if action in ("ListGlobalTables", "ListExports", "ListContributorInsights") and set(request) <= {"MaxResults"}:
            return {}
        if action == "GetResourcePolicy" and set(request) == {"ResourceArn"}:
            policy = policies.get(request["ResourceArn"])
            return {"Policy": policy, "RevisionId": "1700000000000"} if policy else "PolicyNotFoundException"
        if action == "ListTagsOfResource" and set(request) == {"ResourceArn"}:
            return {"Tags": [{"Key": "Environment", "Value": "fixture"}]}
        if name not in tables or set(request) != {"TableName"}:
            return None
        if action == "DescribeTable":
            return {"Table": tables[name]}
        if name == "retiring":
            return None
        if action == "DescribeContinuousBackups":
            recovery = {"PointInTimeRecoveryStatus": "DISABLED"}
            if name == "events":
                recovery = {"PointInTimeRecoveryStatus": "ENABLED", "RecoveryPeriodInDays": 14}
            return {"ContinuousBackupsDescription": {"ContinuousBackupsStatus": "ENABLED", "PointInTimeRecoveryDescription": recovery}}
        if action == "DescribeTimeToLive":
            ttl = {"TimeToLiveStatus": "ENABLED", "AttributeName": "expires"} if name == "events" else {"TimeToLiveStatus": "DISABLED"}
            return {"TimeToLiveDescription": ttl}
        if action == "DescribeKinesisStreamingDestination":
            return {"TableName": name, "KinesisDataStreamDestinations": [] if name != "events" else [
                {"StreamArn": f"{kinesis}/former", "DestinationStatus": "DISABLED"},
                {"StreamArn": f"{kinesis}/changes", "DestinationStatus": "ACTIVE", "ApproximateCreationDateTimePrecision": "MICROSECOND"}]}
        return None

    def respond(region, target, action, request):
        if target == DYNAMODB:
            return dynamodb(region, action, request)
        if target == KMS and action == "DescribeKey" and request == {"KeyId": "alias/aws/dynamodb"}:
            return {"KeyMetadata": {"KeyId": managed.rsplit("/", 1)[1], "Arn": managed, "KeyState": "Enabled", "KeyManager": "AWS"}}
        if target == SCALING and action == "DescribeScalableTargets" and request.pop("ServiceNamespace", None) == "dynamodb":
            pages = {None: ("table/events/index/by-user", "dynamodb:index:WriteCapacityUnits", "more"),
                     "more": ("table/events", "dynamodb:table:ReadCapacityUnits", None)}
            token = request.pop("NextToken", None)
            if request or token not in pages:
                return None
            resource, dimension, following = pages[token]
            page = {"ScalableTargets": [{
                "ServiceNamespace": "dynamodb", "ResourceId": resource, "ScalableDimension": dimension, "MinCapacity": 5,
                "MaxCapacity": 50, "RoleARN": f"arn:aws:iam::{ACCOUNT}:role/scaling", "CreationTime": 1700000000}]}
            return {**page, "NextToken": following} if following else page
        return None

    def route(method, host, path, query, headers, body):
        if host == sts:
            return base["route"](method, host, path, query, headers, body)
        if host not in services or method != "POST" or path != "/" or query:
            return None
        region, service, target, version = services[host]
        auth = headers.get("Authorization", "")
        if (not auth.startswith(f"AWS4-HMAC-SHA256 Credential={env['AWS_ACCESS_KEY_ID']}/")
                or f"/{region}/{service}/aws4_request" not in auth):
            return None
        prefix, _, action = headers.get("X-Amz-Target", "").partition(".")
        result = respond(region, target, action, json.loads(body)) if prefix == target else None
        if result is None:
            return None
        content = {"Content-Type": f"application/x-amz-json-{version}"}
        if isinstance(result, str):
            return 400, {"__type": f"com.amazonaws.dynamodb.v20120810#{result}", "message": "not found"}, content
        return 200, result, content

    def identity(kind, attrs):
        if kind == "aws_dynamodb_resource_policy":
            if json.loads(attrs["policy"]) != json.loads(policies[attrs["resource_arn"]]):
                raise RuntimeError("resource policy changed")
        elif kind == "aws_dynamodb_kinesis_streaming_destination":
            if attrs["approximate_creation_date_time_precision"] != "MICROSECOND" or attrs["table_name"] != "events":
                raise RuntimeError("streaming destination lost its table or precision")
        elif attrs["id"] == "events":
            index, local = attrs["global_secondary_index"][0], attrs["local_secondary_index"][0]
            if (attrs["ttl"][0] != {"attribute_name": "expires", "enabled": True} or attrs["stream_view_type"] != "NEW_AND_OLD_IMAGES"
                    or attrs["point_in_time_recovery"][0] != {"enabled": True, "recovery_period_in_days": 14}
                    or attrs["server_side_encryption"][0]["kms_key_arn"] != customer or attrs["read_capacity"] != 12
                    or sorted(index["non_key_attributes"]) != ["kind", "title"] or index["read_capacity"] != 4
                    or local["range_key"] != "score" or attrs["tags"] != {"Environment": "fixture"}):
                raise RuntimeError("table lost an index, TTL, recovery, stream, encryption or tags")
        elif (attrs["billing_mode"] != "PAY_PER_REQUEST" or attrs["on_demand_throughput"][0]["max_read_request_units"] != 100
                or attrs["replica"][0]["region_name"] != REPLICA or attrs["deletion_protection_enabled"] is not True
                or attrs["table_class"] != "STANDARD_INFREQUENT_ACCESS"):
            raise RuntimeError("on-demand table lost its limits, replica, class or protection")
        return attrs["id"]

    actions = ("ListTables", "GetResourcePolicy", "DescribeKinesisStreamingDestination", "ListExports")
    return {
        "args": [key, "--resources=dynamodb", f"--regions={REGION}", "--profile="], "env": env,
        "sensitive": base["sensitive"], "hosts": [sts, *services], "route": route, "identity": identity,
        "expected": {"aws_dynamodb_table": ["events", "sessions"], "aws_dynamodb_resource_policy": sorted(policies),
                     "aws_dynamodb_kinesis_streaming_destination": [f"events,{kinesis}/changes"]},
        "discovery": [*(f"{DYNAMODB}.{action}" for action in actions), f"{SCALING}.DescribeScalableTargets"],
        "reads": [f"{DYNAMODB}.{action}" for action in ("DescribeTable", "DescribeTimeToLive", "DescribeContinuousBackups",
                                                        "ListTagsOfResource")],
        "deny_individually": [True, f"{DYNAMODB}.GetResourcePolicy", f"{DYNAMODB}.DescribeKinesisStreamingDestination",
                              f"{SCALING}.DescribeScalableTargets"],
    }
