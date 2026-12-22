# SPDX-License-Identifier: Apache-2.0
"""Manual snapshots next to those owned by RDS and AWS Backup."""

from aws_api import ACCOUNT, REGION, query_case
from aws_xml import items, xml


def case(key):
    arn = f"arn:aws:rds:{REGION}:{ACCOUNT}"
    shared = "210987654321"

    def snapshot(name, kind="manual"):
        return {
            "DBSnapshotIdentifier": name, "DBSnapshotArn": f"{arn}:snapshot:{name}", "DBInstanceIdentifier": "fixture-orders",
            "SnapshotType": kind, "Status": "available", "Engine": "postgres", "EngineVersion": "16.4",
            "AllocatedStorage": 50, "AvailabilityZone": REGION + "a", "Encrypted": False, "Port": 5432,
            "LicenseModel": "postgresql-license", "OptionGroupName": "default:postgres-16", "StorageType": "gp3",
            "VpcId": "vpc-0123456789abcdef0", "TagList": items("Tag", {"Key": "Environment", "Value": "fixture"}),
        }

    def cluster_snapshot(name, kind="manual", engine="aurora-postgresql"):
        return {
            "DBClusterSnapshotIdentifier": name, "DBClusterSnapshotArn": f"{arn}:cluster-snapshot:{name}",
            "DBClusterIdentifier": "fixture-aurora", "SnapshotType": kind, "Status": "available", "Engine": engine,
            "EngineVersion": "16.4", "AllocatedStorage": 1, "StorageEncrypted": False, "Port": 0,
            "AvailabilityZones": items("AvailabilityZone", REGION + "a", REGION + "b"), "VpcId": "vpc-0123456789abcdef0",
            "LicenseModel": "postgresql-license", "TagList": items("Tag", {"Key": "Environment", "Value": "fixture"}),
        }

    empty = {
        "DescribeDBClusters": "DBClusters", "DescribeDBInstances": "DBInstances", "DescribeDBProxies": "DBProxies",
        "DescribeDBParameterGroups": "DBParameterGroups", "DescribeDBSubnetGroups": "DBSubnetGroups",
        "DescribeOptionGroups": "OptionGroupsList", "DescribeEventSubscriptions": "EventSubscriptionsList",
        "DescribeGlobalClusters": "GlobalClusters", "DescribeDBClusterEndpoints": "DBClusterEndpoints",
        "DescribeDBClusterParameterGroups": "DBClusterParameterGroups",
    }

    def respond(action, params):
        if action in empty and not params:
            return f"<{empty[action]}/>"
        if action == "DescribeDBSnapshots":
            if not params:
                return xml(DBSnapshots=items("DBSnapshot", snapshot("rds:fixture-orders-2024-01-02-03-04", "automated"),
                                             snapshot("awsbackup:job-fixture", "awsbackup")), Marker="snapshots-2")
            if params in ({"Marker": "snapshots-2"}, {"DBSnapshotIdentifier": "fixture-release"}):
                return xml(DBSnapshots=items("DBSnapshot", snapshot("fixture-release")))
        if action == "DescribeDBClusterSnapshots":
            if not params:
                return xml(DBClusterSnapshots=items(
                    "DBClusterSnapshot", cluster_snapshot("rds:fixture-aurora-2024-01-02-03-04", "automated"),
                    cluster_snapshot("awsbackup:job-fixture", "awsbackup"),
                    cluster_snapshot("fixture-documents", engine="docdb")), Marker="snapshots-2")
            if params in ({"Marker": "snapshots-2"}, {"DBClusterSnapshotIdentifier": "fixture-aurora-release"}):
                return xml(DBClusterSnapshots=items("DBClusterSnapshot", cluster_snapshot("fixture-aurora-release")))
        if action == "DescribeDBSnapshotAttributes" and params == {"DBSnapshotIdentifier": "fixture-release"}:
            return xml(DBSnapshotAttributesResult={
                "DBSnapshotIdentifier": "fixture-release", "DBSnapshotAttributes": items("DBSnapshotAttribute", {
                    "AttributeName": "restore", "AttributeValues": items("AttributeValue", shared)})})
        if action == "DescribeDBClusterSnapshotAttributes" and params == {"DBClusterSnapshotIdentifier": "fixture-aurora-release"}:
            return xml(DBClusterSnapshotAttributesResult={
                "DBClusterSnapshotIdentifier": "fixture-aurora-release",
                "DBClusterSnapshotAttributes": items("DBClusterSnapshotAttribute", {
                    "AttributeName": "restore", "AttributeValues": items("AttributeValue", shared)})})
        return None

    def identity(kind, attrs):
        source = "db_instance_identifier" if kind == "aws_db_snapshot" else "db_cluster_identifier"
        return "|".join([attrs["id"], attrs[source], attrs["snapshot_type"], *attrs["shared_accounts"]])

    result = query_case(
        key, "rds", "rds", respond,
        expected={
            "aws_db_snapshot": [f"fixture-release|fixture-orders|manual|{shared}"],
            "aws_db_cluster_snapshot": [f"fixture-aurora-release|fixture-aurora|manual|{shared}"],
        },
        discovery=["DescribeDBSnapshots", "DescribeDBClusterSnapshots"],
        reads=["DescribeDBSnapshots", "DescribeDBClusterSnapshots", "DescribeDBSnapshotAttributes",
               "DescribeDBClusterSnapshotAttributes"],
    )
    result["identity"] = identity
    return result
