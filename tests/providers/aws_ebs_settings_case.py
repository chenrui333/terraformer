# SPDX-License-Identifier: Apache-2.0
"""Encryption by default and a fast snapshot restore, without other volumes."""

from aws_api import ACCOUNT, REGION, query_case
from aws_xml import items, xml


def case(key):
    zone, snapshot = f"{REGION}a", "snap-0123456789abcdef0"
    enabled = {"snapshotId": snapshot, "availabilityZone": zone, "state": "enabled", "ownerId": ACCOUNT}
    disabled = {**enabled, "availabilityZone": f"{REGION}b", "state": "disabled"}

    def respond(action, params):
        if action == "GetEbsEncryptionByDefault" and not params:
            return "<ebsEncryptionByDefault>true</ebsEncryptionByDefault>"
        if action == "DescribeFastSnapshotRestores":
            if not params:
                return xml(fastSnapshotRestoreSet=items("item", disabled), nextToken="restores-2")
            if params == {"NextToken": "restores-2"} or {snapshot, zone} <= set(params.values()):
                return xml(fastSnapshotRestoreSet=items("item", enabled))
        return None

    def identity(kind, attrs):
        if kind == "aws_ebs_encryption_by_default" and attrs["enabled"] is not True:
            raise RuntimeError("lost encryption by default")
        if kind == "aws_ebs_fast_snapshot_restore" and (attrs["snapshot_id"], attrs["availability_zone"]) != (snapshot, zone):
            raise RuntimeError("fast restore lost its snapshot or zone")
        return attrs["id"]

    result = query_case(
        key, "ebs", "ec2", respond,
        flags=["--filter=Type=ebs_encryption_by_default;Name=enabled;Value=true",
               f"--filter=Type=ebs_fast_snapshot_restore;Name=snapshot_id;Value={snapshot}"],
        expected={"aws_ebs_encryption_by_default": ["default"], "aws_ebs_fast_snapshot_restore": [f"{zone},{snapshot}"]},
        discovery=["GetEbsEncryptionByDefault", "DescribeFastSnapshotRestores"],
        reads=["GetEbsEncryptionByDefault", "DescribeFastSnapshotRestores"])
    result["identity"] = identity
    return result
