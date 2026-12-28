# SPDX-License-Identifier: Apache-2.0
"""Group-local IDs, paged scaling actions and policies, and managed exclusions."""
from aws_api import ACCOUNT, REGION, adoptable, query_case
from aws_xml import items, xml


def case(key):
    arn = f"arn:aws:autoscaling:{REGION}:{ACCOUNT}"
    groups = ["blue", "green"]
    target = f"arn:aws:elasticloadbalancing:{REGION}:{ACCOUNT}:targetgroup/web/0123456789abcdef"
    hook = {"LifecycleHookName": "drain", "LifecycleTransition": "autoscaling:EC2_INSTANCE_TERMINATING",
            "DefaultResult": "CONTINUE", "HeartbeatTimeout": 300, "NotificationMetadata": "drain-${env}"}
    schedules = [{"ScheduledActionName": name, "Recurrence": cron, "TimeZone": "America/New_York",
                  "DesiredCapacity": size, "MinSize": 0, "MaxSize": 5,
                  "StartTime": "2099-01-01T00:00:00Z" if name == "open" else "2024-01-01T00:00:00Z",
                  "ScheduledActionARN": f"{arn}:scheduledAction:1:autoScalingGroupName/blue:scheduledActionName/{name}"}
                 for name, cron, size in [("open", "0 9 * * 1-5", 3), ("close", "0 18 * * 1-5", 0)]]
    policies = [
        {"PolicyName": "burst", "PolicyType": "SimpleScaling", "AdjustmentType": "ChangeInCapacity",
         "ScalingAdjustment": 2, "Cooldown": 60},
        {"PolicyName": "cpu", "PolicyType": "TargetTrackingScaling", "EstimatedInstanceWarmup": 120,
         "TargetTrackingConfiguration": {"TargetValue": 65.0, "DisableScaleIn": False,
                                          "PredefinedMetricSpecification": {"PredefinedMetricType": "ASGAverageCPUUtilization"}}},
        {"PolicyName": "backlog", "PolicyType": "TargetTrackingScaling",
         "TargetTrackingConfiguration": {"TargetValue": 10.0, "DisableScaleIn": False,
                                          "CustomizedMetricSpecification": {"MetricName": "Backlog",
                                                                            "Namespace": "Fixture/Jobs",
                                                                            "Statistic": "Average"}}},
        {"PolicyName": "step", "PolicyType": "StepScaling", "AdjustmentType": "ChangeInCapacity",
         "MetricAggregationType": "Average", "StepAdjustments": items("member",
             {"MetricIntervalLowerBound": 0, "MetricIntervalUpperBound": 10, "ScalingAdjustment": 1},
             {"MetricIntervalLowerBound": 10, "ScalingAdjustment": 2})},
    ]
    for row in policies:
        row.update(Enabled=True, PolicyARN=f"{arn}:scalingPolicy:1:autoScalingGroupName/blue:policyName/{row['PolicyName']}")
    blue = {"AutoScalingGroupName": "blue", "AutoScalingGroupARN": f"{arn}:autoScalingGroup:1:autoScalingGroupName/blue",
            "MinSize": 0, "MaxSize": 5, "DesiredCapacity": 3, "DefaultCooldown": 300, "HealthCheckType": "EC2",
            "HealthCheckGracePeriod": 300, "AvailabilityZones": items("member", REGION + "a"),
            "VPCZoneIdentifier": "subnet-0123456789abcdef0", "NewInstancesProtectedFromScaleIn": False,
            "TargetGroupARNs": items("member", target),
            "TrafficSources": items("member", {"Identifier": target, "Type": "elbv2"}),
            "AvailabilityZoneDistribution": {"CapacityDistributionStrategy": "balanced-best-effort"},
            "CapacityReservationSpecification": {"CapacityReservationPreference": "default"},
            "LaunchTemplate": {"LaunchTemplateId": "lt-0123456789abcdef0", "LaunchTemplateName": "workers", "Version": "3"}}
    actions = {
        "DescribeLifecycleHooks": ("LifecycleHooks", "LifecycleHookName",
                                   [hook, {"LifecycleHookName": "CodeDeploy-managed-automatic-launch-fixture"}]),
        "DescribeScheduledActions": ("ScheduledUpdateGroupActions", "ScheduledActionName", schedules),
        "DescribePolicies": ("ScalingPolicies", "PolicyName", policies + [{"PolicyName": "ECSManagedAutoScalingPolicy-fixture"}]),
    }

    def respond(action, params):
        if action == "DescribeAutoScalingGroups":
            if params == {"AutoScalingGroupNames.member.1": "blue"}:
                return xml(AutoScalingGroups=items("member", blue))
            if params.pop("IncludeManagedResources", None) != "false":
                return None
            if not params:
                return xml(AutoScalingGroups=items("member", blue), NextToken="more")
            if params == {"NextToken": "more"}:
                return xml(AutoScalingGroups=items("member", {"AutoScalingGroupName": "green"},
                           {"AutoScalingGroupName": "managed", "Tags": items("member", {"Key": "eks:nodegroup-name", "Value": "workers"})}))
            return None
        group = params.pop("AutoScalingGroupName", None)
        if group not in groups or action not in actions:
            return None
        collection, field, rows = actions[action]
        if group != "blue" and action != "DescribeLifecycleHooks":
            return None
        token = None
        selector = field + "s.member.1"
        if selector in params:
            name = params.pop(selector)
            rows = [r for r in rows if r[field] == name]
        elif action != "DescribeLifecycleHooks":
            if params.pop("IncludeManagedResources", None) != "false":
                return None
            if not params:
                rows, token = rows[:1], "next"
            elif params.pop("NextToken", None) == "next":
                rows = rows[1:]
            else:
                return None
        if not params and rows:
            return xml(**{collection: items("member", *[dict(r, AutoScalingGroupName=group) for r in rows])}, NextToken=token)
        return None

    def identity(kind, attrs):
        name = attrs["id"]
        if kind == "aws_autoscaling_group":
            if (attrs["arn"] != blue["AutoScalingGroupARN"] or attrs["vpc_zone_identifier"] != [blue["VPCZoneIdentifier"]]
                    or attrs["target_group_arns"] != [target] or attrs["traffic_source"] != [{"identifier": target, "type": "elbv2"}]
                    or attrs["launch_template"][0]["id"] != blue["LaunchTemplate"]["LaunchTemplateId"]):
                raise RuntimeError("wrong scaling group or instance source")
            return name
        if kind == "aws_autoscaling_schedule":
            row = next(s for s in schedules if s["ScheduledActionName"] == name)
            if (attrs["scheduled_action_name"], attrs["desired_capacity"], attrs["recurrence"], attrs["time_zone"], attrs["start_time"]) != (
                    name, row["DesiredCapacity"], row["Recurrence"], row["TimeZone"], row["StartTime"]):
                raise RuntimeError("schedule lost its name, capacity or local time")
        elif kind == "aws_autoscaling_policy":
            row = next(p for p in policies if p["PolicyName"] == name)
            if attrs["name"] != name or attrs["policy_type"] != row["PolicyType"] or attrs["arn"] != row["PolicyARN"]:
                raise RuntimeError("wrong scaling policy identity")
            if name == "cpu" and attrs["target_tracking_configuration"][0]["target_value"] != 65:
                raise RuntimeError("lost target value")
            if name == "backlog":
                metric = attrs["target_tracking_configuration"][0]["customized_metric_specification"][0]
                if (metric["namespace"], metric["metric_name"], metric["statistic"]) != ("Fixture/Jobs", "Backlog", "Average"):
                    raise RuntimeError("lost customized metric")
            if name == "step" and sorted(s["scaling_adjustment"] for s in attrs["step_adjustment"]) != [1, 2]:
                raise RuntimeError("lost step adjustments")
            if name == "burst" and attrs["scaling_adjustment"] != 2:
                raise RuntimeError("lost simple adjustment")
        elif (attrs["name"], attrs["lifecycle_transition"], attrs["notification_metadata"]) != (
                name, hook["LifecycleTransition"], hook["NotificationMetadata"]):
            raise RuntimeError("lost lifecycle hook metadata")
        return attrs["autoscaling_group_name"] + "/" + name

    def check_hcl(files):
        hcl = "\n".join(files.values())
        if "target_group_arns" not in hcl or target not in hcl or "traffic_source" in hcl:
            raise RuntimeError("expected a single target group attachment in configuration")

    fixture = query_case(
        key, "auto_scaling", "autoscaling", respond,
        flags=["--filter=autoscaling_group=blue", "--filter=Type=autoscaling_lifecycle_hook;Name=name;Value=drain",
               "--filter=Type=autoscaling_schedule;Name=autoscaling_group_name;Value=blue",
               "--filter=Type=autoscaling_policy;Name=autoscaling_group_name;Value=blue"],
        expected={"aws_autoscaling_group": ["blue"], "aws_autoscaling_lifecycle_hook": ["blue/drain", "green/drain"],
                  "aws_autoscaling_schedule": ["blue/close", "blue/open"],
                  "aws_autoscaling_policy": ["blue/backlog", "blue/burst", "blue/cpu", "blue/step"]},
        discovery=["DescribeAutoScalingGroups", *actions], reads=["DescribeAutoScalingGroups", *actions],
    )
    fixture["identity"] = identity
    fixture["check_hcl"] = check_hcl

    def scan(action, params):
        if action == "DescribeAutoScalingGroups" and params == {"IncludeInstances": "false", "IncludeManagedResources": "true"}:
            return xml(AutoScalingGroups=items("member", {**blue, "Tags": ""}))
        return None

    return adoptable(fixture, {"aws_autoscaling_group": ["blue"]},
                     state_only={"aws_autoscaling_group": ["force_delete", "force_delete_warm_pool", "ignore_failed_scaling_activities", "wait_for_capacity_timeout"]},
                     scan=query_case(key, "", "autoscaling", scan, expected={}, discovery=[], reads=[]))
