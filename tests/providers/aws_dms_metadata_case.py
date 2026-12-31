# SPDX-License-Identifier: Apache-2.0
"""DMS subnet groups, event subscriptions and serverless replications. No endpoint is read."""
import json

from aws_api import ACCOUNT, REGION, adoptable
from aws_json import json_case


def case(key):
    arn = f"arn:aws:dms:{REGION}:{ACCOUNT}"
    topic = f"arn:aws:sns:{REGION}:{ACCOUNT}:fixture-alerts"
    kms = f"arn:aws:kms:{REGION}:{ACCOUNT}:key/11111111-2222-4333-8444-555555555555"
    subnets = ["subnet-0123456789abcdef0", "subnet-0123456789abcdef1"]
    network = {
        "ReplicationSubnetGroupIdentifier": "fixture-private", "ReplicationSubnetGroupDescription": "Private subnets",
        "VpcId": "vpc-0123456789abcdef0", "SubnetGroupStatus": "Complete", "SupportedNetworkTypes": ["IPV4"],
        "Subnets": [{"SubnetIdentifier": subnet, "SubnetStatus": "Active", "SubnetAvailabilityZone": {"Name": REGION + zone}}
                    for subnet, zone in zip(subnets, "ab")]}

    def subscription(name, source, categories, sources, enabled=True, status="active"):
        return {"CustSubscriptionId": name, "CustomerAwsId": ACCOUNT, "SnsTopicArn": topic, "Status": status, "Enabled": enabled,
                "SourceType": source, "EventCategoriesList": categories, "SourceIdsList": sources}

    subscriptions = [subscription("fixture-instances", "replication-instance", ["failover", "low storage"], ["fixture-migration"]),
                     # No categories means every category.
                     subscription("fixture-tasks", "replication-task", [], [], enabled=False)]
    mappings = {"rules": [{"rule-type": "selection", "rule-id": "1", "rule-name": "orders", "rule-action": "include",
                           "object-locator": {"schema-name": "orders", "table-name": "%"}}]}

    def settings(logging):
        # AWS always reports the log destination and context, even without logging.
        return {"FullLoadSettings": {"MaxFullLoadSubTasks": 8, "TargetTablePrepMode": "DO_NOTHING"}, "CharacterSetSettings": None,
                "Logging": {"EnableLogging": logging, "EnableLogContext": logging, "CloudWatchLogGroup": None, "CloudWatchLogStream": None,
                            "LogComponents": [{"Id": "SOURCE_CAPTURE", "Severity": "LOGGER_SEVERITY_DEFAULT"}]}}

    replications = [{
        "ReplicationConfigIdentifier": name, "ReplicationConfigArn": f"{arn}:replication-config:{name.upper()}", "ReplicationType": kind,
        "SourceEndpointArn": f"{arn}:endpoint:SOURCE", "TargetEndpointArn": f"{arn}:endpoint:TARGET",
        "TableMappings": json.dumps(mappings), "ReplicationSettings": json.dumps(settings(logging)),
        "ComputeConfig": {"MinCapacityUnits": 2, "MaxCapacityUnits": 16, "MultiAZ": False, "KmsKeyId": kms,
                          "PreferredMaintenanceWindow": "sun:03:00-sun:04:00", "ReplicationSubnetGroupId": "fixture-private",
                          "VpcSecurityGroupIds": ["sg-0123456789abcdef0"]},
    } for name, kind, logging in (("audit", "cdc", False), ("orders", "full-load-and-cdc", True))]
    collections = {  # response field, provider lookup, rows and one which is not importable
        "DescribeReplicationSubnetGroups": (
            "ReplicationSubnetGroups", {json.dumps({"Filters": [{"Name": "replication-subnet-group-id", "Values": ["fixture-private"]}]}): network},
            {**network, "ReplicationSubnetGroupIdentifier": "managed", "IsReadOnly": True}),
        "DescribeEventSubscriptions": (
            "EventSubscriptionsList", {json.dumps({"SubscriptionName": row["CustSubscriptionId"]}): row for row in subscriptions},
            subscription("retired", "replication-task", ["failure"], [], status="deleting")),
        "DescribeReplicationConfigs": (
            "ReplicationConfigs", {json.dumps({"Filters": [{"Name": "replication-config-arn", "Values": [row["ReplicationConfigArn"]]}]}): row
                                   for row in replications},
            {**replications[0], "ReplicationConfigArn": f"{arn}:replication-config:MANAGED", "IsReadOnly": True}),
    }
    tagged = [f"{arn}:subgrp:fixture-private", *(f"{arn}:es:{row['CustSubscriptionId']}" for row in subscriptions),
              *(row["ReplicationConfigArn"] for row in replications)]

    def respond(action, request):
        if action == "ListTagsForResource" and request.get("ResourceArn") in tagged:
            return {"TagList": [{"Key": "Environment", "Value": "fixture"}]}
        if action not in collections:
            return None
        field, rows, skipped = collections[action]
        if not request:
            return {field: [skipped], "Marker": "more"}
        if request == {"Marker": "more"}:
            return {field: list(rows.values())}
        row = rows.get(json.dumps(request))
        return {field: [row]} if row else None

    def identity(kind, attrs):
        if attrs["tags"] != {"Environment": "fixture"}:
            raise RuntimeError("lost DMS tags")
        if kind == "aws_dms_replication_subnet_group":
            if (sorted(attrs["subnet_ids"]) != subnets or attrs["replication_subnet_group_description"] != "Private subnets"
                    or attrs["vpc_id"] != network["VpcId"]):
                raise RuntimeError("subnet group lost its network")
        elif kind == "aws_dms_event_subscription":
            row = next(row for row in subscriptions if row["CustSubscriptionId"] == attrs["id"])
            if ((attrs["source_type"], attrs["enabled"], attrs["sns_topic_arn"]) != (row["SourceType"], row["Enabled"], topic)
                    or sorted(attrs["event_categories"]) != row["EventCategoriesList"] or (attrs["source_ids"] or []) != row["SourceIdsList"]):
                raise RuntimeError("event subscription lost its scope, topic or state")
        else:
            row = next(row for row in replications if row["ReplicationConfigArn"] == attrs["id"])
            compute = attrs["compute_config"][0]
            if ((attrs["replication_config_identifier"], attrs["replication_type"], attrs["source_endpoint_arn"], attrs["target_endpoint_arn"])
                    != (row["ReplicationConfigIdentifier"], row["ReplicationType"], row["SourceEndpointArn"], row["TargetEndpointArn"])
                    or json.loads(attrs["table_mappings"]) != mappings
                    or (compute["min_capacity_units"], compute["max_capacity_units"], compute["kms_key_id"]) != (2, 16, kms)
                    or compute["replication_subnet_group_id"] != "fixture-private"
                    or compute["vpc_security_group_ids"] != ["sg-0123456789abcdef0"]):
                raise RuntimeError("serverless replication lost its endpoints, mappings or capacity")
        return attrs["id"]

    def check_hcl(files):
        text = "\n".join(files.values())
        if "CloudWatchLog" in text or not all(value in text for value in ("SOURCE_CAPTURE", "EnableLogContext", "MaxFullLoadSubTasks")):
            raise RuntimeError("replication settings kept read-only fields or lost configuration")

    expected = {"aws_dms_replication_subnet_group": ["fixture-private"],
                "aws_dms_event_subscription": ["fixture-instances", "fixture-tasks"],
                "aws_dms_replication_config": [row["ReplicationConfigArn"] for row in replications]}
    fixture = json_case(
        key, "dms", "AmazonDMSv20160101", respond, expected=expected,
        flags=[f"--filter=Type={kind.removeprefix('aws_')};Name=tags.Environment;Value=fixture" for kind in expected],
        discovery=[*collections], reads=[*collections, "ListTagsForResource"])
    fixture["identity"] = identity
    fixture["check_hcl"] = check_hcl
    fixture["imports"] = {(kind, identifier): identifier for kind, identifiers in expected.items() for identifier in identifiers}
    return adoptable(fixture, {"aws_dms_replication_subnet_group": ["fixture-private"]})
