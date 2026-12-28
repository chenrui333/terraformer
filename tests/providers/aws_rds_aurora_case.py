# SPDX-License-Identifier: Apache-2.0
"""Aurora and Multi-AZ clusters, with members owned at the right level."""

from aws_api import ACCOUNT, REGION, adoptable, query_case
from aws_xml import items, xml


def case(key):
    arn = f"arn:aws:rds:{REGION}:{ACCOUNT}"
    kms = f"arn:aws:kms:{REGION}:{ACCOUNT}:key/11111111-2222-3333-4444-555555555555"
    # The provider derives a conflicting name prefix from this generated suffix.
    aurora = "fixture-aurora-20240102030405000000000001"
    multi_az = "fixture-multi-az"
    pending_password = "fixture-pending-cluster-password"
    version = "8.0.mysql_aurora.3.10.0"
    primary = "fixture-primary"
    global_id = "fixture-global"
    role = f"arn:aws:iam::{ACCOUNT}:role/data/export"
    secondary = f"arn:aws:rds:us-east-1:{ACCOUNT}:cluster:fixture-secondary"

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
        primary: cluster(
            primary, "aurora-mysql", ["fixture-primary-writer"], EngineVersion=version, Port=3306,
            AllocatedStorage=1, DBClusterParameterGroup="default.aurora-mysql8.0",
            AssociatedRoles=items("DBClusterRole", {"RoleArn": role, "Status": "ACTIVE", "FeatureName": "s3Export"})),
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

    global_cluster = {
        "GlobalClusterIdentifier": global_id, "GlobalClusterResourceId": "cluster-FIXTUREGLOBAL",
        "GlobalClusterArn": f"arn:aws:rds::{ACCOUNT}:global-cluster:{global_id}",
        "Engine": "aurora-mysql", "EngineVersion": version, "DatabaseName": "orders", "Status": "available",
        "DeletionProtection": True, "StorageEncrypted": True, "Endpoint": "fixture-global.example.test",
        "GlobalClusterMembers": items("GlobalClusterMember", {"DBClusterArn": secondary, "IsWriter": False},
                                      {"DBClusterArn": clusters[primary]["DBClusterArn"], "IsWriter": True}),
        "TagList": items("Tag", {"Key": "Environment", "Value": "fixture"}),
    }

    def endpoint(name, kind, **members):
        return {"DBClusterEndpointIdentifier": name, "DBClusterIdentifier": aurora, "Status": "available",
                "DBClusterEndpointArn": f"{arn}:cluster-endpoint:{name}", "Endpoint": f"{name}.example.test",
                "EndpointType": "CUSTOM", "CustomEndpointType": kind, **members}

    endpoints = {
        "fixture-report": endpoint("fixture-report", "READER", StaticMembers=items("member", "fixture-reader")),
        "fixture-app": endpoint("fixture-app", "ANY", ExcludedMembers=items("member", "fixture-reader")),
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
    members["fixture-primary-writer"] = member("fixture-primary-writer", primary, "aurora-mysql", 0)
    # RDS replaces Multi-AZ members itself; DocumentDB has its own resources.
    managed = [*(member(f"{multi_az}-instance-{n}", multi_az, "postgres") for n in (1, 2, 3)),
               member("fixture-documents-1", "fixture-documents", "docdb")]

    empty = {
        "DescribeDBClusterSnapshots": "DBClusterSnapshots", "DescribeDBSnapshots": "DBSnapshots",
        "DescribeDBProxies": "DBProxies", "DescribeDBSubnetGroups": "DBSubnetGroups",
        "DescribeOptionGroups": "OptionGroupsList", "DescribeEventSubscriptions": "EventSubscriptionsList",
    }

    def respond(action, params):
        if action in empty and not params:
            return f"<{empty[action]}/>"
        if action == "DescribeGlobalClusters":
            if not params:
                foreign = {**global_cluster, "GlobalClusterIdentifier": "fixture-remote",
                           "GlobalClusterMembers": items("GlobalClusterMember", {"DBClusterArn": secondary, "IsWriter": True})}
                deleting = {**global_cluster, "GlobalClusterIdentifier": "fixture-old", "Status": "deleting"}
                switching = {**global_cluster, "GlobalClusterIdentifier": "fixture-switch", "FailoverState": {"Status": "pending"}}
                return xml(GlobalClusters=items("GlobalClusterMember", foreign, deleting, switching), Marker="global-2")
            if params in ({"Marker": "global-2"}, {"GlobalClusterIdentifier": global_id}):
                return xml(GlobalClusters=items("GlobalClusterMember", global_cluster))
            for name, db in clusters.items():
                if params == {"Filters.Filter.1.Name": "db-cluster-id", "Filters.Filter.1.Values.Value.1": db["DBClusterArn"]}:
                    return xml(GlobalClusters=items("GlobalClusterMember", global_cluster)) if name == primary else "<GlobalClusters/>"
        if action == "DescribeDBParameterGroups" and not params:
            return xml(DBParameterGroups=items("DBParameterGroup", {
                "DBParameterGroupName": "fixture-graph", "DBParameterGroupFamily": "neptune1.3"}))
        if action == "DescribeDBClusterParameterGroups" and not params:
            return xml(DBClusterParameterGroups=items("DBClusterParameterGroup", {
                "DBClusterParameterGroupName": "fixture-documents", "DBParameterGroupFamily": "docdb5.0"}))
        if action == "DescribeDBClusterEndpoints":
            if not params:
                return xml(DBClusterEndpoints=items("DBClusterEndpointList",
                           {**endpoints["fixture-app"], "DBClusterEndpointIdentifier": "writer", "EndpointType": "WRITER"},
                           endpoint("fixture-invalid", "WRITER"), endpoint("fixture-old", "ANY", Status="deleting")),
                           Marker="endpoints-2")
            if params == {"Marker": "endpoints-2"}:
                return xml(DBClusterEndpoints=items("DBClusterEndpointList", *endpoints.values()))
            name = params.get("DBClusterEndpointIdentifier")
            if name in endpoints and params == {"DBClusterEndpointIdentifier": name}:
                return xml(DBClusterEndpoints=items("DBClusterEndpointList", endpoints[name]))
        if action == "ListTagsForResource" and params.get("ResourceName") in {e["DBClusterEndpointArn"] for e in endpoints.values()}:
            return xml(TagList=items("Tag", {"Key": "Environment", "Value": "fixture"}))
        if action == "DescribeDBClusters":
            if not params:
                return xml(DBClusters=items(
                    "DBCluster", cluster("fixture-documents", "docdb", ["fixture-documents-1"]),
                    cluster("fixture-old", "aurora-mysql", [], Status="deleting"), clusters[aurora]), Marker="clusters-2")
            if params == {"Marker": "clusters-2"}:
                return xml(DBClusters=items("DBCluster", clusters[multi_az], clusters[primary]))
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
        if kind == "aws_rds_cluster_role_association":
            if attrs["db_cluster_identifier"] != primary or attrs["role_arn"] != role or attrs["feature_name"] != "s3Export":
                raise RuntimeError("incorrect cluster role association")
            return attrs["id"]
        if kind == "aws_rds_cluster_endpoint":
            if attrs["cluster_identifier"] != aurora or attrs["tags"] != {"Environment": "fixture"}:
                raise RuntimeError("custom endpoint lost cluster or tags")
            return "|".join([attrs["id"], attrs["custom_endpoint_type"], ",".join(attrs["static_members"] or []),
                             ",".join(attrs["excluded_members"] or [])])
        if kind == "aws_rds_global_cluster":
            members = {m["db_cluster_arn"]: m["is_writer"] for m in attrs["global_cluster_members"]}
            if (members != {clusters[primary]["DBClusterArn"]: True, secondary: False} or not attrs["storage_encrypted"]
                    or not attrs["deletion_protection"] or attrs["tags"] != {"Environment": "fixture"}):
                raise RuntimeError("global database lost membership or protection")
            return attrs["id"]
        if kind == "aws_rds_cluster":
            if attrs["id"] == primary and (attrs["global_cluster_identifier"] != global_id or attrs["iam_roles"] != [role]):
                raise RuntimeError("lost global database or IAM role during refresh")
            capacity = attrs["serverlessv2_scaling_configuration"]
            return "|".join(str(value) for value in (
                attrs["id"], attrs["engine"], attrs["manage_master_user_password"], attrs["master_password"],
                attrs["enable_local_write_forwarding"], attrs["skip_final_snapshot"],
                capacity[0]["min_capacity"] if capacity else None, len(attrs["cluster_members"])))
        return "|".join(str(attrs[name]) for name in ("id", "cluster_identifier", "writer", "promotion_tier"))

    result = query_case(
        key, "rds", "rds", respond,
        expected={
            "aws_rds_cluster": [f"{aurora}|aurora-mysql|True|None|True|False|0|2", f"{multi_az}|postgres|None|None|False|False|None|3",
                                f"{primary}|aurora-mysql|None|None|False|False|None|1"],
            "aws_rds_cluster_instance": [f"fixture-primary-writer|{primary}|True|0", f"fixture-reader|{aurora}|False|1",
                                         f"fixture-writer|{aurora}|True|0"],
            "aws_rds_cluster_role_association": [f"{primary},{role}"],
            "aws_rds_cluster_endpoint": ["fixture-app|ANY||fixture-reader", "fixture-report|READER|fixture-reader|"],
            "aws_rds_global_cluster": [global_id],
        },
        discovery=["DescribeDBClusters", "DescribeDBInstances", "DescribeGlobalClusters", "DescribeDBClusterEndpoints"],
        reads=["DescribeDBClusters", "DescribeDBInstances", "DescribeGlobalClusters", "DescribeDBClusterEndpoints",
               "ListTagsForResource"],
    )
    def check_hcl(files):
        text = "\n".join(files.values())
        if "iam_roles " in text or text.count(role) != 1 or "aws_rds_global_cluster." not in text:
            raise RuntimeError("cluster must reference its global owner and leave roles to the split association")

    result["check_hcl"] = check_hcl
    result["identity"] = identity
    result["sensitive"].append(pending_password)

    def scan(action, params):
        if action == "DescribeDBInstances" and params.pop("Filters.Filter.1.Name", None) == "engine":
            return xml(DBInstances=items("DBInstance", *members.values()))
        return respond(action, params)

    return adoptable(result, {"aws_rds_cluster": [aurora, multi_az, primary], "aws_rds_cluster_instance": list(members)},
                     state_only={"aws_rds_cluster": ["skip_final_snapshot"]},
                     scan=query_case(key, "", "rds", scan, expected={}, discovery=[], reads=[]))
