# SPDX-License-Identifier: Apache-2.0
"""Budgets with filters, with a filter expression, with planned limits and with an automatic limit."""

import json

import aws_case
from aws_api import ACCOUNT, REGION


def case(key):
    base = aws_case.case(key)
    env = base["env"]
    del env["SQS_PREFIX"]
    env["AWS_REGION"] = REGION
    sts, host_name = f"sts.{REGION}.amazonaws.com", "budgets.amazonaws.com"
    topic = f"arn:aws:sns:us-east-1:{ACCOUNT}:fixture-budgets"
    team, usage, planned, automatic = "fixture-team-20240102030405000000000001", "fixture-usage", "fixture-planned", "fixture-automatic"
    period = {"Start": 1704067200, "End": 3706473600}

    def budget(name, kind="COST", unit="MONTHLY", **fields):
        return {"BudgetName": name, "BudgetType": kind, "TimeUnit": unit, "TimePeriod": period,
                "CalculatedSpend": {"ActualSpend": {"Amount": "12.5", "Unit": "USD"}}, "LastUpdatedTime": 1704067200, **fields}

    costs = dict.fromkeys((f"Include{name}" for name in ("Credit", "Discount", "OtherSubscription", "Recurring", "Refund", "Subscription",
                                                         "Support", "Tax", "Upfront")), True) | {"UseAmortized": False, "UseBlended": False}
    dollars = {"Amount": "1200.0", "Unit": "USD"}
    budgets = {
        team: budget(team, BudgetLimit=dollars, CostTypes={**costs, "IncludeCredit": False, "IncludeRefund": False},
                     CostFilters={"Service": ["Amazon Elastic Compute Cloud - Compute"], "TagKeyValue": ["user:team$platform"]}),
        usage: budget(usage, BudgetLimit=dollars, Metrics=["UnblendedCost"], FilterExpression={
            "And": [{"Dimensions": {"Key": "SERVICE", "Values": ["Amazon Simple Storage Service"]}},
                    {"Tags": {"Key": "team", "Values": ["platform"]}}]}),
        planned: budget(planned, unit="QUARTERLY", CostTypes=costs, CostFilters={}, BudgetLimit=dollars, PlannedBudgetLimits={
            "1704067200": dollars, "1711929600": {"Amount": "1500.0", "Unit": "USD"},
            "1719792000": {"Amount": "1500.0", "Unit": "USD"}, "1727740800": {"Amount": "1800.0", "Unit": "USD"}}),
        automatic: budget(automatic, CostTypes=costs, CostFilters={}, BudgetLimit=dollars, AutoAdjustData={
            "AutoAdjustType": "HISTORICAL", "LastAutoAdjustTime": 1704067200, "HistoricalOptions": {"BudgetAdjustmentPeriod": 3, "LookBackAvailablePeriods": 3}}),
    }
    actual = {"NotificationType": "ACTUAL", "ComparisonOperator": "GREATER_THAN", "Threshold": 80.0, "ThresholdType": "PERCENTAGE"}
    forecast = {"NotificationType": "FORECASTED", "ComparisonOperator": "GREATER_THAN", "Threshold": 1500.0, "ThresholdType": "ABSOLUTE_VALUE"}
    subscribers = {"ACTUAL": [{"SubscriptionType": "SNS", "Address": topic}, {"SubscriptionType": "EMAIL", "Address": "team@example.test"}],
                   "FORECASTED": [{"SubscriptionType": "EMAIL", "Address": "team@example.test"}]}

    def respond(operation, request):
        if request.pop("AccountId", None) != ACCOUNT:
            return None
        if operation == "DescribeBudgets":
            request.pop("ShowFilterExpression", None)
            token = request.pop("NextToken", None)
            if request or token not in (None, "page-2"):
                return None
            rows = list(budgets.values())
            return {"Budgets": rows[2:]} if token else {"Budgets": rows[:2], "NextToken": "page-2"}
        name = request.get("BudgetName")
        if name not in budgets:
            return None
        if operation == "DescribeBudget":
            return {"Budget": budgets[name]}
        if operation == "DescribeNotificationsForBudget":
            return {"Notifications": [actual, forecast] if name == team else []}
        if operation == "DescribeSubscribersForNotification" and name == team:
            return {"Subscribers": subscribers[request["Notification"]["NotificationType"]]}
        return None

    def route(method, host, path, query, headers, body):
        if host == sts:
            return base["route"](method, host, path, query, headers, body)
        auth = headers.get("Authorization", "")
        if (host != host_name or method != "POST" or path != "/" or query or "/us-east-1/budgets/aws4_request" not in auth
                or not auth.startswith(f"AWS4-HMAC-SHA256 Credential={env['AWS_ACCESS_KEY_ID']}/")):
            return None
        _, _, operation = headers.get("X-Amz-Target", "").partition(".")
        request = json.loads(body)
        known = {f"arn:aws:budgets::{ACCOUNT}:budget/{name}" for name in budgets}
        if operation == "ListTagsForResource" and request.get("ResourceARN") in known:
            result = {"ResourceTags": [{"Key": "Environment", "Value": "fixture"}]}
        else:
            result = respond(operation, request)
        return None if result is None else (200, result, {"Content-Type": "application/x-amz-json-1.1"})

    def identity(kind, attrs):
        name = attrs["name"]
        if attrs["id"] != f"{ACCOUNT}:{name}" or attrs["time_period_start"] != "2024-01-01_00:00":
            raise RuntimeError("budget lost its account, name or start")
        if name == team:
            types = attrs["cost_types"][0]
            if (types["include_credit"], types["include_tax"], len(attrs["cost_filter"]), len(attrs["notification"])) != (False, True, 2, 2):
                raise RuntimeError("budget lost its cost types, filters or notifications")
        if name == usage and (attrs["metrics"] != ["UnblendedCost"] or len(attrs["filter_expression"][0]["and"]) != 2):
            raise RuntimeError("budget lost its filter expression")
        if name == planned and len(attrs["planned_limit"]) != 4:
            raise RuntimeError("budget lost a planned limit")
        if name == automatic and attrs["auto_adjust_data"][0]["historical_options"][0]["budget_adjustment_period"] != 3:
            raise RuntimeError("budget lost its automatic limit")
        return attrs["id"]

    prefix = "AWSBudgetServiceGateway."
    return {
        "args": [key, "--resources=budgets", "--profile="], "env": env, "sensitive": base["sensitive"], "hosts": [sts, host_name],
        "route": route, "identity": identity, "expected": {"aws_budgets_budget": sorted(f"{ACCOUNT}:{name}" for name in budgets)},
        "discovery": [prefix + "DescribeBudgets"],
        "reads": [prefix + name for name in ("DescribeBudget", "DescribeNotificationsForBudget", "DescribeSubscribersForNotification", "ListTagsForResource")],
    }
