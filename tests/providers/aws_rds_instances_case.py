# SPDX-License-Identifier: Apache-2.0
"""Standalone instances, replicas, option groups and event subscriptions."""

from aws_api import ACCOUNT, REGION, adoptable, query_case, unchanged_after
from aws_xml import items, xml


def case(key):
    arn = f"arn:aws:rds:{REGION}:{ACCOUNT}"
    # The provider derives a conflicting name prefix from this generated suffix.
    suffix = "20240102030405000000000001"
    pending_password = "fixture-pending-master-password"

    def instance(name, resource_id, engine="postgres", **extra):
        return {
            "DBInstanceIdentifier": name, "DBInstanceArn": f"{arn}:db:{name}", "DbiResourceId": resource_id,
            "DBInstanceClass": "db.t4g.medium", "DBInstanceStatus": "available", "Engine": engine,
            "EngineVersion": "16.4", "EngineLifecycleSupport": "open-source-rds-extended-support-disabled",
            "AllocatedStorage": 50, "StorageType": "gp3", "Iops": 3000, "StorageThroughput": 125,
            "StorageEncrypted": True, "KmsKeyId": f"arn:aws:kms:{REGION}:{ACCOUNT}:key/11111111-2222-3333-4444-555555555555",
            "AvailabilityZone": REGION + "a", "MultiAZ": False, "MultiTenant": False, "NetworkType": "IPV4",
            "DBName": "orders", "MasterUsername": "fixture_admin", "DbInstancePort": 0,
            "Endpoint": {"Address": f"{name}.example.test", "Port": 5432, "HostedZoneId": "Z1FIXTURE"},
            "BackupRetentionPeriod": 7, "BackupTarget": "region", "PreferredBackupWindow": "03:00-03:30",
            "PreferredMaintenanceWindow": "sun:04:00-sun:04:30", "AutoMinorVersionUpgrade": True,
            "CACertificateIdentifier": "rds-ca-rsa2048-g1", "CopyTagsToSnapshot": True, "CustomerOwnedIpEnabled": False,
            "DatabaseInsightsMode": "standard", "DedicatedLogVolume": False, "DeletionProtection": True,
            "IAMDatabaseAuthenticationEnabled": True, "LicenseModel": "postgresql-license", "MonitoringInterval": 0,
            "PerformanceInsightsEnabled": False, "PubliclyAccessible": False,
            "DBSubnetGroup": {"DBSubnetGroupName": "fixture-private"},
            "DBParameterGroups": items("DBParameterGroup", {"DBParameterGroupName": "default.postgres16"}),
            "OptionGroupMemberships": items("OptionGroupMembership", {"OptionGroupName": "default:postgres-16", "Status": "in-sync"}),
            "VpcSecurityGroups": items("VpcSecurityGroupMembership", {"VpcSecurityGroupId": "sg-0123456789abcdef0", "Status": "active"}),
            "TagList": items("Tag", {"Key": "Environment", "Value": "fixture"}),
            **extra,
        }

    orders = f"fixture-orders-{suffix}"
    role = f"arn:aws:iam::{ACCOUNT}:role/data/orders,import"
    owned = [
        instance(orders, "db-ORDERS00000000000000000011",
                 AssociatedRoles=items("DBInstanceRole",
                                       {"RoleArn": role, "FeatureName": "s3Import", "Status": "ACTIVE"},
                                       {"RoleArn": role + "-pending", "FeatureName": "s3Export", "Status": "PENDING"}),
                 PendingModifiedValues={"MasterUserPassword": pending_password},
                 EnabledCloudwatchLogsExports=items("member", "postgresql", "upgrade"),
                 ReadReplicaDBInstanceIdentifiers=items("ReadReplicaDBInstanceIdentifier", "fixture-orders-replica"),
                 MasterUserSecret={"SecretArn": f"arn:aws:secretsmanager:{REGION}:{ACCOUNT}:secret:rds!db-orders",
                                   "SecretStatus": "active",
                                   "KmsKeyId": f"arn:aws:kms:{REGION}:{ACCOUNT}:key/11111111-2222-3333-4444-555555555555"}),
        # AWS reports the inherited database and user names on replicas too.
        instance("fixture-orders-replica", "db-REPLICA0000000000000000011", BackupRetentionPeriod=0,
                 ReadReplicaSourceDBInstanceIdentifier=orders),
        instance("fixture-reports", "db-REPORTS0000000000000000011", MultiAZ=True, ReadReplicaSourceDBClusterIdentifier="fixture-multi-az"),
        instance("fixture-directory", "db-DIRECTORY00000000000000001", "sqlserver-se", EngineVersion="16.00.4165.4.v1",
                 DBName=None, LicenseModel="license-included", CharacterSetName="SQL_Latin1_General_CP1_CI_AS",
                 Timezone="UTC", EngineLifecycleSupport=None, IAMDatabaseAuthenticationEnabled=False,
                 DomainMemberships=items("DomainMembership", {
                     "Domain": "d-1234567890", "FQDN": "corp.example.test", "Status": "joined",
                     "IAMRoleName": "fixture-directory-access"})),
    ]
    foreign = [
        instance("fixture-old", "db-OLD00000000000000000000001", DBInstanceStatus="deleting"),
        instance("fixture-multi-az-instance-1", "db-MEMBER00000000000000000011", DBClusterIdentifier="fixture-multi-az"),
        instance("fixture-graph-1", "db-GRAPH000000000000000000011", "neptune", DBClusterIdentifier="fixture-graph"),
    ]

    group = f"fixture-oracle-{suffix}"
    group_arn = f"{arn}:og:{group}"
    option_group = xml(OptionGroupsList=items("OptionGroup", {
        "OptionGroupName": group, "OptionGroupArn": group_arn, "OptionGroupDescription": "Fixture monitoring",
        "EngineName": "oracle-ee", "MajorEngineVersion": "19", "Options": items(
            "Option",
            {"OptionName": "OEM_AGENT", "OptionVersion": "13.5.0.0.v1", "Port": 3872,
             "VpcSecurityGroupMemberships": items("VpcSecurityGroupMembership", {"VpcSecurityGroupId": "sg-0123456789abcdef0"}),
             "OptionSettings": items(
                 "OptionSetting",
                 {"Name": "OMS_HOST", "Value": "oms.example.test"},
                 {"Name": "OMS_PORT", "Value": "4903"},
                 {"Name": "ALLOW_TLS_ONLY", "Value": "TRUE", "DefaultValue": "TRUE"})},
            {"OptionName": "Timezone", "OptionSettings": items("OptionSetting", {"Name": "TIME_ZONE", "Value": "UTC"})},
        ),
    }))

    # AWS hides this password, so the group's settings cannot be reproduced.
    masked = {
        "OptionGroupName": "fixture-masked", "EngineName": "oracle-ee", "MajorEngineVersion": "19",
        "Options": items("Option", {"OptionName": "OEM_AGENT", "OptionSettings": items(
            "OptionSetting", {"Name": "AGENT_REGISTRATION_PASSWORD", "Value": "****"})}),
    }

    def subscription(name, status="active", **extra):
        return {
            "CustSubscriptionId": name, "CustomerAwsId": ACCOUNT, "EventSubscriptionArn": f"{arn}:es:{name}",
            "SnsTopicArn": f"arn:aws:sns:{REGION}:{ACCOUNT}:fixture-events", "Status": status, "Enabled": True, **extra,
        }

    failover = f"fixture-failover-{suffix}"
    # Every subscription in an account shares the same CustomerAwsId.
    subscriptions = {
        failover: subscription(failover, SourceType="db-instance", SourceIdsList=items("SourceId", orders),
                               EventCategoriesList=items("EventCategory", "availability", "failover")),
        "fixture-everything": subscription("fixture-everything", "topic-not-exist", Enabled=False),
    }
    tagged = {group_arn, *(s["EventSubscriptionArn"] for s in subscriptions.values())}

    empty = {
        "DescribeDBClusters": "DBClusters", "DescribeDBClusterSnapshots": "DBClusterSnapshots",
        "DescribeDBSnapshots": "DBSnapshots", "DescribeDBProxies": "DBProxies",
        "DescribeDBParameterGroups": "DBParameterGroups", "DescribeDBSubnetGroups": "DBSubnetGroups",
        "DescribeGlobalClusters": "GlobalClusters", "DescribeDBClusterEndpoints": "DBClusterEndpoints",
        "DescribeDBClusterParameterGroups": "DBClusterParameterGroups",
    }

    def respond(action, params):
        if action in empty and not params:
            return f"<{empty[action]}/>"
        if action == "DescribeDBInstances":
            if not params:
                return xml(DBInstances=items("DBInstance", *foreign), Marker="instances-2")
            if params == {"Marker": "instances-2"}:
                return xml(DBInstances=items("DBInstance", *owned))
            for db in owned:
                # State IDs become resource IDs once the provider has read them.
                if params in ({"DBInstanceIdentifier": db["DBInstanceIdentifier"]},
                              {"Filters.Filter.1.Name": "dbi-resource-id", "Filters.Filter.1.Values.Value.1": db["DbiResourceId"]}):
                    return xml(DBInstances=items("DBInstance", db))
        if action == "DescribeOptionGroups":
            if not params:
                return xml(OptionGroupsList=items("OptionGroup", {"OptionGroupName": "default:oracle-ee-19"}, masked), Marker="options-2")
            if params in ({"Marker": "options-2"}, {"OptionGroupName": group}):
                return option_group
        if action == "DescribeEventSubscriptions":
            if not params:
                return xml(EventSubscriptionsList=items(
                    "EventSubscription", subscription("fixture-old", "deleting"), subscriptions[failover]), Marker="events-2")
            if params == {"Marker": "events-2"}:
                return xml(EventSubscriptionsList=items("EventSubscription", subscriptions["fixture-everything"]))
            if set(params) == {"SubscriptionName"} and params["SubscriptionName"] in subscriptions:
                return xml(EventSubscriptionsList=items("EventSubscription", subscriptions[params["SubscriptionName"]]))
        if action == "ListTagsForResource" and params.get("ResourceName") in tagged:
            return xml(TagList=items("Tag", {"Key": "Environment", "Value": "fixture"}))
        return None

    def identity(kind, attrs):
        if kind == "aws_db_instance_role_association":
            if attrs["db_instance_identifier"] != orders or attrs["role_arn"] != role or attrs["feature_name"] != "s3Import":
                raise RuntimeError("lost DB instance name, IAM role path or feature")
            return attrs["id"]
        if kind == "aws_db_instance":
            return "|".join(str(attrs[name]) for name in (
                "identifier", "id", "replicate_source_db", "replicate_source_db_cluster", "manage_master_user_password",
                "skip_final_snapshot", "password", "domain"))
        if kind == "aws_db_option_group":
            settings = {o["option_name"]: {s["name"]: s["value"] for s in o["option_settings"]} for o in attrs["option"]}
            agent = next(o for o in attrs["option"] if o["option_name"] == "OEM_AGENT")
            if (settings != {"OEM_AGENT": {"OMS_HOST": "oms.example.test", "OMS_PORT": "4903"}, "Timezone": {"TIME_ZONE": "UTC"}}
                    or agent["vpc_security_group_memberships"] != ["sg-0123456789abcdef0"]):
                raise RuntimeError("option group lost explicit settings or network ownership")
            options = sorted(f"{o['option_name']}:{o['port']}:{o['version']}:{len(o['option_settings'])}" for o in attrs["option"])
            return "|".join([attrs["id"], *options])
        return "|".join(str(attrs[name]) for name in ("id", "customer_aws_id", "enabled", "source_type"))

    result = query_case(
        key, "rds", "rds", respond,
        expected={
            "aws_db_instance": [
                "fixture-directory|db-DIRECTORY00000000000000001||None|None|False|None|d-1234567890",
                f"{orders}|db-ORDERS00000000000000000011||None|True|False|None|",
                f"fixture-orders-replica|db-REPLICA0000000000000000011|{arn}:db:{orders}|None|None|False|None|",
                "fixture-reports|db-REPORTS0000000000000000011||fixture-multi-az|None|False|None|",
            ],
            "aws_db_instance_role_association": [f"{orders},{role}"],
            "aws_db_option_group": [f"{group}|OEM_AGENT:3872:13.5.0.0.v1:2|Timezone:0::1"],
            "aws_db_event_subscription": [
                f"fixture-everything|{ACCOUNT}|False|", f"{failover}|{ACCOUNT}|True|db-instance",
            ],
        },
        discovery=["DescribeDBInstances", "DescribeOptionGroups", "DescribeEventSubscriptions"],
        reads=["DescribeDBInstances", "DescribeOptionGroups", "DescribeEventSubscriptions", "ListTagsForResource"],
    )
    def check_hcl(files):
        text = "\n".join(files.values())
        if role not in text or role + "-pending" in text or "aws_db_instance." not in text or ".identifier" not in text:
            raise RuntimeError("instance association is not linked to the active database")

    result["check_hcl"] = check_hcl
    reports = next(db for db in owned if db["MultiAZ"])
    result["check_changes"] = unchanged_after({
        "a Multi-AZ instance fails over": (reports, {**reports, "AvailabilityZone": REGION + "b"}),
    })
    result["identity"] = identity
    result["sensitive"].append(pending_password)

    def scan(action, params):
        return xml(DBInstances=items("DBInstance", *owned)) if action == "DescribeDBInstances" else None

    return adoptable(result, {"aws_db_instance": [db["DbiResourceId"] for db in owned]}, moves_only=["aws_db_instance"],
                     scan=query_case(key, "", "rds", scan, expected={}, discovery=[], reads=[]))
