# SPDX-License-Identifier: Apache-2.0
"""Inventory metadata and access policies only, never secret values or versions."""

import json

from aws_api import ACCOUNT, REGION, adoptable
from aws_json import json_case


def case(key):
    prefix = f"arn:aws:secretsmanager:{REGION}:{ACCOUNT}:secret:"
    name = "platform/fixture"
    arn = prefix + name + "-abC123"
    kms = f"arn:aws:kms:{REGION}:{ACCOUNT}:key/c780d554-9980-4c7a-8ebd-39b3765d2baf"
    function = f"arn:aws:lambda:{REGION}:{ACCOUNT}:function:rotate-fixture"
    schedule = "cron(0 4 ? * SUN *)"
    secret = {"ARN": arn, "Name": name, "Description": "Synthetic metadata", "KmsKeyId": kms,
              "RotationEnabled": True, "RotationLambdaARN": function,
              "RotationRules": {"ScheduleExpression": schedule, "Duration": "2h", "AutomaticallyAfterDays": 7},
              "Tags": [{"Key": "Environment", "Value": "fixture"}], "CreatedDate": 1700000000}
    policy = {"Version": "2012-10-17", "Statement": [{
        "Effect": "Allow", "Principal": {"AWS": f"arn:aws:iam::{ACCOUNT}:role/fixture-reader"},
        "Action": "secretsmanager:DescribeSecret", "Resource": "*",
    }]}

    def respond(action, request):
        if action == "ListSecrets" and not request:
            return {"SecretList": [
                {"Name": "rds!cluster", "ARN": prefix + "rds!cluster-abc123", "OwningService": "rds"},
                {"Name": "replica", "ARN": prefix + "replica-abc123", "PrimaryRegion": "us-east-1"},
                {"Name": "gone", "ARN": prefix + "gone-abc123", "DeletedDate": 1800000000},
            ], "NextToken": "customer"}
        if action == "ListSecrets" and request == {"NextToken": "customer"}:
            return {"SecretList": [secret]}
        if request == {"SecretId": arn}:
            if action == "DescribeSecret":
                return secret
            if action == "GetResourcePolicy":
                return {"ARN": arn, "Name": name, "ResourcePolicy": json.dumps(policy)}
        return None

    def identity(kind, attrs):
        if kind == "aws_secretsmanager_secret":
            if attrs["kms_key_id"] != kms or attrs["tags"] != {"Environment": "fixture"} or attrs["name"] != name:
                raise RuntimeError("lost secret metadata")
        if kind == "aws_secretsmanager_secret_rotation":
            rule = attrs["rotation_rules"][0]
            if (attrs["secret_id"] != arn or not attrs["rotation_enabled"] or attrs["rotation_lambda_arn"] != function
                    or rule["schedule_expression"] != schedule or rule["duration"] != "2h" or rule["automatically_after_days"]):
                raise RuntimeError("lost rotation ownership or configured a conflicting interval")
        if kind == "aws_secretsmanager_secret_policy":
            if attrs["secret_arn"] != arn or json.loads(attrs["policy"]) != policy:
                raise RuntimeError("lost or misattributed resource policy")
        return attrs["id"]

    result = json_case(key, "secretsmanager", "secretsmanager", respond,
                       expected={"aws_secretsmanager_secret": [arn], "aws_secretsmanager_secret_policy": [arn],
                                 "aws_secretsmanager_secret_rotation": [arn]},
                       discovery=["ListSecrets", "GetResourcePolicy"], reads=["DescribeSecret", "GetResourcePolicy"])
    def check_hcl(files):
        text = "\n".join(files.values())
        if schedule not in text or function not in text or "automatically_after_days" in text:
            raise RuntimeError("expected only the authored rotation schedule and Lambda reference")

    result["check_hcl"] = check_hcl
    result["identity"] = identity

    def scan(action, request):
        request.pop("IncludePlannedDeletion", None)
        return respond(action, request)

    return adoptable(result, {"aws_secretsmanager_secret": [arn]},
                     state_only={"aws_secretsmanager_secret": ["force_overwrite_replica_secret", "recovery_window_in_days"]},
                     scan=json_case(key, "secretsmanager", "secretsmanager", scan, expected={}, discovery=[], reads=[]))
