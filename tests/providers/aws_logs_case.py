# SPDX-License-Identifier: Apache-2.0
"""Log groups with their metric filters, subscriptions and account or resource policies."""

import json

from aws_api import ACCOUNT, REGION
from aws_json import json_case


def case(key):
    prefix = f"arn:aws:logs:{REGION}:{ACCOUNT}:log-group:"
    api, delivery = "/fixture/api", "fixture-delivery"
    # A name with Terraform's unique suffix makes the provider report name_prefix too.
    batch = "fixture-batch-20240102030405060700000001"
    kms = f"arn:aws:kms:{REGION}:{ACCOUNT}:key/c780d554-9980-4c7a-8ebd-39b3765d2baf"
    groups = {
        api: {"retentionInDays": 30, "kmsKeyId": kms, "logGroupClass": "STANDARD"},
        batch: {"logGroupClass": "STANDARD"},
        # The service fixes retention at a value the provider refuses in configuration.
        delivery: {"logGroupClass": "DELIVERY", "retentionInDays": 2},
    }
    groups = {name: {"logGroupName": name, "arn": prefix + name + ":*", "logGroupArn": prefix + name,
                     "creationTime": 1700000000000, "deletionProtectionEnabled": False, **fields}
              for name, fields in groups.items()}
    # The same filter name is valid in every group; an empty pattern matches all events.
    metrics = [{"logGroupName": group, "filterName": "errors", "filterPattern": pattern, "applyOnTransformedLogs": False,
                "metricTransformations": [{"metricName": "Errors", "metricNamespace": "Fixture/API", "metricValue": "1",
                                           "defaultValue": 0, "unit": "Count"}]}
               for group, pattern in ((api, '{ $.level = "error" }'), (batch, ""))]
    stream = f"arn:aws:firehose:{REGION}:{ACCOUNT}:deliverystream/fixture-archive"
    role = f"arn:aws:iam::{ACCOUNT}:role/fixture-logs"
    subscription = {"logGroupName": api, "filterName": "archive", "filterPattern": "", "destinationArn": stream,
                    "roleArn": role, "distribution": "ByLogStream", "applyOnTransformedLogs": False}

    def document(service, resource):
        return {"Version": "2012-10-17", "Statement": [{
            "Sid": "Fixture", "Effect": "Allow", "Principal": {"Service": service}, "Action": "logs:PutLogEvents",
            "Resource": resource, "Condition": {"StringEquals": {"aws:ResourceTag/team": "${aws:PrincipalTag/team}"}}}]}

    account = document("es.amazonaws.com", prefix + "/fixture/*")
    resource = document("delivery.logs.amazonaws.com", prefix + api + ":log-stream:*")
    # CloudWatch creates this policy for vended logs and keeps appending to it.
    vended = {"policyName": "AWSLogDeliveryWrite20150319", "policyDocument": json.dumps(resource), "policyScope": "ACCOUNT"}
    account_policy = {"policyName": "fixture-opensearch", "policyDocument": json.dumps(account), "policyScope": "ACCOUNT"}
    resource_policy = {"resourceArn": prefix + api, "policyDocument": json.dumps(resource), "policyScope": "RESOURCE",
                       "revisionId": "1"}

    def respond(action, request):
        if action == "DescribeLogGroups":
            if not request:
                return {"logGroups": [groups[api]], "nextToken": "groups-2"}
            if request == {"nextToken": "groups-2"}:
                return {"logGroups": [groups[batch], groups[delivery]]}
            if set(request) == {"logGroupNamePrefix"} and request["logGroupNamePrefix"] in groups:
                return {"logGroups": [groups[request["logGroupNamePrefix"]]]}
        if action == "ListTagsForResource" and request.get("resourceArn", "").removeprefix(prefix) in groups:
            return {"tags": {"Environment": "fixture"}}
        if action == "DescribeMetricFilters":
            if request in ({}, {"nextToken": "filters-2"}):
                return {"metricFilters": metrics[1:] if request else metrics[:1],
                        **({} if request else {"nextToken": "filters-2"})}
            if request.get("filterNamePrefix") == "errors" and len(request) == 2:
                return {"metricFilters": [m for m in metrics if m["logGroupName"] == request.get("logGroupName")]}
        if action == "DescribeSubscriptionFilters":
            # Delivery groups have no subscriptions, so asking for them is a defect.
            if request == {"logGroupName": api}:
                return {"subscriptionFilters": [], "nextToken": "subscriptions-2"}
            if request in ({"logGroupName": api, "nextToken": "subscriptions-2"},
                           {"logGroupName": api, "filterNamePrefix": "archive"}):
                return {"subscriptionFilters": [subscription]}
            if request == {"logGroupName": batch}:
                return {"subscriptionFilters": []}
        if action == "DescribeResourcePolicies":
            if not request:
                return {"resourcePolicies": [vended], "nextToken": "policies-2"}
            if request == {"nextToken": "policies-2"}:
                return {"resourcePolicies": [account_policy]}
            if request.get("policyScope") == "RESOURCE" and len(request) == 2:
                name = request.get("resourceArn", "").removeprefix(prefix)
                if name in groups:
                    return {"resourcePolicies": [resource_policy] if name == api else []}
        return None

    def identity(kind, attrs):
        if kind == "aws_cloudwatch_log_group":
            want = groups[attrs["name"]]
            if attrs["log_group_class"] != want["logGroupClass"] or attrs["tags"] != {"Environment": "fixture"}:
                raise RuntimeError("log group class or tags lost")
            if attrs["name"] == api and (attrs["retention_in_days"], attrs["kms_key_id"]) != (30, kms):
                raise RuntimeError("log group retention or key lost")
        elif kind == "aws_cloudwatch_log_metric_filter":
            want = next(m for m in metrics if m["logGroupName"] == attrs["log_group_name"])
            if attrs["pattern"] != want["filterPattern"] or attrs["metric_transformation"][0]["default_value"] != "0":
                raise RuntimeError("metric filter pattern or zero default lost")
            return f"{attrs['log_group_name']}:{attrs['id']}"
        elif kind == "aws_cloudwatch_log_subscription_filter":
            if (attrs["destination_arn"], attrs["role_arn"], attrs["filter_pattern"]) != (stream, role, ""):
                raise RuntimeError("subscription destination or pattern lost")
        elif json.loads(attrs["policy_document"]) != (resource if attrs["resource_arn"] else account):
            raise RuntimeError("resource policy lost")
        return attrs["id"]

    result = json_case(
        key, "logs", "Logs_20140328", respond,
        # Post-refresh filters restrict the four types without hiding extra objects.
        flags=["--filter=Type=cloudwatch_log_group;Name=log_group_class;Value=STANDARD:DELIVERY",
               f"--filter=Type=cloudwatch_log_metric_filter;Name=log_group_name;Value={api}:{batch}",
               f"--filter=Type=cloudwatch_log_subscription_filter;Name=log_group_name;Value={api}:{batch}",
               "--filter=Type=cloudwatch_log_resource_policy;Name=policy_scope;Value=ACCOUNT:RESOURCE"],
        expected={"aws_cloudwatch_log_group": sorted(groups),
                  "aws_cloudwatch_log_metric_filter": sorted([f"{api}:errors", f"{batch}:errors"]),
                  "aws_cloudwatch_log_subscription_filter": [f"{api}|archive"],
                  "aws_cloudwatch_log_resource_policy": sorted(["fixture-opensearch", prefix + api])},
        discovery=["DescribeLogGroups", "DescribeMetricFilters", "DescribeSubscriptionFilters", "DescribeResourcePolicies"],
        reads=["ListTagsForResource"],
    )
    result["identity"] = identity
    result["deny_individually"] = result["discovery"]
    return result
