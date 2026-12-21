# SPDX-License-Identifier: Apache-2.0
"""Inventory metadata and access policies only, never secret values or versions."""

import json

from aws_api import ACCOUNT, REGION
from aws_json import json_case


def case(key):
    prefix = f"arn:aws:secretsmanager:{REGION}:{ACCOUNT}:secret:"
    name = "platform/fixture"
    arn = prefix + name + "-abC123"
    kms = f"arn:aws:kms:{REGION}:{ACCOUNT}:key/c780d554-9980-4c7a-8ebd-39b3765d2baf"
    secret = {"ARN": arn, "Name": name, "Description": "Synthetic metadata", "KmsKeyId": kms,
              "Tags": [{"Key": "Environment", "Value": "fixture"}], "CreatedDate": 1700000000}
    policy = {"Version": "2012-10-17", "Statement": [{
        "Effect": "Allow", "Principal": {"AWS": f"arn:aws:iam::{ACCOUNT}:role/fixture-reader"},
        "Action": "secretsmanager:DescribeSecret", "Resource": "*",
    }]}
    unexpected = set()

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
        unexpected.add(action)
        return None

    def identity(kind, attrs):
        if unexpected:
            raise RuntimeError(f"non-metadata or out-of-scope operations: {sorted(unexpected)}")
        if kind == "aws_secretsmanager_secret":
            if attrs["kms_key_id"] != kms or attrs["tags"] != {"Environment": "fixture"} or attrs["name"] != name:
                raise RuntimeError("lost secret metadata")
        if kind == "aws_secretsmanager_secret_policy":
            if attrs["secret_arn"] != arn or json.loads(attrs["policy"]) != policy:
                raise RuntimeError("lost or misattributed resource policy")
        return attrs["id"]

    result = json_case(key, "secretsmanager", "secretsmanager", respond,
                       expected={"aws_secretsmanager_secret": [arn], "aws_secretsmanager_secret_policy": [arn]},
                       discovery=["ListSecrets"], reads=["DescribeSecret", "GetResourcePolicy"])
    result["identity"] = identity
    return result
