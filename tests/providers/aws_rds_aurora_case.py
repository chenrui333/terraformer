# SPDX-License-Identifier: Apache-2.0
"""Aurora and Multi-AZ clusters, with members owned at the right level."""

from aws_api import ACCOUNT, REGION, query_case
from aws_xml import items, xml


def case(key):
    arn = f"arn:aws:rds:{REGION}:{ACCOUNT}"
    kms = f"arn:aws:kms:{REGION}:{ACCOUNT}:key/11111111-2222-3333-4444-555555555555"
    # The provider derives a conflicting name prefix from this generated suffix.
    aurora = "fixture-aurora-20240102030405000000000001"
    multi_az = "fixture-multi-az"
    pending_password = "fixture-pending-cluster-password"
    version = "8.0.mysql_aurora.3.10.0"

    def cluster(name, engine, members, **extra):
        return {
            "DBClusterIdentifier": name, "DBClusterArn": f"{arn}:cluster:{name}", "Engine": engine, "Status": "available",
            "DbClusterResourceId": f"cluster-{name.upper()}", "EngineMode": "provisioned",
            "AvailabilityZones": items("AvailabilityZone", *(REGION + zone for zone in "abc")),
            "AutoMinorVersionUpgrade": True, "BackupRetentionPeriod": 7, "CopyTagsToSnapshot": True,
            "DatabaseInsightsMode": "standard", "DatabaseName": "orders", "MasterUsername": "fixture_admin",
            "DBSubnetGroup": "fixture-private", "DeletionProtection": True, "HttpEndpointEnabled": False,
            "Endpoint": f"{name}.cluster.example.test", "ReaderEndpoint": f"{name}.cluster-ro.example.test",
            "HostedZoneId": "Z1FIXTURE", "IAMDatabaseAuthenticationEnabled": True, "KmsKeyId": kms, "StorageEncrypted": True,
            "NetworkType": "IPV4", "PreferredBackupWindow": "03:00-03:30",
            "PreferredMaintenanceWindow": "sun:04:00-sun:04:30",
            "DBClusterMembers": items("DBClusterMember", *(
                {"DBInstanceIdentifier": member, "IsClusterWriter": index == 0} for index, member in enumerate(members))),
            "VpcSecurityGroups": items("VpcSecurityGroupMembership", {"VpcSecurityGroupId": "sg-0123456789abcdef0", "Status": "active"}),
            "TagList": items("Tag", {"Key": "Environment", "Value": "fixture"}), **extra,
        }

    clusters = {
        aurora: cluster(
            aurora, "aurora-mysql", ["fixture-writer", "fixture-reader"], EngineVersion=version, Port=3306,
            AllocatedStorage=1, DBClusterParameterGroup="default.aurora-mysql8.0", LocalWriteForwardingStatus="enabled",
            EnabledCloudwatchLogsExports=items("member", "audit", "error"),
            PendingModifiedValues={"MasterUserPassword": pending_password},
            MasterUserSecret={"SecretArn": f"arn:aws:secretsmanager:{REGION}:{ACCOUNT}:secret:rds!cluster-aurora",
                              "SecretStatus": "active", "KmsKeyId": kms},
            # Zero minimum capacity enables auto-pause and must not be dropped.
            ServerlessV2ScalingConfiguration={"MinCapacity": 0, "MaxCapacity": 4, "SecondsUntilAutoPause": 600}),
        multi_az: cluster(
            multi_az, "postgres", [f"{multi_az}-instance-{n}" for n in (1, 2, 3)], EngineVersion="16.4", Port=5432,
            AllocatedStorage=100, Iops=3000, StorageType="gp3", DBClusterInstanceClass="db.m6gd.large",
            DBClusterParameterGroup="default.postgres16", PubliclyAccessible=False, MonitoringInterval=0,
            PerformanceInsightsEnabled=False),
    }

    def member(name, cluster_id, engine, tier=1):
        return {
            "DBInstanceIdentifier": name, "DBInstanceArn": f"{arn}:db:{name}", "DbiResourceId": f"db-{name.upper().replace('-', '')}",
            "DBClusterIdentifier": cluster_id, "DBInstanceClass": "db.serverless", "DBInstanceStatus": "available",
            "Engine": engine, "EngineVersion": version if engine == "aurora-mysql" else "16.4",
            "AvailabilityZone": REGION + "a", "AutoMinorVersionUpgrade": True, "CACertificateIdentifier": "rds-ca-rsa2048-g1",
            "CopyTagsToSnapshot": False, "DBSubnetGroup": {"DBSubnetGroupName": "fixture-private"},
            "DBParameterGroups": items("DBParameterGroup", {"DBParameterGroupName": "default.aurora-mysql8.0"}),
            "Endpoint": {"Address": f"{name}.example.test", "Port": 3306, "HostedZoneId": "Z1FIXTURE"},
            "KmsKeyId": kms, "StorageEncrypted": True, "MonitoringInterval": 0, "NetworkType": "IPV4",
            "PerformanceInsightsEnabled": False, "PreferredBackupWindow": "03:00-03:30",
            "PreferredMaintenanceWindow": "sun:05:00-sun:05:30", "PromotionTier": tier, "PubliclyAccessible": False,
            "TagList": items("Tag", {"Key": "Environment", "Value": "fixture"}),
        }

    members = {name: member(name, aurora, "aurora-mysql", tier) for tier, name in enumerate(("fixture-writer", "fixture-reader"))}
    # RDS replaces Multi-AZ members itself; DocumentDB has its own resources.
    managed = [*(member(f"{multi_az}-instance-{n}", multi_az, "postgres") for n in (1, 2, 3)),
               member("fixture-documents-1", "fixture-documents", "docdb")]

    empty = {
        "DescribeDBClusterSnapshots": "DBClusterSnapshots", "DescribeDBSnapshots": "DBSnapshots",
        "DescribeDBProxies": "DBProxies", "DescribeDBSubnetGroups": "DBSubnetGroups",
        "DescribeOptionGroups": "OptionGroupsList", "DescribeEventSubscriptions": "EventSubscriptionsList",
        "DescribeGlobalClusters": "GlobalClusters",
    }

    def respond(action, params):
        if action in empty and not params:
            return f"<{empty[action]}/>"
        if action == "DescribeGlobalClusters" and params in (
            {"Filters.Filter.1.Name": "db-cluster-id", "Filters.Filter.1.Values.Value.1": c["DBClusterArn"]}
            for c in clusters.values()
        ):
            return "<GlobalClusters/>"
        if action == "DescribeDBParameterGroups" and not params:
            return xml(DBParameterGroups=items("DBParameterGroup", {
                "DBParameterGroupName": "fixture-graph", "DBParameterGroupFamily": "neptune1.3"}))
        if action == "DescribeDBClusterParameterGroups" and not params:
            return xml(DBClusterParameterGroups=items("DBClusterParameterGroup", {
                "DBClusterParameterGroupName": "fixture-documents", "DBParameterGroupFamily": "docdb5.0"}))
        if action == "DescribeDBClusterEndpoints" and not params:
            return xml(DBClusterEndpoints=items("DBClusterEndpointList", {
                "DBClusterIdentifier": aurora, "EndpointType": "WRITER", "Status": "available"}))
        if action == "DescribeDBClusters":
            if not params:
                return xml(DBClusters=items(
                    "DBCluster", cluster("fixture-documents", "docdb", ["fixture-documents-1"]),
                    cluster("fixture-old", "aurora-mysql", [], Status="deleting"), clusters[aurora]), Marker="clusters-2")
            if params == {"Marker": "clusters-2"}:
                return xml(DBClusters=items("DBCluster", clusters[multi_az]))
            if set(params) == {"DBClusterIdentifier"} and params["DBClusterIdentifier"] in clusters:
                return xml(DBClusters=items("DBCluster", clusters[params["DBClusterIdentifier"]]))
        if action == "DescribeDBInstances":
            if not params:
                return xml(DBInstances=items("DBInstance", *managed), Marker="instances-2")
            if params == {"Marker": "instances-2"}:
                return xml(DBInstances=items("DBInstance", *members.values()))
            if set(params) == {"DBInstanceIdentifier"} and params["DBInstanceIdentifier"] in members:
                return xml(DBInstances=items("DBInstance", members[params["DBInstanceIdentifier"]]))
        return None

    def identity(kind, attrs):
        if kind == "aws_rds_cluster":
            capacity = attrs["serverlessv2_scaling_configuration"]
            return "|".join(str(value) for value in (
                attrs["id"], attrs["engine"], attrs["manage_master_user_password"], attrs["master_password"],
                attrs["enable_local_write_forwarding"], attrs["skip_final_snapshot"],
                capacity[0]["min_capacity"] if capacity else None, len(attrs["cluster_members"])))
        return "|".join(str(attrs[name]) for name in ("id", "cluster_identifier", "writer", "promotion_tier"))

    result = query_case(
        key, "rds", "rds", respond,
        expected={
            "aws_rds_cluster": [f"{aurora}|aurora-mysql|True|None|True|False|0|2", f"{multi_az}|postgres|None|None|False|False|None|3"],
            "aws_rds_cluster_instance": [f"fixture-reader|{aurora}|False|1", f"fixture-writer|{aurora}|True|0"],
        },
        discovery=["DescribeDBClusters", "DescribeDBInstances"],
        reads=["DescribeDBClusters", "DescribeDBInstances", "DescribeGlobalClusters"],
    )
    result["identity"] = identity
    result["sensitive"].append(pending_password)
    return result
