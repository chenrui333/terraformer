# SPDX-License-Identifier: Apache-2.0
"""Replication groups, standalone clusters and access control users."""

from aws_api import ACCOUNT, REGION, query_case
from aws_xml import items, xml


def case(key):
    arn = f"arn:aws:elasticache:{REGION}:{ACCOUNT}"

    def node(number, cluster, port):
        return {"CacheNodeId": f"{number:04d}", "CacheNodeStatus": "available",
                "CustomerAvailabilityZone": REGION + "ab"[number - 1],
                "Endpoint": {"Address": f"{cluster}-{number}.example.test", "Port": port}}

    def cluster(name, engine, version, family, port, nodes=1, **extra):
        return {
            "CacheClusterId": name, "ARN": f"{arn}:cluster:{name}", "CacheClusterStatus": "available",
            "CacheNodeType": "cache.t4g.small", "Engine": engine, "EngineVersion": version, "NumCacheNodes": nodes,
            "PreferredAvailabilityZone": "Multiple" if nodes > 1 else REGION + "a",
            "PreferredMaintenanceWindow": "sun:04:00-sun:05:00", "AutoMinorVersionUpgrade": True,
            "CacheParameterGroup": {"CacheParameterGroupName": f"default.{family}", "ParameterApplyStatus": "in-sync"},
            "CacheSubnetGroupName": "fixture-private", "NetworkType": "ipv4", "IpDiscovery": "ipv4",
            "SecurityGroups": items("member", {"SecurityGroupId": "sg-0123456789abcdef0", "Status": "active"}),
            "CacheNodes": items("CacheNode", *(node(n + 1, name, port) for n in range(nodes))),
            "AtRestEncryptionEnabled": False, "TransitEncryptionEnabled": False, "AuthTokenEnabled": False, **extra,
        }

    standalone = {
        "fixture-jobs": cluster("fixture-jobs", "redis", "7.1.0", "redis7", 6379, SnapshotRetentionLimit=3, SnapshotWindow="02:00-03:00"),
        "fixture-pages": cluster("fixture-pages", "memcached", "1.6.22", "memcached1.6", 11211, 2,
                                 ConfigurationEndpoint={"Address": "fixture-pages.cfg.example.test", "Port": 11211}),
    }

    def group(name, engine, sizes, **extra):
        members = []
        node_groups = []
        shards = len(sizes)
        for shard, size in enumerate(sizes):
            nodes = [f"{name}-{shard + 1:04d}-{n:03d}" if shards > 1 else f"{name}-{n:03d}" for n in range(1, size + 1)]
            members.extend(nodes)
            first, last = 16384 * shard // shards, 16384 * (shard + 1) // shards - 1
            node_groups.append({
                "NodeGroupId": f"{shard + 1:04d}", "Status": "available", "Slots": f"{first}-{last}",
                "PrimaryEndpoint": None if shards > 1 else {"Address": f"{name}.example.test", "Port": 6379},
                "ReaderEndpoint": None if shards > 1 else {"Address": f"{name}-ro.example.test", "Port": 6379},
                "NodeGroupMembers": items("NodeGroupMember", *(
                    {"CacheClusterId": member, "CacheNodeId": "0001", "PreferredAvailabilityZone": REGION + zone}
                    for member, zone in zip(nodes, "abc"))),
            })
        return {
            "ReplicationGroupId": name, "ARN": f"{arn}:replicationgroup:{name}", "Description": f"{name} cache",
            "Status": "available", "Engine": engine, "CacheNodeType": "cache.t4g.small",
            "AutomaticFailover": "enabled", "MultiAZ": "enabled", "ClusterEnabled": shards > 1,
            "ClusterMode": "enabled" if shards > 1 else "disabled", "DataTiering": "disabled",
            "ConfigurationEndpoint": {"Address": f"{name}.cfg.example.test", "Port": 6379} if shards > 1 else None,
            "MemberClusters": items("ClusterId", *members), "NodeGroups": items("NodeGroup", *node_groups),
            "SnapshotRetentionLimit": 5, "SnapshotWindow": "02:00-03:00", "NetworkType": "ipv4", "IpDiscovery": "ipv4",
            "AtRestEncryptionEnabled": True, "TransitEncryptionEnabled": True, "TransitEncryptionMode": "required",
            "AuthTokenEnabled": False, "AutoMinorVersionUpgrade": True, **extra,
        }, members

    sessions, session_members = group("fixture-sessions", "redis", [2], UserGroupIds=items("member", "fixture-access"))
    global_id = "sgjxe-catalog"
    catalog, catalog_members = group("fixture-catalog", "valkey", [2, 2], GlobalReplicationGroupInfo={
        "GlobalReplicationGroupId": global_id, "GlobalReplicationGroupMemberRole": "PRIMARY"})
    global_group = {
        "GlobalReplicationGroupId": global_id, "GlobalReplicationGroupDescription": "Catalog replication",
        "ARN": f"arn:aws:elasticache::{ACCOUNT}:globalreplicationgroup:{global_id}",
        "CacheNodeType": catalog["CacheNodeType"], "Engine": "valkey", "EngineVersion": "8.0.1", "Status": "available",
        "AtRestEncryptionEnabled": True, "TransitEncryptionEnabled": True, "ClusterEnabled": True, "AuthTokenEnabled": False,
        "Members": items("GlobalReplicationGroupMember",
                         {"Role": "SECONDARY", "ReplicationGroupId": "fixture-east", "ReplicationGroupRegion": "us-east-1",
                          "AutomaticFailover": "enabled", "Status": "associated"},
                         {"Role": "PRIMARY", "ReplicationGroupId": "fixture-catalog", "ReplicationGroupRegion": REGION,
                          "AutomaticFailover": "enabled", "Status": "associated"}),
        "GlobalNodeGroups": items("GlobalNodeGroup", {"GlobalNodeGroupId": "0001", "Slots": "0-8191"},
                                  {"GlobalNodeGroupId": "0002", "Slots": "8192-16383"}),
    }
    uneven, uneven_members = group("fixture-uneven", "valkey", [2, 3])
    groups = {"fixture-sessions": sessions, "fixture-catalog": catalog, "fixture-uneven": uneven}

    def member(name, parent):
        engine, version, family = ("redis", "7.1.0", "redis7") if parent == "fixture-sessions" else ("valkey", "8.0.1", "valkey8.cluster.on")
        return cluster(name, engine, version, family, 6379, ReplicationGroupId=parent, AtRestEncryptionEnabled=True,
                       TransitEncryptionEnabled=True, TransitEncryptionMode="required")

    members = {name: member(name, parent) for parent, names in (
        ("fixture-sessions", session_members), ("fixture-catalog", catalog_members), ("fixture-uneven", uneven_members)) for name in names}

    def user(name, kind, passwords=0):
        return {"UserId": name, "UserName": name, "ARN": f"{arn}:user:{name}", "Status": "active", "Engine": "redis",
                "AccessString": "on ~app::* -@all +@read", "Authentication": {"Type": kind, "PasswordCount": passwords}}

    users = {name: user(name, kind, count) for name, kind, count in (
        ("fixture-admin", "password", 2), ("fixture-iam", "iam", 0), ("fixture-open", "no-password", 0))}

    def access(name, status="active"):
        return {"UserGroupId": name, "ARN": f"{arn}:usergroup:{name}", "Status": status, "Engine": "redis",
                "UserIds": items("member", "default", "fixture-admin", "fixture-iam")}

    tagged = {x["ARN"] for x in (*standalone.values(), *groups.values(), *users.values(), access("fixture-access"), global_group)}

    def respond(action, params):
        if action == "DescribeCacheClusters":
            # Members are listed next to standalone clusters.
            if not params:
                return xml(CacheClusters=items("CacheCluster", *members.values()), Marker="clusters-2")
            if params == {"Marker": "clusters-2"}:
                return xml(CacheClusters=items("CacheCluster", *standalone.values()))
            name = params.get("CacheClusterId")
            if params == {"CacheClusterId": name, "ShowCacheNodeInfo": "true"} and name in {**members, **standalone}:
                return xml(CacheClusters=items("CacheCluster", {**members, **standalone}[name]))
        if action == "DescribeGlobalReplicationGroups":
            if params == {"ShowMemberInfo": "true"}:
                foreign = {**global_group, "GlobalReplicationGroupId": "ldgnf-remote",
                           "Members": items("GlobalReplicationGroupMember", {
                               "Role": "PRIMARY", "ReplicationGroupId": "remote", "ReplicationGroupRegion": "us-east-1",
                               "Status": "associated"})}
                return xml(GlobalReplicationGroups=items("GlobalReplicationGroup", foreign, {
                    **global_group, "GlobalReplicationGroupId": "sgjxe-old", "Status": "deleting"}), Marker="global-2")
            if params in ({"ShowMemberInfo": "true", "Marker": "global-2"},
                          {"ShowMemberInfo": "true", "GlobalReplicationGroupId": global_id}):
                return xml(GlobalReplicationGroups=items("GlobalReplicationGroup", global_group))
        if action == "DescribeReplicationGroups":
            if not params:
                old, _ = group("fixture-old", "redis", [2], Status="deleting")
                return xml(ReplicationGroups=items("ReplicationGroup", old, sessions), Marker="groups-2")
            if params == {"Marker": "groups-2"}:
                return xml(ReplicationGroups=items("ReplicationGroup", catalog, uneven))
            name = params.get("ReplicationGroupId")
            if params == {"ReplicationGroupId": name} and name in groups:
                return xml(ReplicationGroups=items("ReplicationGroup", groups[name]))
        if action == "DescribeUsers":
            if not params:
                return xml(Users=items("member", user("default", "no-password"), users["fixture-admin"]), Marker="users-2")
            if params == {"Marker": "users-2"}:
                return xml(Users=items("member", users["fixture-iam"], users["fixture-open"]))
            name = params.get("UserId")
            if params == {"UserId": name} and name in users:
                return xml(Users=items("member", users[name]))
        if action == "DescribeUserGroups":
            if not params:
                return xml(UserGroups=items("member", access("fixture-old", "deleting")), Marker="access-2")
            if params in ({"Marker": "access-2"}, {"UserGroupId": "fixture-access"}):
                return xml(UserGroups=items("member", access("fixture-access")))
        if action == "ListTagsForResource" and params.get("ResourceName") in tagged:
            return xml(TagList=items("Tag", {"Key": "Environment", "Value": "fixture"}))
        empty = {"DescribeCacheParameterGroups": "CacheParameterGroups", "DescribeCacheSubnetGroups": "CacheSubnetGroups",
                 "DescribeServerlessCaches": "ServerlessCaches"}
        if action in empty and not params:
            return f"<{empty[action]}/>"
        return None

    def identity(kind, attrs):
        if kind == "aws_elasticache_global_replication_group":
            if (attrs["global_replication_group_id_suffix"] != "catalog" or attrs["primary_replication_group_id"] != "fixture-catalog"
                    or attrs["global_replication_group_id"] != global_id or attrs["num_node_groups"] != 2
                    or not attrs["automatic_failover_enabled"] or attrs["tags"] != {"Environment": "fixture"}
                    or sorted(g["slots"] for g in attrs["global_node_groups"]) != ["0-8191", "8192-16383"]):
                raise RuntimeError("lost global datastore primary, shard metadata or tags")
            return attrs["id"]
        if kind == "aws_elasticache_replication_group" and attrs["id"] == "fixture-uneven":
            shards = sorted((g["slots"], g["replica_count"]) for g in attrs["node_group_configuration"])
            if shards != [("0-8191", 1), ("8192-16383", 2)]:
                raise RuntimeError("asymmetric shard topology was flattened")
        names = {
            "aws_elasticache_cluster": ("id", "engine", "num_cache_nodes", "az_mode"),
            "aws_elasticache_replication_group": ("id", "engine", "num_node_groups", "num_cache_clusters"),
            "aws_elasticache_user": ("id", "no_password_required", "passwords"),
            "aws_elasticache_user_group": ("id", "engine"),
        }[kind]
        extra = sorted(attrs["user_ids"]) if kind == "aws_elasticache_user_group" else []
        return "|".join([*(str(attrs[name]) for name in names), *extra])

    result = query_case(
        key, "elasticache", "elasticache", respond,
        expected={
            "aws_elasticache_cluster": ["fixture-jobs|redis|1|single-az", "fixture-pages|memcached|2|cross-az"],
            "aws_elasticache_replication_group": ["fixture-catalog|valkey|2|4", "fixture-sessions|redis|1|2", "fixture-uneven|valkey|2|5"],
            "aws_elasticache_user": ["fixture-admin|False|None", "fixture-iam|False|None", "fixture-open|True|None"],
            "aws_elasticache_user_group": ["fixture-access|redis|default|fixture-admin|fixture-iam"],
            "aws_elasticache_global_replication_group": [global_id],
        },
        # The last four used to be logged and published as an incomplete import.
        discovery=["DescribeCacheClusters", "DescribeReplicationGroups", "DescribeGlobalReplicationGroups",
                   "DescribeServerlessCaches", "DescribeUsers", "DescribeUserGroups"],
        reads=["DescribeCacheClusters", "DescribeReplicationGroups", "DescribeUsers", "DescribeUserGroups",
               "DescribeGlobalReplicationGroups", "ListTagsForResource"],
    )
    def check_hcl(files):
        text = "\n".join(files.values())
        if "aws_elasticache_replication_group." not in text or "global_replication_group_id " in text:
            raise RuntimeError("global datastore must reference its primary, not the reverse")
        if text.count("node_group_configuration {") != 2 or "0-8191" not in text or "8192-16383" not in text:
            raise RuntimeError("expected per-shard configuration only on the asymmetric group")

    result["check_hcl"] = check_hcl
    result["identity"] = identity
    return result
