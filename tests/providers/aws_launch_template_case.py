# SPDX-License-Identifier: Apache-2.0
"""Launch templates with fixed and attribute-based instance types, and managed exclusions."""

from base64 import b64encode
import re

from aws_api import ACCOUNT, REGION, query_case
from aws_xml import items, xml


def case(key):
    workers, flexible, nodes, karpenter, unrestricted, excluded, bounded, zero_memory, zero_cpu = (
        f"lt-0123456789abcdef{digit}" for digit in range(9))
    kms = f"arn:aws:kms:{REGION}:{ACCOUNT}:key/11111111-2222-3333-4444-555555555555"
    group = "sg-0123456789abcdef0"
    script = b64encode(b"#!/bin/bash\necho ${HOSTNAME}\n").decode()
    tag = {"key": "Name", "value": "fixture"}
    admin = f"arn:aws:iam::{ACCOUNT}:role/fixture-admin"
    templates = {
        workers: {"launchTemplateName": "fixture-workers", "defaultVersionNumber": 1, "latestVersionNumber": 3},
        # The provider recognizes its own suffix and also reports a name prefix.
        flexible: {"launchTemplateName": "fixture-flexible-20240102030405060700000001",
                   "defaultVersionNumber": 1, "latestVersionNumber": 1},
        nodes: {"launchTemplateName": "eks-fixture", "defaultVersionNumber": 1, "latestVersionNumber": 1,
                "createdBy": f"arn:aws:sts::{ACCOUNT}:assumed-role/AWSServiceRoleForAmazonEKSNodegroup/EKS"},
        karpenter: {"launchTemplateName": "karpenter.k8s.aws/1", "defaultVersionNumber": 1, "latestVersionNumber": 1,
                    "tagSet": items("item", {"key": "karpenter.k8s.aws/ec2nodeclass", "value": "default"})},
    }
    variants = {
        unrestricted: ("unrestricted", {"acceleratorCount": {"min": 0}}),
        excluded: ("excluded", {"acceleratorCount": {"max": 0}}),
        bounded: ("bounded", {"acceleratorCount": {"min": 1, "max": 4}}),
        zero_memory: ("zero-memory", {"memoryMiB": {"min": 0}}),
        zero_cpu: ("zero-cpu", {"vCpuCount": {"min": 0, "max": 4}}),
    }
    for name, (label, _) in variants.items():
        templates[name] = {"launchTemplateName": f"fixture-{label}", "defaultVersionNumber": 1, "latestVersionNumber": 2}
    for name, row in templates.items():
        templates[name] = {"launchTemplateId": name, "createdBy": admin, "createTime": "2025-01-01T00:00:00Z",
                           "tagSet": items("item", tag), **row}
    # AWS omits unset numbers. SDKv2 reports those inside blocks as zero, which
    # the provider's own validation then rejects.
    data = {
        workers: {
            "imageId": "ami-0123456789abcdef0", "instanceType": "t4g.medium", "keyName": "fixture", "userData": script,
            "ebsOptimized": True, "disableApiStop": False, "disableApiTermination": True,
            "iamInstanceProfile": {"arn": f"arn:aws:iam::{ACCOUNT}:instance-profile/fixture"},
            "blockDeviceMappingSet": items("item", {"deviceName": "/dev/xvda", "ebs": {
                "deleteOnTermination": True, "encrypted": True, "kmsKeyId": kms, "volumeSize": 40, "volumeType": "gp2"}},
                {"deviceName": "/dev/xvdb", "ebs": {"deleteOnTermination": False, "iops": 4000, "throughput": 250,
                                                    "volumeSize": 100, "volumeType": "gp3"}}),
            "creditSpecification": {"cpuCredits": "unlimited"},
            "metadataOptions": {"state": "pending", "httpTokens": "required"},
            "monitoring": {"enabled": True}, "placement": {"tenancy": "default"},
            "networkInterfaceSet": items("item", {
                "deviceIndex": 0, "associatePublicIpAddress": False, "deleteOnTermination": True,
                "connectionTrackingSpecification": {"tcpEstablishedTimeout": 600},
                "groupSet": items("groupId", group), "subnetId": "subnet-0123456789abcdef0"}),
            "tagSpecificationSet": items("item", {"resourceType": "instance", "tagSet": items("item", tag)}),
        },
        flexible: {
            "imageId": "ami-0123456789abcdef1", "securityGroupIdSet": items("item", group),
            "instanceMarketOptions": {"marketType": "spot", "spotOptions": {"spotInstanceType": "one-time"}},
            "instanceRequirements": {
                "vCpuCount": {"min": 2}, "memoryMiB": {"min": 4096, "max": 16384}, "memoryGiBPerVCpu": {"min": 1.5},
                # Explicit zeros: no minimum, an empty range, and no accelerators.
                "networkInterfaceCount": {"min": 0, "max": 4}, "totalLocalStorageGB": {"min": 0, "max": 500},
                "baselineEbsBandwidthMbps": {"min": 0}, "acceleratorCount": {"min": 0, "max": 0}, "burstablePerformance": "excluded",
                "excludedInstanceTypeSet": items("item", "m5.*"), "spotMaxPricePercentageOverLowestPrice": 50},
        },
    }

    for name, (_, bounds) in variants.items():
        data[name] = {"imageId": data[flexible]["imageId"],
                      "instanceRequirements": {"vCpuCount": {"min": 2}, "memoryMiB": {"min": 4096}, **bounds}}

    def respond(action, params):
        if action == "DescribeLaunchTemplates":
            if params == {"LaunchTemplateId.1": params.get("LaunchTemplateId.1")} and params["LaunchTemplateId.1"] in data:
                return xml(launchTemplates=items("item", templates[params["LaunchTemplateId.1"]]))
            if params.pop("IncludeManagedResources", None) != "false":
                return None
            # The first page contains only templates owned by a controller.
            if not params:
                return xml(launchTemplates=items("item", templates[nodes], templates[karpenter]), nextToken="templates-2")
            if params == {"NextToken": "templates-2"}:
                return xml(launchTemplates=items("item", *(templates[name] for name in data)))
        if action == "DescribeLaunchTemplateVersions":
            row = templates.get(params.get("LaunchTemplateId"))
            if row and params == {"LaunchTemplateId": row["launchTemplateId"],
                                  "LaunchTemplateVersion.1": str(row["latestVersionNumber"])}:
                return xml(launchTemplateVersionSet=items("item", {
                    "launchTemplateId": row["launchTemplateId"], "launchTemplateName": row["launchTemplateName"],
                    "versionNumber": row["latestVersionNumber"], "versionDescription": "fixture version",
                    "defaultVersion": row["latestVersionNumber"] == row["defaultVersionNumber"], "createdBy": admin,
                    "createTime": "2025-01-01T00:00:00Z", "launchTemplateData": data[row["launchTemplateId"]]}))
        if action == "DescribeInstanceTypes" and params == {"InstanceType.1": "t4g.medium"}:
            return xml(instanceTypeSet=items("item", {"instanceType": "t4g.medium", "burstablePerformanceSupported": True}))
        return None

    def identity(kind, attrs):
        name = attrs["id"]
        row = templates[name]
        if (attrs["name"], attrs["default_version"], attrs["latest_version"], attrs["image_id"]) != (
                row["launchTemplateName"], row["defaultVersionNumber"], row["latestVersionNumber"], data[name]["imageId"]):
            raise RuntimeError("wrong template identity or version")
        if attrs["tags"] != {"Name": "fixture"}:
            raise RuntimeError("lost template tags")
        if name == workers:
            disks = [(block["device_name"], block["ebs"][0]["volume_size"], block["ebs"][0]["volume_type"])
                     for block in attrs["block_device_mappings"]]
            if disks != [("/dev/xvda", 40, "gp2"), ("/dev/xvdb", 100, "gp3")] or attrs["user_data"] != script:
                raise RuntimeError("wrong template disks or user data")
            if attrs["network_interfaces"][0]["security_groups"] != [group]:
                raise RuntimeError("wrong template network interface")
        elif name == flexible:
            needs = attrs["instance_requirements"][0]
            if (needs["vcpu_count"][0]["min"], needs["memory_mib"][0]["max"], needs["excluded_instance_types"]) != (
                    2, 16384, ["m5.*"]) or attrs["vpc_security_group_ids"] != [group]:
                raise RuntimeError("wrong template instance requirements")
        if name in (excluded, flexible, bounded):
            count = attrs["instance_requirements"][0]["accelerator_count"][0]
            expected = {"min": 1, "max": 4} if name == bounded else {"min": 0, "max": 0}
            if count != expected:
                raise RuntimeError(f"wrong accelerator bounds for {row['launchTemplateName']}: {count}")
        return name

    def check_hcl(files):
        text = "\n".join(files.values())
        # Block settings are optional and computed. The excluded accelerator
        # count is a real zero, unlike the ones that AWS never returned.
        if "name_prefix" in text or not all(value in text for value in (
                script, kms, "accelerator_count", "baseline_ebs_bandwidth_mbps", "http_tokens", "unlimited", "tcp_established_timeout")):
            raise RuntimeError("lost template settings or kept a conflicting name prefix")
        for name, limits in ((flexible, {"max": "0"}), (excluded, {"max": "0"}),
                             (bounded, {"min": "1", "max": "4"})):
            label = templates[name]["launchTemplateName"]
            block, = (part for part in text.split('resource "aws_launch_template"') if f'"{label}"' in part)
            values = re.findall(r"accelerator_count\s*\{([^}]*)\}", block)
            actual = dict(re.findall(r'(min|max)\s*=\s*"?(\d+)', "".join(values)))
            if actual != limits:
                raise RuntimeError(f"{label}: EC2 {data[name]['instanceRequirements']['acceleratorCount']} "
                                   f"generated accelerator_count {actual}, expected {limits}")

    # The provider cannot represent the unrestricted accelerator block or
    # required zero memory/vCPU minima. Refuse those, not the explicit exclusions.
    supported = [workers, flexible, excluded, bounded]
    result = query_case(
        key, "auto_scaling", "ec2", respond, flags=["--filter=Type=launch_template;Name=image_id;"
                                                    "Value=ami-0123456789abcdef0:ami-0123456789abcdef1"],
        expected={"aws_launch_template": supported},
        discovery=["DescribeLaunchTemplates"],
        reads=["DescribeLaunchTemplates", "DescribeLaunchTemplateVersions", "DescribeInstanceTypes"],
    )
    result.update(identity=identity, check_hcl=check_hcl, imports={
        ("aws_launch_template", name): name for name in supported})
    return result
