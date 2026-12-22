# SPDX-License-Identifier: Apache-2.0
"""Scalable targets which share a resource, and policies with slashes in their names."""
from aws_api import ACCOUNT, REGION
from aws_json import json_case


def case(key):
    table, service = "table/events", "service/platform/web"
    read, write, tasks = "dynamodb:table:ReadCapacityUnits", "dynamodb:table:WriteCapacityUnits", "ecs:service:DesiredCount"
    arn = f"arn:aws:application-autoscaling:{REGION}:{ACCOUNT}:scalable-target"
    linked = f"arn:aws:iam::{ACCOUNT}:role/aws-service-role/{{0}}.application-autoscaling.amazonaws.com/AWSServiceRoleForApplicationAutoScaling_{{1}}"
    active = {"DynamicScalingInSuspended": False, "DynamicScalingOutSuspended": False, "ScheduledScalingSuspended": False}

    def target(namespace, resource, dimension, low, high, role, number, **extra):
        return {"ServiceNamespace": namespace, "ResourceId": resource, "ScalableDimension": dimension, "MinCapacity": low,
                "MaxCapacity": high, "RoleARN": role, "CreationTime": 1700000000, "SuspendedState": active,
                "ScalableTargetARN": f"{arn}/{number}", **extra}

    targets = [
        target("dynamodb", table, read, 5, 50, linked.format("dynamodb", "DynamoDBTable"), "0read"),
        target("dynamodb", table, write, 1, 10, linked.format("dynamodb", "DynamoDBTable"), "0write"),
        target("ecs", service, tasks, 0, 4, f"arn:aws:iam::{ACCOUNT}:role/scaling", "0tasks",
               SuspendedState={**active, "ScheduledScalingSuspended": True}),
    ]

    def policy(name, namespace, resource, dimension, kind, config, alarms=1):
        # Application Auto Scaling owns these alarms.
        return {"PolicyName": name, "PolicyType": kind, "ServiceNamespace": namespace, "ResourceId": resource,
                "ScalableDimension": dimension, "CreationTime": 1700000000, kind + "PolicyConfiguration": config,
                "PolicyARN": f"arn:aws:autoscaling:{REGION}:{ACCOUNT}:scalingPolicy:0:resource/{namespace}/{resource}:policyName/{name}",
                "Alarms": [{"AlarmName": f"TargetTracking-{resource}-{n}",
                            "AlarmARN": f"arn:aws:cloudwatch:{REGION}:{ACCOUNT}:alarm:TargetTracking-{resource}-{n}"}
                           for n in range(alarms)]}

    utilization = {"TargetValue": 70.0, "ScaleInCooldown": 60, "ScaleOutCooldown": 30, "DisableScaleIn": False}
    policies = [
        policy(f"DynamoDBReadCapacityUtilization:{table}", "dynamodb", table, read, "TargetTrackingScaling", {
            **utilization, "PredefinedMetricSpecification": {"PredefinedMetricType": "DynamoDBReadCapacityUtilization"}}, 4),
        policy("backlog", "ecs", service, tasks, "TargetTrackingScaling", {
            "TargetValue": 12.5, "CustomizedMetricSpecification": {
                "MetricName": "Backlog", "Namespace": "Fixture/Jobs", "Statistic": "Average", "Unit": "Count",
                "Dimensions": [{"Name": "Queue", "Value": "orders"}]}}),
        policy("team/burst", "ecs", service, tasks, "StepScaling", {
            "AdjustmentType": "ChangeInCapacity", "Cooldown": 60, "MetricAggregationType": "Maximum", "StepAdjustments": [
                {"MetricIntervalLowerBound": 0.0, "MetricIntervalUpperBound": 10.0, "ScalingAdjustment": 1},
                {"MetricIntervalLowerBound": 10.0, "ScalingAdjustment": 2}]}, 0),
    ]

    def respond(action, request):
        if action == "ListTagsForResource" and any(request == {"ResourceARN": t["ScalableTargetARN"]} for t in targets):
            return {"Tags": {"Environment": "fixture"}}
        rows, field = {"DescribeScalableTargets": (targets, "ScalableTargets"),
                       "DescribeScalingPolicies": (policies, "ScalingPolicies")}.get(action, (None, None))
        namespace = request.pop("ServiceNamespace", None)
        if rows is None or not namespace:
            return None
        rows = [row for row in rows if row["ServiceNamespace"] == namespace]
        token = request.pop("NextToken", None)
        if not request:  # discovery
            if len(rows) < 2:
                return {field: rows} if token is None else None
            if token is None:
                return {field: rows[:1], "NextToken": "more"}
            return {field: rows[1:]} if token == "more" else None
        # The provider narrows its reads to one resource and dimension.
        resource = request.pop("ResourceId", None) or (request.pop("ResourceIds", None) or [None])[0]
        dimension, names = request.pop("ScalableDimension", None), request.pop("PolicyNames", None)
        if request or token or not resource or not dimension or (field == "ScalingPolicies") != bool(names):
            return None
        return {field: [row for row in rows if (row["ResourceId"], row["ScalableDimension"]) == (resource, dimension)
                        and (not names or row["PolicyName"] in names)]}

    def identity(kind, attrs):
        if kind == "aws_appautoscaling_target":
            row = next(t for t in targets if t["ScalableDimension"] == attrs["scalable_dimension"])
            if (attrs["id"] != row["ResourceId"] or attrs["min_capacity"] != row["MinCapacity"] or attrs["role_arn"] != row["RoleARN"]
                    or attrs["max_capacity"] != row["MaxCapacity"] or attrs["tags"] != {"Environment": "fixture"}
                    or attrs["suspended_state"][0]["scheduled_scaling_suspended"] != row["SuspendedState"]["ScheduledScalingSuspended"]):
                raise RuntimeError("scalable target lost its bounds, role, tags or suspended state")
        else:
            row = next(p for p in policies if p["PolicyName"] == attrs["name"])
            if attrs["id"] != attrs["name"] or attrs["policy_type"] != row["PolicyType"] or len(attrs["alarm_arns"]) != len(row["Alarms"]):
                raise RuntimeError("scaling policy lost its name, type or alarms")
            if row["PolicyType"] == "TargetTrackingScaling":
                if attrs["target_tracking_scaling_policy_configuration"][0]["target_value"] != row["TargetTrackingScalingPolicyConfiguration"]["TargetValue"]:
                    raise RuntimeError("target tracking policy lost its target value")
            elif len(attrs["step_scaling_policy_configuration"][0]["step_adjustment"]) != 2:
                raise RuntimeError("step scaling policy lost its adjustments")
        return "/".join([attrs["service_namespace"], attrs["resource_id"], attrs["scalable_dimension"], attrs.get("name", "")])

    fixture = json_case(
        key, "application-autoscaling", "AnyScaleFrontendService", respond,
        # Any filter runs the post-refresh cleanup, where both table targets have one ID.
        flags=["--filter=Type=appautoscaling_target;Name=tags.Environment;Value=fixture",
               "--filter=Type=appautoscaling_policy;Name=service_namespace;Value=dynamodb:ecs"],
        expected={"aws_appautoscaling_target": sorted("/".join([t["ServiceNamespace"], t["ResourceId"], t["ScalableDimension"], ""])
                                                      for t in targets),
                  "aws_appautoscaling_policy": sorted("/".join([p["ServiceNamespace"], p["ResourceId"], p["ScalableDimension"], p["PolicyName"]])
                                                      for p in policies)},
        discovery=["DescribeScalableTargets", "DescribeScalingPolicies"], reads=["ListTagsForResource"],
    )
    fixture["args"][1] = "--resources=appautoscaling"
    fixture["identity"] = identity
    fixture["deny_individually"] = fixture["discovery"]
    return fixture
