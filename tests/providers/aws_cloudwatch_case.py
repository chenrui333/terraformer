# SPDX-License-Identifier: Apache-2.0
"""User-owned alarms and dashboards, excluding alarms rewritten by a target-tracking policy."""

import json

import aws_cbor
from aws_api import ACCOUNT, REGION, api_case


def case(key):
    prefix = f"arn:aws:cloudwatch:{REGION}:{ACCOUNT}:alarm:"
    topic = f"arn:aws:sns:{REGION}:{ACCOUNT}:fixture-oncall"
    rule = 'ALARM("fixture-api-5xx") AND NOT ALARM("fixture-latency")'
    band = "ANOMALY_DETECTION_BAND(m1, 2)"
    policy = f"arn:aws:autoscaling:{REGION}:{ACCOUNT}:scalingPolicy:6d8972f3:resource/ecs/service/fixture/api:policyName/cpu"
    warning = f"DO NOT EDIT OR DELETE. For TargetTrackingScaling policy {policy}."
    promql = 'sum by (service) (rate(http_errors_total{env="prod"}[5m])) > 5'

    def stat(name, statistic, **extra):
        return {"Metric": {"Namespace": "Fixture/API", "MetricName": name,
                           "Dimensions": [{"Name": "Service", "Value": "api"}]},
                "Period": 300, "Stat": statistic, **extra}

    common = {"ActionsEnabled": True, "AlarmActions": [topic], "OKActions": [], "InsufficientDataActions": [],
              "StateValue": "OK", "StateReason": "fixture"}
    metrics = {
        # A zero threshold and an escaped template marker must both survive HCL.
        "fixture-api-5xx": {
            "AlarmDescription": "Errors in ${stage}", "MetricName": "HTTPCode_Target_5XX_Count",
            "Namespace": "AWS/ApplicationELB", "Statistic": "Sum", "Period": 60, "EvaluationPeriods": 3,
            "DatapointsToAlarm": 2, "Threshold": 0.0, "ComparisonOperator": "GreaterThanThreshold",
            "TreatMissingData": "notBreaching", "Dimensions": [{"Name": "LoadBalancer", "Value": "app/api/0123456789abcdef"}],
        },
        "fixture-error-rate": {
            "EvaluationPeriods": 1, "Threshold": 1.5, "ComparisonOperator": "GreaterThanOrEqualToThreshold", "Metrics": [
                {"Id": "rate", "Expression": "errors / requests * 100", "Label": "Error rate", "ReturnData": True},
                {"Id": "errors", "MetricStat": stat("Errors", "Sum", Unit="Count"), "ReturnData": False},
                {"Id": "requests", "MetricStat": stat("Requests", "Sum"), "ReturnData": False}],
        },
        "fixture-latency": {
            "EvaluationPeriods": 2, "ThresholdMetricId": "ad1", "ComparisonOperator": "GreaterThanUpperThreshold",
            "Metrics": [{"Id": "ad1", "Expression": band, "ReturnData": True},
                        {"Id": "m1", "MetricStat": stat("Latency", "p99"), "ReturnData": True}],
        },
        # Copied text alone does not make an alarm service-owned: it only pages.
        "fixture-copied": {
            "AlarmDescription": warning, "MetricName": "CPUUtilization", "Namespace": "AWS/ECS", "Statistic": "Average",
            "Period": 60, "EvaluationPeriods": 3, "Threshold": 80.0, "ComparisonOperator": "GreaterThanThreshold",
        },
        "fixture-promql": {
            "EvaluationInterval": 60,
            "EvaluationCriteria": {"PromQLCriteria": {"Query": promql, "PendingPeriod": 300, "RecoveryPeriod": 120}},
        },
    }
    composites = {"fixture-api-degraded": {
        "AlarmRule": rule, "AlarmDescription": "API is degraded", "ActionsSuppressor": prefix + "fixture-promql",
        "ActionsSuppressorExtensionPeriod": 60, "ActionsSuppressorWaitPeriod": 120,
    }}
    alarms = {name: {**common, "AlarmName": name, "AlarmArn": prefix + name, **fields}
              for name, fields in {**metrics, **composites}.items()}
    tracking = "TargetTracking-service/fixture/api-AlarmHigh-0f3c1a52-5d1e-4a63-8c43-0b8ed1a4c3d2"
    owned = {**common, "AlarmName": tracking, "AlarmArn": prefix + tracking, "AlarmActions": [policy],
             "AlarmDescription": warning,
             "MetricName": "CPUUtilization", "Namespace": "AWS/ECS", "Statistic": "Average", "Period": 60,
             "EvaluationPeriods": 3, "Threshold": 50.0, "ComparisonOperator": "GreaterThanThreshold"}
    bodies = {name: json.dumps({"widgets": [{"type": "metric", "x": 0, "y": 0, "width": 12, "height": 6, "properties": {
        "region": REGION, "title": title,
        "metrics": [["AWS/EC2", "CPUUtilization", {"label": "${PROP('MetricName')} max: ${MAX}"}]],
    }}]}, separators=(",", ":")) for name, title in (("fixture-ops", "Operations"), ("fixture-slo", "Objectives"))}
    names = list(bodies)

    def respond(action, request):
        if action == "DescribeAlarms":
            kinds = request.get("AlarmTypes")
            wanted = request.get("AlarmNames")
            if wanted is None:
                if sorted(kinds or []) != ["CompositeAlarm", "MetricAlarm"]:
                    return None
                if set(request) == {"AlarmTypes"}:
                    return {"MetricAlarms": [owned, alarms["fixture-api-5xx"]], "CompositeAlarms": [], "NextToken": "alarms-2"}
                if request.get("NextToken") == "alarms-2" and len(request) == 2:
                    return {"MetricAlarms": [alarms[name] for name in list(metrics)[1:]],
                            "CompositeAlarms": [alarms[name] for name in composites]}
                return None
            for kind, group in (("MetricAlarm", metrics), ("CompositeAlarm", composites)):
                if kinds == [kind] and len(wanted) == 1 and wanted[0] in group and len(request) == 2:
                    return {"MetricAlarms": [], "CompositeAlarms": [], kind + "s": [alarms[wanted[0]]]}
        if action == "ListTagsForResource" and request.get("ResourceARN", "").removeprefix(prefix) in alarms:
            return {"Tags": [{"Key": "Environment", "Value": "fixture"}]}
        if action == "ListDashboards" and request in ({}, {"NextToken": "dashboards-2"}):
            entry = {"DashboardName": names[1 if request else 0]}
            return {"DashboardEntries": [entry], **({} if request else {"NextToken": "dashboards-2"})}
        if action == "GetDashboard" and set(request) == {"DashboardName"} and request["DashboardName"] in bodies:
            name = request["DashboardName"]
            return {"DashboardArn": f"arn:aws:cloudwatch::{ACCOUNT}:dashboard/{name}", "DashboardName": name,
                    "DashboardBody": bodies[name]}
        return None

    service = "/service/GraniteServiceVersion20100801/operation/"

    def handle(method, host, path, query, body):
        if method != "POST" or query or not path.startswith(service):
            return None
        result = respond(path.removeprefix(service), aws_cbor.loads(body) if body else {})
        if result is not None:
            return 200, aws_cbor.dumps(result), {"Content-Type": "application/cbor", "Smithy-Protocol": "rpc-v2-cbor"}
        return None

    def identity(kind, attrs):
        name = attrs["id"]
        if kind == "aws_cloudwatch_dashboard":
            if json.loads(attrs["dashboard_body"]) != json.loads(bodies[name]):
                raise RuntimeError("dashboard body or dynamic labels changed")
            return name
        if attrs["alarm_actions"] != [topic] or attrs["tags"] != {"Environment": "fixture"}:
            raise RuntimeError(f"{name} lost its actions or tags")
        if kind == "aws_cloudwatch_composite_alarm":
            suppressor = {"alarm": prefix + "fixture-promql", "extension_period": 60, "wait_period": 120}
            if attrs["alarm_rule"] != rule or attrs["actions_suppressor"] != [suppressor]:
                raise RuntimeError("composite rule or suppressor lost")
        elif name == "fixture-api-5xx":
            if (attrs["threshold"], attrs["datapoints_to_alarm"], attrs["treat_missing_data"]) != (0, 2, "notBreaching"):
                raise RuntimeError("alarm evaluation settings lost")
        elif name == "fixture-error-rate":
            if {query["id"] for query in attrs["metric_query"]} != {"rate", "errors", "requests"}:
                raise RuntimeError("metric math inputs lost")
        elif name == "fixture-latency":
            if attrs["threshold_metric_id"] != "ad1" or band not in {q["expression"] for q in attrs["metric_query"]}:
                raise RuntimeError("anomaly band lost")
        elif name == "fixture-copied":
            if attrs["alarm_description"] != warning or attrs["threshold"] != 80:
                raise RuntimeError("user alarm with copied text changed")
        elif attrs["evaluation_criteria"][0]["promql_criteria"] != [
                {"query": promql, "pending_period": 300, "recovery_period": 120}]:
            raise RuntimeError("PromQL criteria lost")
        return name

    result = api_case(
        key, "cloudwatch", "monitoring", handle,
        # Post-refresh filters skip EventBridge without hiding a wrongly selected alarm.
        flags=["--filter=Type=cloudwatch_metric_alarm;Name=actions_enabled;Value=true",
               "--filter=Type=cloudwatch_composite_alarm;Name=actions_enabled;Value=true",
               f"--filter=cloudwatch_dashboard={':'.join(names)}"],
        expected={"aws_cloudwatch_metric_alarm": sorted(metrics), "aws_cloudwatch_composite_alarm": list(composites),
                  "aws_cloudwatch_dashboard": names},
        discovery=["DescribeAlarms", "ListDashboards"],
        reads=["DescribeAlarms", "GetDashboard", "ListTagsForResource"],
    )
    result["identity"] = identity
    result["operation"] = lambda path, body: path.removeprefix(service)
    result["deny_individually"] = result["discovery"]
    return result
