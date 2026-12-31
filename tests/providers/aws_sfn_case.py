# SPDX-License-Identifier: Apache-2.0
"""State machines, whose definitions contain literal template markers, and activities."""

import json

from aws_api import ACCOUNT, REGION, adoptable
from aws_json import json_case


def case(key):
    arn = f"arn:aws:states:{REGION}:{ACCOUNT}:"
    orders, audit = arn + "stateMachine:fixture-orders", arn + "stateMachine:fixture-audit"
    activity = arn + "activity:fixture-approval"
    role = f"arn:aws:iam::{ACCOUNT}:role/fixture-states"
    logs = f"arn:aws:logs:{REGION}:{ACCOUNT}:log-group:/fixture/states:*"
    definition = json.dumps({"StartAt": "Notify", "States": {"Notify": {
        "Type": "Pass", "Result": {"path": "${bucket}/out"}, "End": True}}})
    machines = {
        orders: {"type": "STANDARD", "tracingConfiguration": {"enabled": True},
                 "loggingConfiguration": {"level": "OFF", "includeExecutionData": False}},
        audit: {"type": "EXPRESS", "tracingConfiguration": {"enabled": False},
                "loggingConfiguration": {"level": "ERROR", "includeExecutionData": False,
                                         "destinations": [{"cloudWatchLogsLogGroup": {"logGroupArn": logs}}]}},
    }

    def summary(machine):
        return {"stateMachineArn": machine, "name": machine.rsplit(":", 1)[1], "type": machines[machine]["type"], "creationDate": 1700000000}

    def respond(operation, request):
        if operation == "ListStateMachines":
            if request == {}:
                return {"stateMachines": [summary(orders)], "nextToken": "page-2"}
            return {"stateMachines": [summary(audit)]} if request == {"nextToken": "page-2"} else None
        if operation == "ListActivities" and request == {}:
            return {"activities": [{"activityArn": activity, "name": "fixture-approval", "creationDate": 1700000000}]}
        if operation == "DescribeActivity" and request == {"activityArn": activity}:
            return {"activityArn": activity, "name": "fixture-approval", "creationDate": 1700000000}
        machine = request.get("stateMachineArn")
        if operation == "DescribeStateMachine" and machine in machines and request == {"stateMachineArn": machine, "includedData": "METADATA_ONLY"}:
            return {**summary(machine), "status": "ACTIVE", "roleArn": role}
        if operation == "DescribeStateMachine" and set(request) == {"stateMachineArn"} and machine in machines:
            return {**summary(machine), **machines[machine], "status": "ACTIVE", "definition": definition, "roleArn": role}
        if operation == "ListStateMachineVersions" and machine in machines:
            return {"stateMachineVersions": []}
        if operation == "ListTagsForResource" and request.get("resourceArn") in (orders, audit, activity):
            return {"tags": [{"key": "Environment", "value": "fixture"}]}
        return None

    def identity(kind, attrs):
        if attrs["tags"] != {"Environment": "fixture"}:
            raise RuntimeError(f"{kind} lost its tags")
        if kind == "aws_sfn_state_machine":
            source = machines[attrs["id"]]
            if json.loads(attrs["definition"]) != json.loads(definition) or attrs["type"] != source["type"] or attrs["role_arn"] != role:
                raise RuntimeError("state machine lost its definition, type or role")
            if attrs["logging_configuration"][0]["level"] != source["loggingConfiguration"]["level"]:
                raise RuntimeError("state machine lost its log level")
        return attrs["id"]

    result = json_case(
        key, "states", "AWSStepFunctions", respond, resource="sfn",
        expected={"aws_sfn_state_machine": [audit, orders], "aws_sfn_activity": [activity]},
        discovery=["ListStateMachines", "ListActivities"],
        reads=["DescribeStateMachine", "DescribeActivity", "ListTagsForResource"])
    result["identity"] = identity
    return adoptable(result, {"aws_sfn_state_machine": [audit, orders]})
