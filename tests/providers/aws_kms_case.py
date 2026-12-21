# SPDX-License-Identifier: Apache-2.0

import json

from aws_api import ACCOUNT, REGION
from aws_json import json_case


def case(key):
    arn = f"arn:aws:kms:{REGION}:{ACCOUNT}:"
    owned = "c780d554-9980-4c7a-8ebd-39b3765d2baf"
    managed = "73c56a77-f341-467b-bc43-52ea10b3c495"
    pending = "1d33edef-e835-42b7-932e-0f393b914b79"
    alias = "alias/platform/fixture"
    policy = {"Version": "2012-10-17", "Statement": [{
        "Effect": "Allow", "Principal": {"AWS": f"arn:aws:iam::{ACCOUNT}:root"},
        "Action": "kms:*", "Resource": "*",
    }, {
        "Effect": "Allow", "Principal": {"AWS": f"arn:aws:iam::{ACCOUNT}:role/fixture"},
        "Action": "kms:Decrypt", "Resource": "*",
        "Condition": {"StringEquals": {"kms:EncryptionContext:team": "${aws:PrincipalTag/team}"}},
    }]}

    def respond(action, request):
        if action == "ListKeys" and request in ({}, {"Marker": "keys2"}):
            ids = [owned] if request else [managed, pending]
            return {"Keys": [{"KeyId": k, "KeyArn": arn + "key/" + k} for k in ids],
                    **({"Truncated": False} if request else {"Truncated": True, "NextMarker": "keys2"})}
        if action == "ListAliases" and request in ({}, {"Marker": "aliases2"}):
            name, target = (alias, owned) if request else ("alias/aws/s3", managed)
            return {"Aliases": [{"AliasName": name, "AliasArn": arn + name, "TargetKeyId": target}],
                    **({"Truncated": False} if request else {"Truncated": True, "NextMarker": "aliases2"})}
        key_id = request.get("KeyId")
        if action == "DescribeKey" and key_id in (owned, managed, pending):
            return {"KeyMetadata": {
                "KeyId": key_id, "AWSAccountId": ACCOUNT, "Arn": arn + "key/" + key_id,
                "KeyManager": "AWS" if key_id == managed else "CUSTOMER", "CreationDate": 1700000000,
                "KeyState": "PendingDeletion" if key_id == pending else "Enabled", "Enabled": key_id != pending,
                "Origin": "AWS_KMS", "MultiRegion": False, "Description": "Platform envelope key",
                "KeyUsage": "ENCRYPT_DECRYPT", "KeySpec": "SYMMETRIC_DEFAULT",
            }}
        if key_id != owned:
            return None
        if action == "ListGrants":
            return {"Grants": [], "Truncated": False}
        if action == "GetKeyPolicy" and request.get("PolicyName") == "default":
            return {"PolicyName": "default", "Policy": json.dumps(policy)}
        if action == "GetKeyRotationStatus":
            return {"KeyRotationEnabled": True, "RotationPeriodInDays": 180}
        if action == "ListResourceTags":
            return {"Tags": [{"TagKey": "Environment", "TagValue": "fixture"}], "Truncated": False}
        return None

    def identity(kind, attrs):
        if kind == "aws_kms_key":
            if (attrs["rotation_period_in_days"] != 180 or not attrs["enable_key_rotation"]
                    or json.loads(attrs["policy"]) != policy or attrs["tags"] != {"Environment": "fixture"}):
                raise RuntimeError("KMS metadata or policy lost during refresh")
        elif kind == "aws_kms_alias" and attrs["target_key_id"] != owned:
            raise RuntimeError("alias no longer points at the customer key")
        return attrs["id"]

    result = json_case(key, "kms", "TrentService", respond,
                       expected={"aws_kms_key": [owned], "aws_kms_alias": [alias]},
                       discovery=["ListKeys", "ListGrants"],
                       reads=["DescribeKey", "ListAliases", "GetKeyPolicy", "GetKeyRotationStatus", "ListResourceTags"])
    result["identity"] = identity
    return result
