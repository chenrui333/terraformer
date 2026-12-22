# SPDX-License-Identifier: Apache-2.0
"""Queue settings owned by exactly one of the queue and its standalone resources."""

import json

from aws_api import ACCOUNT, REGION
from aws_json import json_case


def case(key):
    base = f"https://sqs.{REGION}.amazonaws.com/{ACCOUNT}/"
    arn = f"arn:aws:sqs:{REGION}:{ACCOUNT}:"
    # The provider's name_prefix suffix is a timestamp and a counter.
    orders, letters, generated = "fixture-orders", "fixture-orders-dlq", "fixture-20240102030405000000000001"
    gone = "fixture-deleted"
    # "/" in the variable name defeats escaping of simple ${aws:name} forms.
    policy = {"Version": "2012-10-17", "Statement": [{
        "Sid": "TeamSend", "Effect": "Allow", "Principal": {"AWS": f"arn:aws:iam::{ACCOUNT}:root"},
        "Action": "sqs:SendMessage", "Resource": arn + orders,
        "Condition": {"StringEquals": {"aws:ResourceTag/team": "${aws:PrincipalTag/team}"}},
    }]}
    redrive = {"deadLetterTargetArn": arn + letters, "maxReceiveCount": 5}
    allow = {"redrivePermission": "byQueue", "sourceQueueArns": [arn + orders]}

    def compact(document):
        # SQS returns redrive settings without whitespace.
        return json.dumps(document, separators=(",", ":"))

    settings = {
        orders: {"Policy": json.dumps(policy), "RedrivePolicy": compact(redrive), "VisibilityTimeout": "45"},
        letters: {"RedriveAllowPolicy": compact(allow), "MessageRetentionPeriod": "1209600"},
        generated: {},
    }
    pages = {None: {"QueueUrls": [base + gone, base + orders], "NextToken": "page-2"},
             "page-2": {"QueueUrls": [base + letters, base + generated]}}

    def respond(operation, request):
        if operation == "ListQueues":
            token = request.pop("NextToken", None)
            return pages.get(token) if request == {"MaxResults": 1000} else None
        name = request.pop("QueueUrl", "").removeprefix(base)
        if name == gone:
            return 400, {"__type": "com.amazonaws.sqs#QueueDoesNotExist", "message": "The specified queue does not exist."}
        if name not in settings:
            return None
        if operation == "ListQueueTags" and not request:
            return {"Tags": {"Environment": "fixture"}}
        if operation != "GetQueueAttributes":
            return None
        attributes = {
            "QueueArn": arn + name, "VisibilityTimeout": "30", "MaximumMessageSize": "262144",
            "MessageRetentionPeriod": "345600", "DelaySeconds": "0", "ReceiveMessageWaitTimeSeconds": "0",
            "SqsManagedSseEnabled": "true", "CreatedTimestamp": "1700000000", "LastModifiedTimestamp": "1700000000",
            **settings[name],
        }
        names = request.pop("AttributeNames", [])
        if request or not names or names != ["All"] and not {"Policy", "RedrivePolicy", "RedriveAllowPolicy"}.issuperset(names):
            return None
        return {"Attributes": attributes if names == ["All"] else {n: attributes[n] for n in names if n in attributes}}

    def identity(kind, attrs):
        wanted = {"aws_sqs_queue_policy": ("policy", policy), "aws_sqs_queue_redrive_policy": ("redrive_policy", redrive),
                  "aws_sqs_queue_redrive_allow_policy": ("redrive_allow_policy", allow)}
        if kind in wanted:
            field, value = wanted[kind]
            if json.loads(attrs[field]) != value or attrs["queue_url"] != attrs["id"]:
                raise RuntimeError(f"lost {kind} document")
        elif attrs["arn"] != arn + attrs["name"]:
            raise RuntimeError("wrong queue ARN")
        return attrs["id"]

    discovery = ["ListQueues", "GetQueueAttributes"]
    result = json_case(
        key, "sqs", "AmazonSQS", respond,
        expected={"aws_sqs_queue": sorted(base + name for name in settings),
                  "aws_sqs_queue_policy": [base + orders], "aws_sqs_queue_redrive_policy": [base + orders],
                  "aws_sqs_queue_redrive_allow_policy": [base + letters]},
        discovery=discovery, reads=["GetQueueAttributes", "ListQueueTags"],
    )
    result["deny_individually"] = result["discovery"]
    result["identity"] = identity
    return result
