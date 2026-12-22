# SPDX-License-Identifier: Apache-2.0
"""Proxies whose targets are a registered instance and a tracked cluster."""

from aws_api import ACCOUNT, REGION, query_case
from aws_xml import items, xml


def case(key):
    arn = f"arn:aws:rds:{REGION}:{ACCOUNT}"

    def proxy(name, status="available"):
        return {
            "DBProxyName": name, "DBProxyArn": f"{arn}:db-proxy:prx-{name}", "Status": status, "EngineFamily": "MYSQL",
            "Auth": items("member", {
                "AuthScheme": "SECRETS", "IAMAuth": "REQUIRED", "ClientPasswordAuthType": "MYSQL_CACHING_SHA2_PASSWORD",
                "SecretArn": f"arn:aws:secretsmanager:{REGION}:{ACCOUNT}:secret:fixture/{name}"}),
            "RoleArn": f"arn:aws:iam::{ACCOUNT}:role/fixture-proxy", "DefaultAuthScheme": "NONE",
            "DebugLogging": False, "RequireTLS": True, "IdleClientTimeout": 900, "Endpoint": f"{name}.proxy.example.test",
            "EndpointNetworkType": "IPV4", "TargetConnectionNetworkType": "IPV4",
            "VpcSecurityGroupIds": items("member", "sg-0123456789abcdef0"),
            "VpcSubnetIds": items("member", "subnet-0123456789abcdef0", "subnet-0123456789abcdef1"),
        }

    proxies = {name: proxy(name) for name in ("fixture-aurora", "fixture-orders")}
    cluster = {"Type": "TRACKED_CLUSTER", "RdsResourceId": "fixture-cluster", "Port": 3306}
    # RDS adds the members of a tracked cluster; nobody registered them.
    members = [{"Type": "RDS_INSTANCE", "RdsResourceId": f"fixture-cluster-{n}", "TrackedClusterId": "fixture-cluster",
                "Endpoint": f"fixture-cluster-{n}.example.test", "Port": 3306} for n in (1, 2)]
    instance = {"Type": "RDS_INSTANCE", "RdsResourceId": "fixture-orders-db", "Endpoint": "fixture-orders-db.example.test", "Port": 3306}

    empty = {
        "DescribeDBClusters": "DBClusters", "DescribeDBClusterSnapshots": "DBClusterSnapshots",
        "DescribeDBInstances": "DBInstances", "DescribeDBSnapshots": "DBSnapshots",
        "DescribeDBParameterGroups": "DBParameterGroups", "DescribeDBSubnetGroups": "DBSubnetGroups",
        "DescribeOptionGroups": "OptionGroupsList", "DescribeEventSubscriptions": "EventSubscriptionsList",
        "DescribeGlobalClusters": "GlobalClusters", "DescribeDBClusterEndpoints": "DBClusterEndpoints",
        "DescribeDBClusterParameterGroups": "DBClusterParameterGroups",
    }

    def respond(action, params):
        if action in empty and not params:
            return f"<{empty[action]}/>"
        name = params.get("DBProxyName")
        if action == "DescribeDBProxies":
            if not params:
                return xml(DBProxies=items("member", proxy("fixture-old", "deleting"), proxies["fixture-aurora"]), Marker="proxies-2")
            if params == {"Marker": "proxies-2"}:
                return xml(DBProxies=items("member", proxies["fixture-orders"]))
            if params == {"DBProxyName": name} and name in proxies:
                return xml(DBProxies=items("member", proxies[name]))
        if name in proxies and action == "DescribeDBProxyTargetGroups" and params == {"DBProxyName": name}:
            # Zero differs from the provider's defaults and must be retained.
            return xml(TargetGroups=items("member", {
                "DBProxyName": name, "TargetGroupName": "default", "IsDefault": True, "Status": "available",
                "TargetGroupArn": f"{arn}:target-group:prx-tg-{name}", "ConnectionPoolConfig": {
                    "ConnectionBorrowTimeout": 0, "MaxConnectionsPercent": 80, "MaxIdleConnectionsPercent": 0,
                    "SessionPinningFilters": items("member", "EXCLUDE_VARIABLE_SETS")}}))
        if name in proxies and action == "DescribeDBProxyEndpoints" and params == {"DBProxyName": name}:
            return xml(DBProxyEndpoints=items("member", {
                "DBProxyName": name, "DBProxyEndpointName": "default", "IsDefault": True, "Status": "available"}))
        if action == "DescribeDBProxyTargets":
            query = {"DBProxyName": name, "TargetGroupName": "default"}
            if name == "fixture-orders" and params == query:
                return xml(Targets=items("member", instance))
            if name == "fixture-aurora" and params == query:
                return xml(Targets=items("member", *members), Marker="targets-2")
            if name == "fixture-aurora" and params == {**query, "Marker": "targets-2"}:
                return xml(Targets=items("member", cluster))
        if action == "ListTagsForResource" and params.get("ResourceName") in {p["DBProxyArn"] for p in proxies.values()}:
            return xml(TagList=items("Tag", {"Key": "Environment", "Value": "fixture"}))
        return None

    def identity(kind, attrs):
        if kind == "aws_db_proxy_default_target_group":
            pool = attrs["connection_pool_config"][0]
            return f"{attrs['id']}|{pool['connection_borrow_timeout']}|{pool['max_idle_connections_percent']}"
        if kind == "aws_db_proxy_target":
            return "|".join(str(attrs[name]) for name in ("id", "db_cluster_identifier", "db_instance_identifier"))
        return f"{attrs['id']}|{attrs['require_tls']}|{attrs['auth'][0]['iam_auth']}"

    result = query_case(
        key, "rds", "rds", respond,
        expected={
            "aws_db_proxy": [f"{name}|True|REQUIRED" for name in sorted(proxies)],
            "aws_db_proxy_default_target_group": [f"{name}|0|0" for name in sorted(proxies)],
            "aws_db_proxy_target": [
                "fixture-aurora/default/TRACKED_CLUSTER/fixture-cluster|fixture-cluster|None",
                "fixture-orders/default/RDS_INSTANCE/fixture-orders-db|None|fixture-orders-db",
            ],
        },
        # Fail after the proxies themselves were listed: a partial inventory must not be published.
        discovery=["DescribeDBProxyTargets"],
        reads=["DescribeDBProxies", "DescribeDBProxyTargetGroups", "DescribeDBProxyTargets", "ListTagsForResource"],
    )
    result["identity"] = identity
    return result
