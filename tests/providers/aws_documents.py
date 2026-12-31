# SPDX-License-Identifier: Apache-2.0
"""DocumentDB and Neptune share the RDS API. Each service must keep to its own engine."""

from aws_api import ACCOUNT, REGION, adoptable, query_case
from aws_xml import items, xml


def document_case(key, engine, family, *, instance_groups):
    arn = f"arn:aws:rds:{REGION}:{ACCOUNT}"
    cluster, node, group, params, tuned = (f"fixture-{name}" for name in ("graph", "graph-0", "private", "cluster", "instance"))
    kms = f"arn:aws:kms:{REGION}:{ACCOUNT}:key/c780d554-9980-4c7a-8ebd-39b3765d2baf"
    port = 27017 if engine == "docdb" else 8182
    tags = items("Tag", {"Key": "Environment", "Value": "fixture"})
    windows = {"PreferredBackupWindow": "03:00-04:00", "PreferredMaintenanceWindow": "sun:05:00-sun:06:00"}

    def clusters(name=cluster, kind=engine):
        return items("DBCluster", {
            "DBClusterIdentifier": name, "DBClusterArn": f"{arn}:cluster:{name}", "Engine": kind, "EngineVersion": "5.0.0",
            "Status": "available", "Port": port, "BackupRetentionPeriod": 7, "StorageEncrypted": True, "KmsKeyId": kms,
            "DBClusterParameterGroup": params, "DBSubnetGroup": group, "DeletionProtection": True, "MasterUsername": "fixture",
            "DbClusterResourceId": "cluster-ABCDEFGHIJKLMNOPQRSTUVWXYZ", "Endpoint": f"{name}.example.test", "NetworkType": "IPV4",
            "ReaderEndpoint": f"{name}-ro.example.test", "HostedZoneId": "Z0123456789EXAMPLE",
            "IAMDatabaseAuthenticationEnabled": engine == "neptune", "CopyTagsToSnapshot": engine == "neptune",
            "AvailabilityZones": items("AvailabilityZone", *(f"{REGION}{zone}" for zone in "abc")),
            "EnabledCloudwatchLogsExports": items("member", "audit"),
            "DBClusterMembers": items("DBClusterMember", {
                "DBInstanceIdentifier": node, "IsClusterWriter": True, "DBClusterParameterGroupStatus": "in-sync", "PromotionTier": 1}),
            "VpcSecurityGroups": items("VpcSecurityGroupMembership", {"VpcSecurityGroupId": "sg-0123456789abcdef0", "Status": "active"}),
            "TagList": tags, **windows})

    instance = {
        "DBInstanceIdentifier": node, "DBInstanceArn": f"{arn}:db:{node}", "DBClusterIdentifier": cluster, "Engine": engine,
        "EngineVersion": "5.0.0", "DBInstanceStatus": "available", "DBInstanceClass": "db.r6g.large", "PromotionTier": 1,
        "AutoMinorVersionUpgrade": True, "AvailabilityZone": f"{REGION}a", "PubliclyAccessible": False, "StorageEncrypted": True,
        "KmsKeyId": kms, "CopyTagsToSnapshot": False, "DbiResourceId": "db-ABCDEFGHIJKLMNOPQRSTUVWXYZ",
        "Endpoint": {"Address": f"{node}.example.test", "Port": port},
        "DBSubnetGroup": {"DBSubnetGroupName": group}, "TagList": tags, **windows,
        "DBParameterGroups": items("DBParameterGroup", {"DBParameterGroupName": tuned, "ParameterApplyStatus": "in-sync"})
        if instance_groups else [],
        **({"CACertificateIdentifier": "rds-ca-rsa2048-g1"} if engine == "docdb" else {"StorageType": "aurora"}),
    }

    def cluster_group(name, of=family):
        return {"DBClusterParameterGroupName": name, "DBClusterParameterGroupArn": f"{arn}:cluster-pg:{name}",
                "DBParameterGroupFamily": of, "Description": "Audit logging"}

    def parameter_group(name, of=family):
        return {"DBParameterGroupName": name, "DBParameterGroupArn": f"{arn}:pg:{name}", "DBParameterGroupFamily": of,
                "Description": "Query limits"}

    def subnet_group(name):
        return {"DBSubnetGroupName": name, "DBSubnetGroupArn": f"{arn}:subgrp:{name}", "DBSubnetGroupDescription": "Private subnets",
                "SubnetGroupStatus": "Complete", "VpcId": "vpc-0123456789abcdef0", "SupportedNetworkTypes": items("member", "IPV4"),
                "Subnets": items("Subnet", *({"SubnetIdentifier": f"subnet-0123456789abcdef{i}", "SubnetStatus": "Active"} for i in range(2)))}

    setting = {"docdb": "audit_logs", "neptune": "neptune_enable_audit_log"}[engine]

    def parameters(name, value):
        return xml(Parameters=items("Parameter", {
            "ParameterName": name, "ParameterValue": value, "Source": "user", "ApplyType": "static",
            "ApplyMethod": "pending-reboot", "IsModifiable": True}))

    arns = {f"{arn}:{kind}:{name}" for kind, name in (
        ("cluster", cluster), ("db", node), ("cluster-pg", params), ("pg", tuned), ("subgrp", group))}
    # The first page holds what other services own: their resources reject it.
    pages = {
        "DescribeDBClusterParameterGroups": ("DBClusterParameterGroups", "DBClusterParameterGroup",
                                             cluster_group("fixture-aurora", "aurora-postgresql16"), cluster_group(params)),
        "DescribeDBParameterGroups": ("DBParameterGroups", "DBParameterGroup", parameter_group("fixture-postgres", "postgres16"), parameter_group(tuned)),
        "DescribeDBSubnetGroups": ("DBSubnetGroups", "DBSubnetGroup", subnet_group("fixture-aurora"), subnet_group(group)),
    }
    selected = {
        ("DescribeDBClusters", "DBClusterIdentifier", cluster): lambda: xml(DBClusters=clusters()),
        ("DescribeDBInstances", "DBInstanceIdentifier", node): lambda: xml(DBInstances=items("DBInstance", instance)),
        ("DescribeDBClusterParameterGroups", "DBClusterParameterGroupName", params):
            lambda: xml(DBClusterParameterGroups=items("DBClusterParameterGroup", cluster_group(params))),
        ("DescribeDBParameterGroups", "DBParameterGroupName", tuned): lambda: xml(DBParameterGroups=items("DBParameterGroup", parameter_group(tuned))),
        ("DescribeDBSubnetGroups", "DBSubnetGroupName", group): lambda: xml(DBSubnetGroups=items("DBSubnetGroup", subnet_group(group))),
    }
    empty = {"DescribeGlobalClusters": "GlobalClusters", "DescribeEventSubscriptions": "EventSubscriptionsList",
             "DescribeDBClusterEndpoints": "DBClusterEndpoints"}

    def respond(action, params_):
        if action in empty:
            return f"<{empty[action]}/>"
        engines = {"Filters.Filter.1.Name": "engine", "Filters.Filter.1.Values.Value.1": engine}
        if action == "DescribeDBClusters" and params_ == engines:
            return xml(DBClusters=clusters())
        if action == "DescribeDBInstances" and params_ == engines:
            return xml(DBInstances=items("DBInstance", instance))
        if action in pages and params_ in ({}, {"Marker": "page-2"}):
            collection, item, first, second = pages[action]
            return xml(**{collection: items(item, second if params_ else first)}, Marker=None if params_ else "page-2")
        for (operation, field, value), answer in selected.items():
            if action == operation and params_ == {field: value}:
                return answer()
        if action == "DescribeDBClusterParameters" and params_.get("DBClusterParameterGroupName") == params:
            return "<Parameters/>" if params_.get("Source") == "engine-default" else parameters(setting, "enabled" if engine == "docdb" else "1")
        if action == "DescribeDBParameters" and params_.get("DBParameterGroupName") == tuned:
            return parameters("neptune_query_timeout", "60000")
        if action == "ListTagsForResource" and params_.get("ResourceName") in arns:
            return xml(TagList=tags)
        return None

    prefix = f"aws_{engine}_"
    names = {"cluster": cluster, "cluster_instance": node, "cluster_parameter_group": params, "subnet_group": group,
             **({"parameter_group": tuned} if instance_groups else {})}
    listed = ["DescribeDBClusters", "DescribeDBClusterParameterGroups", "DescribeDBSubnetGroups", "DescribeEventSubscriptions",
              *(["DescribeDBInstances", "DescribeDBParameterGroups", "DescribeDBClusterEndpoints"] if instance_groups else [])]

    def identity(kind, attrs):
        if attrs["tags"] != {"Environment": "fixture"}:
            raise RuntimeError(f"{kind} lost its tags")
        if kind == prefix + "cluster" and (attrs["engine"], attrs["port"], attrs["deletion_protection"], attrs["cluster_members"]) != (
                engine, port, True, [node]):
            raise RuntimeError("cluster lost its engine, port, protection or member")
        if kind == prefix + "cluster_instance" and (attrs["cluster_identifier"], attrs["instance_class"], attrs["writer"]) != (
                cluster, "db.r6g.large", True):
            raise RuntimeError("instance lost its cluster, class or role")
        if kind.endswith("parameter_group") and [p["apply_method"] for p in attrs["parameter"]] != ["pending-reboot"]:
            raise RuntimeError("parameter group lost its settings")
        return attrs["id"]

    result = query_case(
        key, engine, "rds", respond, expected={prefix + kind: [name] for kind, name in names.items()}, discovery=listed,
        reads=["DescribeDBClusters", "DescribeDBInstances", "DescribeDBClusterParameterGroups", "DescribeDBClusterParameters",
               "DescribeDBSubnetGroups", "DescribeGlobalClusters", "ListTagsForResource"])
    result["identity"] = identity
    owned = {prefix + "cluster": [cluster], prefix + "cluster_instance": [node]}
    return adoptable(result, owned, moves_only=owned)
