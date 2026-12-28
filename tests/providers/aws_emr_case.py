# SPDX-License-Identifier: Apache-2.0
"""A long-running cluster with instance groups, which gets another step after the import."""

from aws_api import ACCOUNT, REGION, unchanged_after
from aws_json import json_case


def case(key):
    cluster, ended = "j-FIXTURE000001", "j-FIXTURE000002"
    subnet, group = "subnet-0123456789abcdef0", "sg-0123456789abcdef0"
    details = {
        "Id": cluster, "Name": "fixture-spark", "ClusterArn": f"arn:aws:elasticmapreduce:{REGION}:{ACCOUNT}:cluster/{cluster}",
        "Status": {"State": "WAITING", "StateChangeReason": {}, "Timeline": {"CreationDateTime": 1704164645}},
        "Ec2InstanceAttributes": {"Ec2SubnetId": subnet, "RequestedEc2SubnetIds": [subnet], "IamInstanceProfile": "fixture-emr-nodes",
                                  "EmrManagedMasterSecurityGroup": group, "EmrManagedSlaveSecurityGroup": group},
        "InstanceCollectionType": "INSTANCE_GROUP", "ReleaseLabel": "emr-7.5.0", "ServiceRole": "fixture-emr", "AutoTerminate": False,
        "TerminationProtected": True, "UnhealthyNodeReplacement": True, "VisibleToAllUsers": True, "StepConcurrencyLevel": 1,
        "ScaleDownBehavior": "TERMINATE_AT_TASK_COMPLETION", "EbsRootVolumeSize": 20, "Applications": [{"Name": "Spark", "Version": "3.5.2"}],
        "Tags": [{"Key": "Environment", "Value": "fixture"}], "Configurations": [], "LogUri": "s3n://fixture-logs/emr/",
    }
    groups = [{"Id": f"ig-{role}", "Name": role.lower(), "Market": "ON_DEMAND", "InstanceGroupType": role, "InstanceType": "m7g.xlarge",
               "RequestedInstanceCount": count, "RunningInstanceCount": count, "Status": {"State": "RUNNING"}, "Configurations": [],
               "EbsBlockDevices": [], "EbsOptimized": True} for role, count in (("MASTER", 1), ("CORE", 2))]

    def step(name):
        return {"Id": f"s-{name}", "Name": name, "ActionOnFailure": "CONTINUE", "Status": {"State": "COMPLETED"},
                "Config": {"Jar": "command-runner.jar", "Args": ["spark-submit", name], "Properties": {}}}

    # EMR lists the newest step first.
    steps = {"Steps": [step("load")]}

    def respond(operation, request):
        if operation == "ListClusters":
            row = {name: details[name] for name in ("Id", "Name", "Status", "ClusterArn")}
            return {"Clusters": [row, {**row, "Id": ended, "Status": {"State": "TERMINATED"}}]}
        if operation == "ListSecurityConfigurations":
            return {"SecurityConfigurations": []}
        if request.get("ClusterId") != cluster:
            return None
        if operation == "ListInstanceFleets":
            return 400, {"__type": "InvalidRequestException", "message": "Instance fleets and instance groups are mutually exclusive."}
        return {
            "DescribeCluster": {"Cluster": details}, "ListInstanceGroups": {"InstanceGroups": groups}, "ListSteps": steps,
            "ListBootstrapActions": {"BootstrapActions": []}, "GetAutoTerminationPolicy": {},
        }.get(operation)

    def identity(kind, attrs):
        if (attrs["release_label"], attrs["service_role"], attrs["core_instance_group"][0]["instance_count"]) != ("emr-7.5.0", "fixture-emr", 2):
            raise RuntimeError("cluster lost its release, role or core nodes")
        return attrs["id"]

    def check_hcl(files):
        text = "\n".join(files.values())
        if "command-runner.jar" in text:
            raise RuntimeError("a later step would replace the cluster")

    result = json_case(
        key, "elasticmapreduce", "ElasticMapReduce", respond, resource="emr",
        expected={"aws_emr_cluster": [cluster]}, discovery=["ListClusters", "ListSecurityConfigurations"],
        reads=["DescribeCluster", "ListInstanceGroups", "ListSteps", "ListBootstrapActions"])
    result.update(identity=identity, check_hcl=check_hcl, check_changes=unchanged_after({
        "a new step runs": (steps, {"Steps": [step("report"), step("load")]}),
    }), outcome={("deleted", "aws_emr_cluster"): 1})
    return result
