# SPDX-License-Identifier: Apache-2.0
"""Auto Scaling group and cluster-scoped managed instance capacity providers."""
import re

from aws_api import ACCOUNT, REGION, adoptable
from aws_json import json_case


def case(key):
    arn = f"arn:aws:ecs:{REGION}:{ACCOUNT}"
    cluster = "fixture-platform"
    cluster_arn = f"{arn}:cluster/{cluster}"
    group = f"arn:aws:autoscaling:{REGION}:{ACCOUNT}:autoScalingGroup:11111111-2222-3333-4444-555555555555:autoScalingGroupName/workers"
    role = f"arn:aws:iam::{ACCOUNT}:role/ecs-infrastructure"
    profile = f"arn:aws:iam::{ACCOUNT}:instance-profile/ecs-instance"
    subnets = ["subnet-0123456789abcdef0", "subnet-0123456789abcdef1"]

    def provider(name, **fields):
        return {"capacityProviderArn": f"{arn}:capacity-provider/{name}", "name": name, "status": "ACTIVE", **fields}

    scaled = provider(
        "workers", updateStatus="UPDATE_COMPLETE",
        autoScalingGroupProvider={
            "autoScalingGroupArn": group, "managedDraining": "ENABLED", "managedTerminationProtection": "ENABLED",
            "managedScaling": {"status": "ENABLED", "targetCapacity": 90, "minimumScalingStepSize": 1,
                               "maximumScalingStepSize": 10, "instanceWarmupPeriod": 120}})
    managed = provider(
        "managed", updateStatus="CREATE_COMPLETE", cluster=cluster,
        managedInstancesProvider={
            "infrastructureRoleArn": role, "propagateTags": "CAPACITY_PROVIDER",
            "infrastructureOptimization": {"scaleInAfter": 300},
            "instanceLaunchTemplate": {
                "ec2InstanceProfileArn": profile, "capacityOptionType": "ON_DEMAND", "monitoring": "BASIC",
                "networkConfiguration": {"subnets": subnets, "securityGroups": ["sg-0123456789abcdef0"]},
                "storageConfiguration": {"storageSizeGiB": 80},
                # Memory has no upper limit.
                "instanceRequirements": {"vCpuCount": {"min": 2, "max": 8}, "memoryMiB": {"min": 4096},
                                         "cpuManufacturers": ["amazon-web-services"]}}})
    retired = {**scaled, **provider("retired", status="INACTIVE")}
    owned = {row["capacityProviderArn"]: row for row in (scaled, managed)}

    def respond(action, request):
        if action == "ListClusters" and not request:
            return {"clusterArns": [cluster_arn]}
        if action != "DescribeCapacityProviders":
            return None
        if not request:
            return {"capacityProviders": [provider("FARGATE"), retired], "nextToken": "more"}
        if request == {"nextToken": "more"}:
            return {"capacityProviders": [scaled]}
        # Only a cluster-scoped request lists managed instance providers.
        if request == {"cluster": cluster}:
            return {"capacityProviders": [scaled, managed]}
        for identifier, row in owned.items():
            if request == {"capacityProviders": [identifier], "include": ["TAGS"]}:
                return {"capacityProviders": [{**row, "tags": [{"key": "Environment", "value": "fixture"}]}]}
        return None

    def identity(kind, attrs):
        if attrs["tags"] != {"Environment": "fixture"} or attrs["arn"] != attrs["id"]:
            raise RuntimeError("capacity provider lost its tags or ARN")
        if attrs["name"] == "workers":
            source = attrs["auto_scaling_group_provider"][0]
            scaling = source["managed_scaling"][0]
            if (source["auto_scaling_group_arn"] != group or source["managed_termination_protection"] != "ENABLED"
                    or source["managed_draining"] != "ENABLED" or attrs["cluster"] or attrs["managed_instances_provider"]
                    or (scaling["target_capacity"], scaling["maximum_scaling_step_size"], scaling["instance_warmup_period"]) != (90, 10, 120)):
                raise RuntimeError("capacity provider lost its scaling group or managed scaling")
        else:
            source = attrs["managed_instances_provider"][0]
            template = source["instance_launch_template"][0]
            limits = template["instance_requirements"][0]
            if (attrs["cluster"] != cluster or attrs["auto_scaling_group_provider"] or source["infrastructure_role_arn"] != role
                    or template["ec2_instance_profile_arn"] != profile or template["storage_configuration"][0]["storage_size_gib"] != 80
                    or sorted(template["network_configuration"][0]["subnets"]) != subnets
                    or limits["vcpu_count"][0] != {"min": 2, "max": 8} or limits["memory_mib"][0]["min"] != 4096):
                raise RuntimeError("capacity provider lost its cluster, launch template or instance requirements")
        return attrs["id"]

    def check_hcl(files):
        text = "\n".join(files.values())
        if not re.search(r'max\s*=\s*"?8\b', text) or re.search(r'max\s*=\s*"?0\b', text):
            raise RuntimeError("an unlimited range became a zero limit")

    fixture = json_case(
        key, "ecs", "AmazonEC2ContainerServiceV20141113", respond,
        flags=["--filter=Type=ecs_capacity_provider;Name=tags.Environment;Value=fixture"],
        expected={"aws_ecs_capacity_provider": sorted(owned)},
        discovery=["ListClusters", "DescribeCapacityProviders"], reads=["DescribeCapacityProviders"])
    fixture["identity"] = identity
    fixture["check_hcl"] = check_hcl
    fixture["imports"] = {("aws_ecs_capacity_provider", identifier): identifier for identifier in owned}
    return adoptable(fixture, {"aws_ecs_capacity_provider": sorted(owned)}, inspect_tags=True)
