# SPDX-License-Identifier: Apache-2.0
"""Launch configurations with disks, start-up data and a name that Terraform generated."""

from base64 import b64encode

from aws_api import ACCOUNT, REGION, query_case
from aws_xml import items, xml


def case(key):
    workers, plain = "fixture-20240102030405000000000001", "fixture-plain"
    image = "ami-0123456789abcdef0"
    script = b64encode(b"#!/bin/sh\necho ${HOSTNAME} ready\n").decode()

    def row(name, **fields):
        return {"LaunchConfigurationName": name, "ImageId": image, "InstanceType": "m5.large", "CreatedTime": "2024-01-02T03:04:05Z",
                "LaunchConfigurationARN": (f"arn:aws:autoscaling:{REGION}:{ACCOUNT}:launchConfiguration:"
                                           f"11111111-2222-3333-4444-555555555555:launchConfigurationName/{name}"),
                "KeyName": "", "UserData": "", "KernelId": "", "RamdiskId": "", "EbsOptimized": False, "InstanceMonitoring": {"Enabled": True},
                "BlockDeviceMappings": [], "SecurityGroups": items("member", "sg-0123456789abcdef0"), **fields}

    rows = {
        workers: row(
            workers, UserData=script, KeyName="fixture", EbsOptimized=True, AssociatePublicIpAddress=False, IamInstanceProfile="fixture-workers",
            PlacementTenancy="default", MetadataOptions={"HttpTokens": "required", "HttpEndpoint": "enabled", "HttpPutResponseHopLimit": 2},
            BlockDeviceMappings=items(
                "member",
                {"DeviceName": "/dev/xvda", "Ebs": {"VolumeSize": 30, "VolumeType": "gp3", "Iops": 3000, "Throughput": 125, "DeleteOnTermination": True, "Encrypted": True}},
                {"DeviceName": "/dev/sdf", "Ebs": {"VolumeSize": 100, "VolumeType": "gp2", "DeleteOnTermination": False, "SnapshotId": "snap-0123456789abcdef0"}},
                {"DeviceName": "/dev/sdb", "VirtualName": "ephemeral0"}, {"DeviceName": "/dev/sdc", "NoDevice": True})),
        plain: row(plain, SpotPrice="0.05"),
    }

    def respond(action, params):
        if action == "DescribeLaunchConfigurations":
            if params in ({}, {"NextToken": "page-2"}):
                return xml(LaunchConfigurations=items("member", rows[plain if params else workers]), NextToken=None if params else "page-2")
            name = params.get("LaunchConfigurationNames.member.1")
            if len(params) == 1 and name in rows:
                return xml(LaunchConfigurations=items("member", rows[name]))
        if action == "DescribeAutoScalingGroups":
            return "<AutoScalingGroups/>"
        return None

    def images(action, params):
        if action == "DescribeImages" and params.get("ImageId.1") == image:
            return xml(imagesSet=items("item", {
                "imageId": image, "imageState": "available", "rootDeviceType": "ebs", "rootDeviceName": "/dev/xvda",
                "blockDeviceMapping": items("item", {"deviceName": "/dev/xvda", "ebs": {"snapshotId": "snap-0123456789abcdef1", "volumeSize": 8}})}))
        return None

    def identity(kind, attrs):
        if attrs["id"] == workers:
            disks = sorted((disk["device_name"], disk["no_device"]) for disk in attrs["ebs_block_device"])
            if (attrs["user_data_base64"], attrs["root_block_device"][0]["volume_size"], attrs["metadata_options"][0]["http_tokens"], disks) != (
                    script, 30, "required", [("/dev/sdc", True), ("/dev/sdf", False)]):
                raise RuntimeError("launch configuration lost its disks, start-up data or metadata protection")
        elif attrs["spot_price"] != "0.05":
            raise RuntimeError("launch configuration lost its price")
        return attrs["id"]

    result = query_case(
        key, "auto_scaling", "autoscaling", respond,
        flags=[f"--filter=Type=launch_configuration;Name=name;Value={workers}:{plain}"],
        expected={"aws_launch_configuration": [workers, plain]}, discovery=["DescribeLaunchConfigurations"],
        reads=["DescribeLaunchConfigurations", "DescribeImages"])
    network = query_case(key, "", "ec2", images, expected={}, discovery=[], reads=[])
    route = result["route"]
    result["hosts"].append(f"ec2.{REGION}.amazonaws.com")
    result["route"] = lambda method, host, *rest: (network["route"] if host.startswith("ec2.") else route)(method, host, *rest)
    result["identity"] = identity
    return result
