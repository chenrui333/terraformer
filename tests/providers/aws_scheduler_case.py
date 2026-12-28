# SPDX-License-Identifier: Apache-2.0

import json

from aws_api import ACCOUNT, REGION, adoptable, api_case


def case(key):
    arn = f"arn:aws:scheduler:{REGION}:{ACCOUNT}:"
    reports, retiring = "fixture-reports", "fixture-retiring"
    daily, generated = "fixture-daily", "fixture-20240102030405000000000001"
    queue = f"arn:aws:sqs:{REGION}:{ACCOUNT}:fixture-reports"
    role = f"arn:aws:iam::{ACCOUNT}:role/fixture-scheduler"
    # The body contains a literal template marker, not Terraform interpolation.
    payload = json.dumps({"report": "daily", "path": "${bucket}/out"})
    groups = [{"Name": "default", "State": "ACTIVE"}, {"Name": retiring, "State": "DELETING"},
              {"Name": reports, "State": "ACTIVE"}]
    schedules = {
        ("default", daily): {
            "ScheduleExpression": "cron(0 6 * * ? *)", "ScheduleExpressionTimezone": "Europe/Paris",
            "Description": "Daily report", "State": "ENABLED", "ActionAfterCompletion": "NONE",
            "FlexibleTimeWindow": {"Mode": "FLEXIBLE", "MaximumWindowInMinutes": 15},
            "StartDate": 1893456000, "EndDate": 1924992000,
            "Target": {"Arn": queue, "RoleArn": role, "Input": payload,
                       "RetryPolicy": {"MaximumEventAgeInSeconds": 3600, "MaximumRetryAttempts": 0},
                       "DeadLetterConfig": {"Arn": queue + "-dlq"}},
        },
        (reports, generated): {
            "ScheduleExpression": "rate(1 hour)", "ScheduleExpressionTimezone": "UTC",
            "State": "DISABLED", "ActionAfterCompletion": "NONE", "FlexibleTimeWindow": {"Mode": "OFF"},
            "Target": {"Arn": f"arn:aws:events:{REGION}:{ACCOUNT}:event-bus/fixture", "RoleArn": role,
                       "EventBridgeParameters": {"DetailType": "Report", "Source": "fixture.reports"},
                       "RetryPolicy": {"MaximumEventAgeInSeconds": 86400, "MaximumRetryAttempts": 185}},
        },
    }

    def group(entry):
        return {**entry, "Arn": f"{arn}schedule-group/{entry['Name']}", "CreationDate": 1700000000,
                "LastModificationDate": 1700000000}

    def summary(group_name, name):
        return {"GroupName": group_name, "Name": name, "State": "ENABLED", "Arn": f"{arn}schedule/{group_name}/{name}"}

    pages = {
        "/schedule-groups": ("ScheduleGroups", [group(groups[0]), group(groups[1])], [group(groups[2])]),
        # A deleting group's schedules remain listed but cannot be managed.
        "/schedules": ("Schedules", [summary(retiring, "old"), summary(reports, generated)], [summary("default", daily)]),
    }

    def handle(method, host, path, query, body):
        if method != "GET" or body:
            return None
        if path in pages:
            name, *items = pages[path]
            if not query:
                return 200, {name: items[0], "NextToken": "page-2"}
            return (200, {name: items[1]}) if query == {"NextToken": ["page-2"]} else None
        if path == f"/schedule-groups/{reports}" and not query:
            return 200, group(groups[2])
        if path == f"/tags/{arn}schedule-group/{reports}" and not query:
            return 200, {"Tags": [{"Key": "Environment", "Value": "fixture"}]}
        parent = query.get("groupName", [""])[0]
        name = path.removeprefix("/schedules/")
        if set(query) == {"groupName"} and (parent, name) in schedules:
            return 200, {**schedules[parent, name], "Name": name, "GroupName": parent,
                         "Arn": f"{arn}schedule/{parent}/{name}", "CreationDate": 1700000000,
                         "LastModificationDate": 1700000000}
        return None

    def identity(kind, attrs):
        if kind == "aws_scheduler_schedule":
            source = schedules[attrs["group_name"], attrs["name"]]
            target = attrs["target"][0]
            if (attrs["schedule_expression"], attrs["schedule_expression_timezone"], attrs["state"]) != (
                    source["ScheduleExpression"], source["ScheduleExpressionTimezone"], source["State"]):
                raise RuntimeError("lost schedule")
            if (target["arn"], target["role_arn"]) != (source["Target"]["Arn"], role):
                raise RuntimeError("lost schedule target")
            if attrs["name"] == daily and (target["input"] != payload or target["retry_policy"][0]["maximum_retry_attempts"] != 0
                                           or attrs["start_date"] != "2030-01-01T00:00:00Z"):
                raise RuntimeError("lost schedule target settings")
        return attrs["id"]

    discovery = list(pages)
    result = api_case(
        key, "scheduler", "scheduler", handle,
        expected={"aws_scheduler_schedule": [f"default/{daily}", f"{reports}/{generated}"],
                  "aws_scheduler_schedule_group": [reports]},
        discovery=discovery, reads=[f"/schedules/{daily}", f"/schedules/{generated}", f"/schedule-groups/{reports}"],
    )
    result["identity"] = identity
    return adoptable(result, {"aws_scheduler_schedule_group": [reports]}, inspect_tags=True)
