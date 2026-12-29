# SPDX-License-Identifier: Apache-2.0
"""EventBridge buses, rules, targets, archives and API destinations."""

import json

import aws_case
from aws_api import ACCOUNT, REGION, adoptable


def case(key):
    base = aws_case.case(key)
    env = base["env"]
    del env["SQS_PREFIX"]
    sts, events, monitoring = (f"{name}.{REGION}.amazonaws.com" for name in ("sts", "events", "monitoring"))
    arn = f"arn:aws:events:{REGION}:{ACCOUNT}:"
    bus, nightly, generated = "fixture-orders", "fixture-nightly", "fixture-20240102030405000000000001"
    queue = f"arn:aws:sqs:{REGION}:{ACCOUNT}:fixture-orders"
    role = f"arn:aws:iam::{ACCOUNT}:role/fixture-events"
    token, header = "fedcba9876543210fedcba9876543210", "Bearer fixture-target-credential"
    # Template markers in opaque bodies are literals, not interpolation.
    message = json.dumps({"job": "nightly", "path": "${bucket}/out"})
    policy = {"Version": "2012-10-17", "Statement": [{
        "Sid": "PartnerPut", "Effect": "Allow", "Principal": {"AWS": "arn:aws:iam::210987654321:root"},
        "Action": "events:PutEvents", "Resource": f"{arn}event-bus/{bus}",
    }]}
    pattern = {"source": ["fixture.orders"], "detail": {"total": [{"numeric": [">", 100]}]}}
    connection = f"{arn}connection/fixture/11111111-2222-3333-4444-555555555555"
    buses = {
        "default": {"Name": "default", "Arn": f"{arn}event-bus/default"},
        bus: {"Name": bus, "Arn": f"{arn}event-bus/{bus}", "Policy": json.dumps(policy), "Description": "Order events"},
    }
    rules = {
        ("default", nightly): {
            "Name": nightly, "Arn": f"{arn}rule/{nightly}", "EventBusName": "default", "State": "ENABLED",
            "ScheduleExpression": "rate(1 day)", "Description": "Nightly job"},
        (bus, generated): {
            "Name": generated, "Arn": f"{arn}rule/{bus}/{generated}", "EventBusName": bus, "State": "DISABLED",
            "EventPattern": json.dumps(pattern)},
    }
    # The archive service owns this rule and its replay target.
    managed = {"Name": "Events-Archive-fixture-orders", "Arn": f"{arn}rule/{bus}/Events-Archive-fixture-orders",
               "EventBusName": bus, "State": "ENABLED", "EventPattern": '{"replay-name":[{"exists":false}]}',
               "ManagedBy": "prod.vhs.events.aws.internal"}
    destination = f"{arn}api-destination/fixture-audit/11111111-2222-3333-4444-555555555555"
    targets = {
        ("default", nightly): ([
            {"Id": "queue", "Arn": queue, "Input": message},
            {"Id": "batch", "Arn": f"arn:aws:batch:{REGION}:{ACCOUNT}:job-queue/fixture", "RoleArn": role,
             "BatchParameters": {"JobDefinition": "fixture:1", "JobName": "nightly"}},
        ],),
        (bus, generated): (
            [{"Id": "credential", "Arn": destination, "RoleArn": role,
              "HttpParameters": {"HeaderParameters": {"Authorization": header}}},
             {"Id": "audit", "Arn": destination, "RoleArn": role,
              "HttpParameters": {"HeaderParameters": {"X-Source": "orders"}, "PathParameterValues": ["orders"]}}],
            [{"Id": "queue", "Arn": queue, "DeadLetterConfig": {"Arn": queue + "-dlq"},
              "RetryPolicy": {"MaximumRetryAttempts": 0, "MaximumEventAgeInSeconds": 3600},
              "InputTransformer": {"InputPathsMap": {"id": "$.detail.id"}, "InputTemplate": '{"order": <id>}'}}],
        ),
    }
    archive = {"ArchiveName": "fixture-orders", "EventSourceArn": f"{arn}event-bus/{bus}", "State": "ENABLED",
               "RetentionDays": 30, "Description": "Replay window"}
    creating = {"ArchiveName": "fixture-creating", "EventSourceArn": f"{arn}event-bus/{bus}", "State": "CREATING"}
    audit = {"Name": "fixture-audit", "ApiDestinationArn": destination, "ApiDestinationState": "ACTIVE",
             "ConnectionArn": connection, "HttpMethod": "POST", "InvocationRateLimitPerSecond": 10,
             "InvocationEndpoint": "https://audit.example.test/events/*"}
    webhook = {**audit, "Name": "fixture-webhook", "InvocationEndpoint": f"https://hooks.example.test/services/{token}"}

    def paged(name, request, *pages):
        token = request.pop("NextToken", None)
        index = {None: 0, "page-2": 1}.get(token, len(pages))
        if request or index >= len(pages):
            return None
        return {name: pages[index], **({"NextToken": "page-2"} if index + 1 < len(pages) else {})}

    def respond(operation, request):
        if operation == "ListEventBuses":
            return paged("EventBuses", request, [buses["default"]], [buses[bus]])
        if operation == "ListArchives":
            return paged("Archives", request, [creating], [archive])
        if operation == "ListApiDestinations":
            return paged("ApiDestinations", request, [webhook], [audit])
        if operation == "DescribeEventBus" and set(request) == {"Name"}:
            return buses.get(request["Name"])
        if operation == "DescribeArchive" and request == {"ArchiveName": archive["ArchiveName"]}:
            return {**archive, "ArchiveArn": f"{arn}archive/fixture-orders"}
        if operation == "DescribeApiDestination" and request == {"Name": audit["Name"]}:
            return audit
        if operation == "ListTagsForResource" and set(request) == {"ResourceARN"}:
            known = {entry["Arn"] for entry in (buses[bus], *rules.values())}
            return {"Tags": [{"Key": "Environment", "Value": "fixture"}]} if request["ResourceARN"] in known else None
        parent = request.pop("EventBusName", "default")
        if operation == "ListRules":
            if parent == "default":
                return paged("Rules", request, [rules["default", nightly]])
            return paged("Rules", request, [managed], [rules[bus, generated]]) if parent == bus else None
        if operation == "DescribeRule" and set(request) == {"Name"}:
            rule = rules.get((parent, request["Name"]))
            return rule and {**rule, "CreatedBy": ACCOUNT}
        if operation == "ListTargetsByRule":
            request.pop("Limit", None)
            pages = targets.get((parent, request.pop("Rule", None)))
            return paged("Targets", request, *pages) if pages else None
        return None

    def route(method, host, path, query, headers, body):
        if host == sts:
            return base["route"](method, host, path, query, headers, body)
        auth = headers.get("Authorization", "")
        if (host not in (events, monitoring) or method != "POST" or query
                or not auth.startswith(f"AWS4-HMAC-SHA256 Credential={env['AWS_ACCESS_KEY_ID']}/")
                or f"/{REGION}/{host.split('.')[0]}/aws4_request" not in auth):
            return None
        if host == monitoring:
            # The cloudwatch service also discovers alarms and dashboards.
            # They have no objects here: an empty CBOR map.
            if path.rsplit("/", 1)[1] in ("DescribeAlarms", "ListDashboards"):
                return 200, b"\xa0", {"Content-Type": "application/cbor", "Smithy-Protocol": "rpc-v2-cbor"}
            return None
        target, _, operation = headers.get("X-Amz-Target", "").partition(".")
        result = respond(operation, json.loads(body)) if path == "/" and target == "AWSEvents" else None
        return None if result is None else (200, result, {"Content-Type": "application/x-amz-json-1.1"})

    def identity(kind, attrs):
        if kind == "aws_cloudwatch_event_rule":
            source = rules[attrs["event_bus_name"], attrs["name"]]
            if attrs["state"] != source["State"] or attrs["schedule_expression"] != source.get("ScheduleExpression", ""):
                raise RuntimeError("lost rule state or schedule")
            if "EventPattern" in source and json.loads(attrs["event_pattern"]) != pattern:
                raise RuntimeError("lost event pattern")
        elif kind == "aws_cloudwatch_event_target":
            pages = targets[attrs["event_bus_name"], attrs["rule"]]
            source = next(item for page in pages for item in page if item["Id"] == attrs["target_id"])
            if attrs["arn"] != source["Arn"] or attrs["input"] != source.get("Input", ""):
                raise RuntimeError("lost target")
            if "InputTransformer" in source and attrs["input_transformer"][0]["input_template"] != '{"order": <id>}':
                raise RuntimeError("lost input transformer")
        elif kind == "aws_cloudwatch_event_archive":
            if attrs["event_source_arn"] != archive["EventSourceArn"] or attrs["retention_days"] != 30:
                raise RuntimeError("lost archive source or retention")
        elif kind == "aws_cloudwatch_event_bus_policy" and json.loads(attrs["policy"]) != policy:
            raise RuntimeError("lost bus policy")
        return attrs["id"]

    discovery = [f"AWSEvents.{operation}" for operation in (
        "ListEventBuses", "ListRules", "ListTargetsByRule", "ListArchives", "ListApiDestinations")]
    return adoptable({
        "args": [key, "--resources=cloudwatch", f"--regions={REGION}", "--profile="],
        "env": env, "sensitive": [*base["sensitive"], token, header], "hosts": [sts, events, monitoring], "route": route,
        "expected": {
            "aws_cloudwatch_event_api_destination": ["fixture-audit"], "aws_cloudwatch_event_archive": ["fixture-orders"],
            "aws_cloudwatch_event_bus": [bus], "aws_cloudwatch_event_bus_policy": [bus],
            "aws_cloudwatch_event_rule": [nightly, f"{bus}/{generated}"],
            "aws_cloudwatch_event_target": [f"{nightly}/batch", f"{nightly}/queue", f"{bus}/{generated}/audit", f"{bus}/{generated}/queue"],
        },
        "discovery": discovery,
        "reads": [f"AWSEvents.{operation}" for operation in (
            "DescribeEventBus", "DescribeRule", "ListTargetsByRule", "DescribeArchive", "DescribeApiDestination")],
        "identity": identity,
    }, {"aws_cloudwatch_event_bus": [bus], "aws_cloudwatch_event_rule": [nightly, f"{bus}/{generated}"]})
