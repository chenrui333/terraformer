# SPDX-License-Identifier: Apache-2.0
"""A provisioned cluster with its own parameter and subnet groups."""

from aws_api import ACCOUNT, REGION, adoptable, query_case, unchanged_after
from aws_xml import items, xml


def case(key):
    cluster, params, group = "fixture-warehouse", "fixture-tuned", "fixture-private"
    kms = f"arn:aws:kms:{REGION}:{ACCOUNT}:key/c780d554-9980-4c7a-8ebd-39b3765d2baf"
    role = f"arn:aws:iam::{ACCOUNT}:role/fixture-copy"
    tags = items("Tag", {"Key": "Environment", "Value": "fixture"})
    warehouse = {
        "ClusterIdentifier": cluster, "ClusterStatus": "available", "ClusterAvailabilityStatus": "Available",
        "ClusterNamespaceArn": f"arn:aws:redshift:{REGION}:{ACCOUNT}:namespace:c780d554-9980-4c7a-8ebd-39b3765d2baf",
        "NodeType": "ra3.xlplus", "NumberOfNodes": 2, "ClusterVersion": "1.0", "ClusterRevisionNumber": "12345", "DBName": "reports",
        "MasterUsername": "fixture", "Encrypted": True, "KmsKeyId": kms, "PubliclyAccessible": False, "EnhancedVpcRouting": True,
        "AllowVersionUpgrade": True, "AutomatedSnapshotRetentionPeriod": 7, "ManualSnapshotRetentionPeriod": -1, "MultiAZ": "Disabled",
        "AvailabilityZone": f"{REGION}a", "AvailabilityZoneRelocationStatus": "enabled", "MaintenanceTrackName": "current",
        "PreferredMaintenanceWindow": "sun:05:00-sun:05:30", "VpcId": "vpc-0123456789abcdef0", "ClusterSubnetGroupName": group,
        "Endpoint": {"Address": f"{cluster}.example.test", "Port": 5439},
        "ClusterNodes": items("member", *({"NodeRole": name, "PrivateIPAddress": f"10.0.0.{index}"} for index, name in enumerate(("LEADER", "COMPUTE-0"), 4))),
        "ClusterParameterGroups": items("ClusterParameterGroup", {"ParameterGroupName": params, "ParameterApplyStatus": "in-sync"}),
        "VpcSecurityGroups": items("VpcSecurityGroup", {"VpcSecurityGroupId": "sg-0123456789abcdef0", "Status": "active"}),
        "IamRoles": items("ClusterIamRole", {"IamRoleArn": role, "ApplyStatus": "in-sync"}), "Tags": tags,
    }

    def parameter_group(name):
        return {"ParameterGroupName": name, "ParameterGroupFamily": "redshift-1.0", "Description": "Query limits", "Tags": tags}

    subnets = {"ClusterSubnetGroupName": group, "Description": "Private subnets", "VpcId": "vpc-0123456789abcdef0", "SubnetGroupStatus": "Complete",
               "Subnets": items("Subnet", *({"SubnetIdentifier": f"subnet-0123456789abcdef{i}", "SubnetStatus": "Active"} for i in range(2))), "Tags": tags}

    def respond(action, request):
        if action == "DescribeClusters" and request in ({}, {"ClusterIdentifier": cluster}):
            return xml(Clusters=items("Cluster", warehouse))
        if action == "DescribeClusterParameterGroups":
            if not request:
                return xml(ParameterGroups=items("ClusterParameterGroup", parameter_group("default.redshift-1.0")), Marker="groups-2")
            if request in ({"Marker": "groups-2"}, {"ParameterGroupName": params}):
                return xml(ParameterGroups=items("ClusterParameterGroup", parameter_group(params)))
        if action == "DescribeClusterParameters" and request.get("ParameterGroupName") == params:
            return xml(Parameters=items("Parameter", {"ParameterName": "require_ssl", "ParameterValue": "true", "Source": "user"}))
        if action == "DescribeClusterSubnetGroups" and request in ({}, {"ClusterSubnetGroupName": group}):
            return xml(ClusterSubnetGroups=items("ClusterSubnetGroup", subnets))
        if action == "DescribeEventSubscriptions" and not request:
            return "<EventSubscriptionsList/>"
        if action == "DescribeSnapshotSchedules" and not request:
            return "<SnapshotSchedules/>"
        return None

    def identity(kind, attrs):
        if attrs["tags"] != {"Environment": "fixture"}:
            raise RuntimeError(f"{kind} lost its tags")
        if kind == "aws_redshift_cluster" and (attrs["node_type"], attrs["number_of_nodes"], attrs["kms_key_id"], attrs["iam_roles"]) != (
                "ra3.xlplus", 2, kms, [role]):
            raise RuntimeError("cluster lost its nodes, key or role")
        if kind == "aws_redshift_parameter_group" and [(p["name"], p["value"]) for p in attrs["parameter"]] != [("require_ssl", "true")]:
            raise RuntimeError("parameter group lost its settings")
        return attrs["id"]

    result = query_case(
        key, "redshift", "redshift", respond,
        expected={"aws_redshift_cluster": [cluster], "aws_redshift_parameter_group": [params], "aws_redshift_subnet_group": [group]},
        discovery=["DescribeClusters", "DescribeClusterParameterGroups", "DescribeClusterSubnetGroups", "DescribeEventSubscriptions",
                   "DescribeSnapshotSchedules"],
        reads=["DescribeClusters", "DescribeClusterParameterGroups", "DescribeClusterParameters", "DescribeClusterSubnetGroups"])
    result["identity"] = identity
    result["check_changes"] = unchanged_after({
        "a cluster is relocated": (warehouse, {**warehouse, "AvailabilityZone": f"{REGION}b"}),
    })
    return adoptable(result, {"aws_redshift_cluster": [cluster]}, moves_only=["aws_redshift_cluster"])
