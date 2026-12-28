# SPDX-License-Identifier: Apache-2.0
"""A provisioned and an on-demand stream, and an enhanced fan-out consumer."""

from aws_api import ACCOUNT, REGION
from aws_json import json_case


def case(key):
    arn = f"arn:aws:kinesis:{REGION}:{ACCOUNT}:stream/"
    orders, clicks = "fixture-orders", "fixture-clicks"
    consumer = f"{arn}{orders}/consumer/fixture-reports:1700000000"
    kms = f"arn:aws:kms:{REGION}:{ACCOUNT}:key/c780d554-9980-4c7a-8ebd-39b3765d2baf"
    streams = {
        orders: {"OpenShardCount": 4, "RetentionPeriodHours": 48, "EncryptionType": "KMS", "KeyId": kms, "ConsumerCount": 1,
                 "EnhancedMonitoring": [{"ShardLevelMetrics": ["IncomingBytes"]}], "StreamModeDetails": {"StreamMode": "PROVISIONED"}},
        clicks: {"OpenShardCount": 7, "RetentionPeriodHours": 24, "EncryptionType": "NONE", "ConsumerCount": 0,
                 "EnhancedMonitoring": [{"ShardLevelMetrics": []}], "StreamModeDetails": {"StreamMode": "ON_DEMAND"}},
    }
    reader = {"ConsumerARN": consumer, "ConsumerName": "fixture-reports", "ConsumerStatus": "ACTIVE", "ConsumerCreationTimestamp": 1700000000}

    def respond(operation, request):
        if operation == "ListStreams":
            if request == {}:
                return {"StreamNames": [orders], "HasMoreStreams": True}
            return {"StreamNames": [clicks], "HasMoreStreams": False} if request == {"ExclusiveStartStreamName": orders} else None
        if operation == "DescribeLimits" and request == {}:  # The plan of an on-demand stream checks its quota.
            return {"ShardLimit": 500, "OpenShardCount": 11, "OnDemandStreamCount": 1, "OnDemandStreamCountLimit": 50}
        name = request.get("StreamName") or request.get("StreamARN", "").removeprefix(arn)
        if operation == "DescribeStreamSummary" and name in streams:
            return {"StreamDescriptionSummary": {"StreamName": name, "StreamARN": arn + name, "StreamStatus": "ACTIVE",
                                                 "StreamCreationTimestamp": 1700000000, "MaxRecordSizeInKiB": 1024, **streams[name]}}
        if operation == "ListTagsForStream" and name in streams:
            return {"Tags": [{"Key": "Environment", "Value": "fixture"}], "HasMoreTags": False}
        if operation == "ListTagsForResource" and request.get("ResourceARN") in (consumer, *(arn + name for name in streams)):
            return {"Tags": [{"Key": "Environment", "Value": "fixture"}]}
        if operation == "ListStreamConsumers" and name in streams:
            return {"Consumers": [reader] if name == orders else []}
        if operation == "DescribeStreamConsumer" and request == {"ConsumerARN": consumer}:
            return {"ConsumerDescription": {**reader, "StreamARN": arn + orders}}
        if operation == "GetResourcePolicy" and request.get("ResourceARN") in (consumer, *(arn + name for name in streams)):
            return {"Policy": ""}
        return None

    def identity(kind, attrs):
        if kind == "aws_kinesis_stream":
            source = streams[attrs["name"]]
            provisioned = source["StreamModeDetails"]["StreamMode"] == "PROVISIONED"
            if (attrs["retention_period"], attrs["encryption_type"], attrs["shard_count"] or 0) != (
                    source["RetentionPeriodHours"], source["EncryptionType"], source["OpenShardCount"] if provisioned else 0):
                raise RuntimeError("stream lost its retention, encryption or shards")
            return attrs["name"]
        if attrs["stream_arn"] != arn + orders:
            raise RuntimeError("consumer lost its stream")
        return attrs["id"]

    result = json_case(
        key, "kinesis", "Kinesis_20131202", respond,
        expected={"aws_kinesis_stream": sorted(streams), "aws_kinesis_stream_consumer": [consumer]},
        discovery=["ListStreams", "DescribeStreamSummary", "ListStreamConsumers", "GetResourcePolicy"],
        reads=["DescribeStreamSummary", "DescribeStreamConsumer"])
    # Requests that name an ARN go to an endpoint of the account.
    control, regional = f"{ACCOUNT}.control-kinesis.{REGION}.amazonaws.com", f"kinesis.{REGION}.amazonaws.com"
    route = result["route"]
    result["hosts"].append(control)
    result["route"] = lambda method, host, *rest: route(method, regional if host == control else host, *rest)
    result["identity"] = identity
    return result
