# SPDX-License-Identifier: Apache-2.0
"""Customer-owned DMS inventory with role and Secrets Manager authentication."""

import json

from aws_api import ACCOUNT, REGION, unchanged_after
from aws_json import json_case


def case(key):
    arn = f"arn:aws:dms:{REGION}:{ACCOUNT}"
    kms = f"arn:aws:kms:{REGION}:{ACCOUNT}:key/c780d554-9980-4c7a-8ebd-39b3765d2baf"
    secret = f"arn:aws:secretsmanager:{REGION}:{ACCOUNT}:secret:platform/fixture-abC123"
    reader = f"arn:aws:iam::{ACCOUNT}:role/fixture-reader"
    writer = f"arn:aws:iam::{ACCOUNT}:role/fixture-writer"
    instance = {
        "ReplicationInstanceIdentifier": "fixture-migration", "ReplicationInstanceArn": f"{arn}:rep:INSTANCE",
        "ReplicationInstanceStatus": "available", "ReplicationInstanceClass": "dms.t3.medium",
        "ReplicationSubnetGroup": {"ReplicationSubnetGroupIdentifier": "fixture-private"},
        "VpcSecurityGroups": [{"VpcSecurityGroupId": "sg-0123456789abcdef0", "Status": "active"}],
        "AllocatedStorage": 100, "EngineVersion": "3.5.4", "AutoMinorVersionUpgrade": True,
        "KmsKeyId": kms, "PubliclyAccessible": False, "MultiAZ": True, "AvailabilityZone": f"{REGION}a", "NetworkType": "IPV4",
        "PreferredMaintenanceWindow": "sun:03:00-sun:04:00",
    }
    source = {
        "EndpointIdentifier": "fixture-orders", "EndpointArn": f"{arn}:endpoint:SOURCE", "EndpointType": "SOURCE",
        "EngineName": "mysql", "Status": "active", "SslMode": "require", "KmsKeyId": kms,
        "MySQLSettings": {"SecretsManagerSecretId": secret, "SecretsManagerAccessRoleArn": reader,
                          "DatabaseName": "orders", "EventsPollInterval": 7},
    }
    target = {
        "EndpointIdentifier": "fixture-archive", "EndpointArn": f"{arn}:endpoint:TARGET", "EndpointType": "TARGET",
        "EngineName": "dynamodb", "Status": "active", "SslMode": "none", "KmsKeyId": kms,
        "DynamoDbSettings": {"ServiceAccessRoleArn": writer},
    }
    mappings = {"rules": [{"rule-type": "selection", "rule-id": "1", "rule-name": "orders", "rule-action": "include",
                           "object-locator": {"schema-name": "orders", "table-name": "line_items"}}]}
    settings = {"FullLoadSettings": {"MaxFullLoadSubTasks": 4, "TargetTablePrepMode": "DO_NOTHING"}}
    task = {
        "ReplicationTaskIdentifier": "fixture-copy", "ReplicationTaskArn": f"{arn}:task:COPY", "Status": "stopped",
        "MigrationType": "full-load-and-cdc", "ReplicationInstanceArn": instance["ReplicationInstanceArn"],
        "SourceEndpointArn": source["EndpointArn"], "TargetEndpointArn": target["EndpointArn"],
        "TableMappings": json.dumps(mappings), "ReplicationTaskSettings": json.dumps(settings),
    }
    inventory = {
        "ReplicationInstances": ("ReplicationInstance", "replication-instance-id", [instance],
                                 {**instance, "ReplicationInstanceIdentifier": "old", "ReplicationInstanceStatus": "deleting"}),
        "Endpoints": ("Endpoint", "endpoint-id", [source, target],
                      {**source, "EndpointIdentifier": "managed", "IsReadOnly": True}),
        "ReplicationTasks": ("ReplicationTask", "replication-task-id", [task],
                             {**task, "ReplicationTaskIdentifier": "failed", "Status": "failed"}),
    }
    empty = {"DescribeReplicationSubnetGroups": "ReplicationSubnetGroups", "DescribeCertificates": "Certificates",
             "DescribeEventSubscriptions": "EventSubscriptionsList", "DescribeReplicationConfigs": "ReplicationConfigs"}
    tagged = {row[prefix + "Arn"] for prefix, _, rows, _ in inventory.values() for row in rows}

    def respond(action, request):
        if action == "ListTagsForResource" and request.get("ResourceArn") in tagged:
            return {"TagList": [{"Key": "Environment", "Value": "fixture"}]}
        if action in empty and not request:
            return {empty[action]: []}
        field = action.removeprefix("Describe")
        if field in inventory and action.startswith("Describe"):
            prefix, selector, rows, skipped = inventory[field]
            if not request:
                return {field: [skipped], "Marker": field + "-2"}
            if request == {"Marker": field + "-2"}:
                return {field: rows}
            for row in rows:
                if request == {"Filters": [{"Name": selector, "Values": [row[prefix + "Identifier"]]}]}:
                    return {field: [row]}
        return None

    def identity(kind, attrs):
        if attrs["tags"] != {"Environment": "fixture"}:
            raise RuntimeError("lost DMS tags")
        if kind == "aws_dms_replication_instance":
            if (attrs["replication_instance_arn"] != instance["ReplicationInstanceArn"] or attrs["kms_key_arn"] != kms
                    or not attrs["multi_az"] or attrs["publicly_accessible"] or attrs["replication_subnet_group_id"] != "fixture-private"
                    or attrs["vpc_security_group_ids"] != ["sg-0123456789abcdef0"]):
                raise RuntimeError("lost replication instance placement or encryption")
        elif kind == "aws_dms_endpoint":
            if attrs.get("password") or attrs["kms_key_arn"] != kms:
                raise RuntimeError("unexpected endpoint credentials or key")
            if attrs["id"] == source["EndpointIdentifier"]:
                if (attrs["endpoint_arn"] != source["EndpointArn"] or attrs["endpoint_type"] != "source"
                        or attrs["secrets_manager_arn"] != secret or attrs["secrets_manager_access_role_arn"] != reader
                        or attrs["mysql_settings"][0]["events_poll_interval"] != 7):
                    raise RuntimeError("lost source secret reference or MySQL settings")
            elif (attrs["endpoint_arn"] != target["EndpointArn"] or attrs["endpoint_type"] != "target"
                  or attrs["service_access_role"] != writer):
                raise RuntimeError("lost DynamoDB target role")
        elif (attrs["start_replication_task"] is not False or attrs["migration_type"] != "full-load-and-cdc"
              or attrs["replication_instance_arn"] != instance["ReplicationInstanceArn"]
              or attrs["source_endpoint_arn"] != source["EndpointArn"] or attrs["target_endpoint_arn"] != target["EndpointArn"]
              or json.loads(attrs["table_mappings"]) != mappings or json.loads(attrs["replication_task_settings"]) != settings):
            raise RuntimeError("lost task relationships or configuration")
        return attrs["id"]

    def check_hcl(files):
        text = "\n".join(files.values())
        if "password" in text or not all(value in text for value in (secret, reader, writer, kms, "line_items", "MaxFullLoadSubTasks")):
            raise RuntimeError("DMS configuration omitted references or exposed credentials")

    actions = ["Describe" + field for field in inventory]
    result = json_case(key, "dms", "AmazonDMSv20160101", respond,
                       expected={"aws_dms_replication_instance": ["fixture-migration"],
                                 "aws_dms_endpoint": ["fixture-archive", "fixture-orders"],
                                 "aws_dms_replication_task": ["fixture-copy"]},
                       discovery=[*actions, *empty], reads=[*actions, "ListTagsForResource"])
    result["identity"] = identity
    result["check_hcl"] = check_hcl
    result["check_changes"] = unchanged_after({
        "a Multi-AZ instance fails over": (instance, {**instance, "AvailabilityZone": f"{REGION}b"}),
    })
    return result
