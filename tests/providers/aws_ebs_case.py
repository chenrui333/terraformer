# SPDX-License-Identifier: Apache-2.0
"""Data volumes, attachments and snapshots, without the root volume of an instance."""

from zlib import crc32

from aws_api import ACCOUNT, REGION, query_case
from aws_xml import items, xml


def case(key):
    data, archive, root, other = (f"vol-0123456789abcdef{digit}" for digit in range(4))
    completed, pending = (f"snap-0123456789abcdef{digit}" for digit in range(2))
    node = "i-0123456789abcdef0"
    attachment = f"vai-{crc32(f'/dev/sdf-{node}-{data}-'.encode())}"
    kms = f"arn:aws:kms:{REGION}:{ACCOUNT}:key/c780d554-9980-4c7a-8ebd-39b3765d2baf"
    tags = items("item", {"key": "Environment", "value": "fixture"})

    def volume(identity, device=None, **fields):
        attached = [] if device is None else items("item", {
            "volumeId": identity, "instanceId": node, "device": device, "status": "attached", "deleteOnTermination": device == "/dev/xvda"})
        return {"volumeId": identity, "ownerId": ACCOUNT, "size": 100, "availabilityZone": f"{REGION}a", "createTime": "2024-01-02T03:04:05.000Z",
                "status": "in-use" if device else "available", "encrypted": False, "multiAttachEnabled": False,
                "attachmentSet": attached, "tagSet": tags, **fields}

    volumes = {
        data: volume(data, "/dev/sdf", volumeType="gp3", iops=4000, throughput=250, encrypted=True, kmsKeyId=kms, snapshotId=completed),
        archive: volume(archive, volumeType="st1", size=500),
    }

    def snapshot(identity, status):
        return {"snapshotId": identity, "ownerId": ACCOUNT, "volumeId": data, "volumeSize": 100, "status": status, "progress": "100%",
                "startTime": "2024-01-02T03:04:05.000Z", "encrypted": True, "kmsKeyId": kms, "storageTier": "standard",
                "description": "Before the upgrade", "tagSet": tags}

    def respond(action, params):
        fixture = {"Filter.1.Name": "tag:Environment", "Filter.1.Value.1": "fixture"}
        if action == "DescribeVolumes":
            # An attachment can be on any volume, so the list is not limited by the tag.
            if not params:
                return xml(volumeSet=items("item", volume(root, "/dev/xvda", volumeType="gp3"), volumes[data]), nextToken="volumes-2")
            if params == {"NextToken": "volumes-2"}:
                return xml(volumeSet=items("item", volumes[archive], volume(other, volumeType="gp3", tagSet=[])))
            attached = {"attachment.device", "/dev/sdf", "attachment.instance-id", node, data}
            if params.get("VolumeId.1") in volumes and (len(params) == 1 or set(params.values()) == attached):
                return xml(volumeSet=items("item", volumes[params["VolumeId.1"]]))
        if action == "DescribeInstances" and params == {"InstanceId.1": node}:
            instances = items("item", {"instanceId": node, "rootDeviceName": "/dev/xvda"})
            return xml(reservationSet=items("item", {"ownerId": ACCOUNT, "instancesSet": instances}))
        if action == "DescribeSnapshots":
            if params == {**fixture, "Owner.1": "self"}:
                return xml(snapshotSet=items("item", snapshot(pending, "pending"), snapshot(completed, "completed")))
            if params == {"SnapshotId.1": completed}:
                return xml(snapshotSet=items("item", snapshot(completed, "completed")))
        return None

    def identity(kind, attrs):
        if kind == "aws_volume_attachment":
            if (attrs["device_name"], attrs["instance_id"], attrs["volume_id"]) != ("/dev/sdf", node, data):
                raise RuntimeError("attachment lost its device, instance or volume")
            return attrs["id"]
        if attrs["tags"] != {"Environment": "fixture"}:
            raise RuntimeError(f"{kind} lost its tags")
        if attrs["id"] == data and (attrs["type"], attrs["iops"], attrs["throughput"], attrs["kms_key_id"], attrs["snapshot_id"]) != (
                "gp3", 4000, 250, kms, completed):
            raise RuntimeError("volume lost its performance, key or snapshot")
        if attrs["id"] == completed and attrs["volume_id"] != data:
            raise RuntimeError("snapshot lost its volume")
        return attrs["id"]

    result = query_case(
        key, "ebs", "ec2", respond,
        # Typed filters leave out the settings of the account.
        flags=[*(f"--filter=Type={kind};Name=tags.Environment;Value=fixture" for kind in ("ebs_volume", "ebs_snapshot")),
               "--filter=Type=volume_attachment;Name=device_name;Value=/dev/sdf"],
        expected={"aws_ebs_volume": [data, archive], "aws_volume_attachment": [attachment], "aws_ebs_snapshot": [completed]},
        discovery=["DescribeVolumes", "DescribeInstances", "DescribeSnapshots"], reads=["DescribeVolumes", "DescribeSnapshots"])
    result["identity"] = identity
    return result
