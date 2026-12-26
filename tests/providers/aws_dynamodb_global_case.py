# SPDX-License-Identifier: Apache-2.0
"""A legacy (2017.11.29) global table and one that is still being created."""
from aws_api import ACCOUNT, REGION
from aws_json import json_case


def case(key):
    name = "fixture-orders"
    regions = ["eu-west-1", REGION]
    arn = f"arn:aws:dynamodb::{ACCOUNT}:global-table/{name}"

    def replicas(**status):
        return [{"RegionName": region, **status} for region in regions]

    def respond(action, request):
        if action == "ListGlobalTables":
            if not request:
                return {"GlobalTables": [{"GlobalTableName": "fixture-new", "ReplicationGroup": replicas()}],
                        "LastEvaluatedGlobalTableName": "fixture-new"}
            if request == {"ExclusiveStartGlobalTableName": "fixture-new"}:
                return {"GlobalTables": [{"GlobalTableName": name, "ReplicationGroup": replicas()}]}
        if action == "DescribeGlobalTable" and request in ({"GlobalTableName": name}, {"GlobalTableName": "fixture-new"}):
            table = request["GlobalTableName"]
            return {"GlobalTableDescription": {
                "GlobalTableName": table, "GlobalTableArn": f"arn:aws:dynamodb::{ACCOUNT}:global-table/{table}",
                "CreationDateTime": 1700000000, "GlobalTableStatus": "ACTIVE" if table == name else "CREATING",
                "ReplicationGroup": replicas(ReplicaStatus="ACTIVE")}}
        return None

    def identity(kind, attrs):
        if attrs["name"] != name or attrs["arn"] != arn or sorted(r["region_name"] for r in attrs["replica"]) != regions:
            raise RuntimeError("global table lost its name, ARN or replica regions")
        return attrs["id"]

    fixture = json_case(
        key, "dynamodb", "DynamoDB_20120810", respond,
        flags=["--filter=Type=dynamodb_global_table;Name=name;Value=" + name],
        expected={"aws_dynamodb_global_table": [name]},
        discovery=["ListGlobalTables", "DescribeGlobalTable"], reads=["DescribeGlobalTable"])
    fixture["identity"] = identity
    fixture["imports"] = {("aws_dynamodb_global_table", name): name}
    return fixture
