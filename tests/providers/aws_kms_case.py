# SPDX-License-Identifier: Apache-2.0

import json

from aws_api import ACCOUNT, REGION, adoptable
from aws_json import json_case


def case(key):
    arn = f"arn:aws:kms:{REGION}:{ACCOUNT}:"
    owned = "c780d554-9980-4c7a-8ebd-39b3765d2baf"
    managed = "73c56a77-f341-467b-bc43-52ea10b3c495"
    pending = "1d33edef-e835-42b7-932e-0f393b914b79"
    detached = "5f0c0f1e-2d0b-4c67-9a3d-0a4a6c5f7b21"
    replica = "mrk-1234567890abcdef1234567890abcdef"
    replica_alias = "alias/platform/replica"
    alias = "alias/platform/fixture"
    detached_alias = "alias/platform/hsm"
    grant = {"KeyId": arn + "key/" + owned, "GrantId": "a" * 64, "Name": "fixture-worker",
             "GranteePrincipal": f"arn:aws:iam::{ACCOUNT}:role/fixture-worker", "CreationDate": 1700000000,
             "IssuingAccount": f"arn:aws:iam::{ACCOUNT}:root", "Operations": ["Decrypt", "GenerateDataKey"],
             "Constraints": {"EncryptionContextSubset": {"team": "platform"}}}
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
            ids = [owned, detached, replica] if request else [managed, pending]
            return {"Keys": [{"KeyId": k, "KeyArn": arn + "key/" + k} for k in ids],
                    **({"Truncated": False} if request else {"Truncated": True, "NextMarker": "keys2"})}
        if action == "ListAliases" and request in ({}, {"Marker": "aliases2"}):
            targets = {alias: owned, detached_alias: detached, replica_alias: replica} if request else {"alias/aws/s3": managed}
            return {"Aliases": [{"AliasName": name, "AliasArn": arn + name, "TargetKeyId": target}
                                for name, target in targets.items()],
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
        if action == "DescribeKey" and key_id == replica:
            # The replica itself belongs to the multi-region primary, not aws_kms_key.
            return {"KeyMetadata": {
                "KeyId": replica, "AWSAccountId": ACCOUNT, "Arn": arn + "key/" + replica, "KeyManager": "CUSTOMER",
                "KeyState": "Enabled", "Origin": "AWS_KMS", "MultiRegion": True,
                "MultiRegionConfiguration": {"MultiRegionKeyType": "REPLICA", "PrimaryKey": {
                    "Region": "us-east-1", "Arn": f"arn:aws:kms:us-east-1:{ACCOUNT}:key/{replica}"}}}}
        if action == "ListGrants" and key_id == replica:
            return {"Grants": [], "Truncated": False}
        if action == "DescribeKey" and key_id == detached:
            # A disconnected key store makes its keys unavailable, not gone.
            return {"KeyMetadata": {
                "KeyId": detached, "AWSAccountId": ACCOUNT, "Arn": arn + "key/" + detached, "KeyManager": "CUSTOMER",
                "CreationDate": 1700000000, "KeyState": "Unavailable", "Enabled": False, "Origin": "AWS_CLOUDHSM",
                "CustomKeyStoreId": "cks-fixture-store", "CloudHsmClusterId": "cluster-1a23b4cdefg",
                "MultiRegion": False, "Description": "Platform HSM key", "KeyUsage": "ENCRYPT_DECRYPT",
                "KeySpec": "SYMMETRIC_DEFAULT",
            }}
        if action == "ListGrants" and key_id in (owned, grant["KeyId"], detached):
            return {"Grants": [] if key_id == detached else [grant], "Truncated": False}
        if key_id not in (owned, detached):
            return None
        if action == "GetKeyPolicy" and request.get("PolicyName") == "default":
            return {"PolicyName": "default", "Policy": json.dumps(policy)}
        if action == "GetKeyRotationStatus" and key_id == owned:
            return {"KeyRotationEnabled": True, "RotationPeriodInDays": 180}
        if action == "ListResourceTags":
            return {"Tags": [{"TagKey": "Environment", "TagValue": "fixture"}], "Truncated": False}
        return None

    def identity(kind, attrs):
        if kind == "aws_kms_key" and attrs["id"] == detached:
            if (attrs["custom_key_store_id"] != "cks-fixture-store" or attrs["enable_key_rotation"] is not False
                    or json.loads(attrs["policy"]) != policy):
                raise RuntimeError("custom key store metadata lost during refresh")
        elif kind == "aws_kms_key":
            if (attrs["rotation_period_in_days"] != 180 or not attrs["enable_key_rotation"]
                    or json.loads(attrs["policy"]) != policy or attrs["tags"] != {"Environment": "fixture"}):
                raise RuntimeError("KMS metadata or policy lost during refresh")
        elif kind == "aws_kms_grant":
            if (attrs["key_id"] != grant["KeyId"] or attrs["grantee_principal"] != grant["GranteePrincipal"]
                    or sorted(attrs["operations"]) != grant["Operations"] or attrs["name"] != grant["Name"]
                    or attrs["constraints"][0]["encryption_context_subset"] != {"team": "platform"}):
                raise RuntimeError("grant lost its key, principal, operations or constraints")
        elif kind == "aws_kms_alias":
            if attrs["target_key_id"] != {alias: owned, detached_alias: detached, replica_alias: replica}[attrs["id"]]:
                raise RuntimeError("alias no longer points at the customer key")
        return attrs["id"]

    result = json_case(key, "kms", "TrentService", respond,
                       expected={"aws_kms_key": sorted([owned, detached]), "aws_kms_alias": [alias, detached_alias, replica_alias],
                                 "aws_kms_grant": [f"{grant['KeyId']}:{grant['GrantId']}"]},
                       discovery=["ListKeys", "ListGrants", "ListAliases", "DescribeKey"],
                       reads=["DescribeKey", "ListAliases", "GetKeyPolicy", "GetKeyRotationStatus", "ListResourceTags"])
    result["identity"] = identity
    result["imports"] = {("aws_kms_alias", alias): alias}
    return adoptable(result, {"aws_kms_alias": [alias, detached_alias]}, moves_only=["aws_kms_alias"])
