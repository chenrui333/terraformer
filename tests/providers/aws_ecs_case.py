# SPDX-License-Identifier: Apache-2.0

import json

import aws_case
from aws_api import ACCOUNT, REGION


TARGET = "AmazonEC2ContainerServiceV20141113."


def case(key):
    base = aws_case.case(key)
    env = base["env"]
    del env["SQS_PREFIX"]
    sts = f"sts.{REGION}.amazonaws.com"
    ecs = f"ecs.{REGION}.amazonaws.com"
    arn = f"arn:aws:ecs:{REGION}:{ACCOUNT}"
    name = "fixture-platform"
    cluster = f"{arn}:cluster/{name}"
    daemon = f"{arn}:daemon/{name}/telemetry"
    revision = f"{arn}:daemon-revision/{name}/telemetry/1"
    definition = f"{arn}:daemon-task-definition/telemetry:2"
    capacity = f"{arn}:capacity-provider/{name}/workers"
    service = f"{arn}:service/{name}/web"
    task = f"{arn}:task-definition/web:12"
    tags = [{"key": "Environment", "value": "fixture"}]

    def respond(action, request):
        if action == "ListClusters" and not request:
            return {"clusterArns": [cluster]}
        if action == "DescribeClusters" and request.get("clusters") in ([cluster], [name]):
            return {"clusters": [{
                "clusterArn": cluster, "clusterName": name, "status": "ACTIVE", "tags": tags,
                "settings": [{"name": "containerInsights", "value": "enabled"}],
                "capacityProviders": ["FARGATE", "workers"],
                "defaultCapacityProviderStrategy": [{"capacityProvider": "FARGATE", "base": 0, "weight": 1}],
            }]}
        if action == "DescribeCapacityProviders" and request in ({}, {"cluster": name}):
            return {"capacityProviders": [{"name": "FARGATE", "status": "ACTIVE"}]}
        if action == "ListServices" and request == {"cluster": cluster}:
            return {"serviceArns": [f"{arn}:service/{name}/gone", service]}
        if action == "DescribeServices" and request.get("cluster") in (cluster, name):
            if request.get("services") == ["gone"]:
                return {"failures": [{"arn": f"{arn}:service/{name}/gone", "reason": "MISSING"}]}
            if request.get("services") in (["web"], [service]):
                return {"services": [{
                    "clusterArn": cluster, "serviceArn": service, "serviceName": "web", "status": "ACTIVE",
                    "desiredCount": 2, "taskDefinition": task, "launchType": "EC2", "schedulingStrategy": "REPLICA",
                    "deploymentController": {"type": "ECS"}, "propagateTags": "SERVICE", "tags": tags,
                    "deploymentConfiguration": {"maximumPercent": 200, "minimumHealthyPercent": 100, "strategy": "ROLLING"},
                    "enableECSManagedTags": True, "enableExecuteCommand": False, "availabilityZoneRebalancing": "ENABLED",
                }]}
        if action == "ListDaemons" and request == {"clusterArn": cluster}:
            return {"daemonSummariesList": [{"daemonArn": daemon + "-old", "status": "DELETE_IN_PROGRESS"}],
                    "nextToken": "daemons-2"}
        if action == "ListDaemons" and request == {"clusterArn": cluster, "nextToken": "daemons-2"}:
            return {"daemonSummariesList": [{"daemonArn": daemon, "status": "ACTIVE"}]}
        if action == "DescribeDaemon" and request == {"daemonArn": daemon}:
            return {"daemon": {
                "daemonArn": daemon, "clusterArn": cluster, "status": "ACTIVE",
                "deploymentArn": f"{arn}:daemon-deployment/{name}/telemetry/1",
                "currentRevisions": [{"arn": revision, "capacityProviders": [{"arn": capacity, "runningCount": 2}]}],
            }}
        if action == "DescribeDaemonRevisions" and request == {"daemonRevisionArns": [revision]}:
            return {"daemonRevisions": [{
                "daemonRevisionArn": revision, "clusterArn": cluster, "daemonArn": daemon,
                "daemonTaskDefinitionArn": definition, "enableECSManagedTags": True,
                "enableExecuteCommand": False, "propagateTags": "DAEMON",
            }]}
        if action == "ListTagsForResource" and request == {"resourceArn": daemon}:
            return {"tags": tags}
        if action == "ListTaskDefinitions" and request == {"status": "ACTIVE"}:
            return {"taskDefinitionArns": [f"{arn}:task-definition/web:9"], "nextToken": "tasks-2"}
        if action == "ListTaskDefinitions" and request == {"status": "ACTIVE", "nextToken": "tasks-2"}:
            return {"taskDefinitionArns": [task]}
        if action == "DescribeTaskDefinition" and request.get("taskDefinition") == task:
            return {"taskDefinition": {
                "family": "web", "revision": 12, "taskDefinitionArn": task, "status": "ACTIVE",
                "networkMode": "bridge", "requiresCompatibilities": ["EC2"], "cpu": "256", "memory": "512",
                "containerDefinitions": [{"name": "web", "image": "example.test/web:1", "essential": True}],
            }, "tags": tags}
        return None

    def route(method, host, path, query, headers, body):
        if host == sts:
            return base["route"](method, host, path, query, headers, body)
        if host != ecs or method != "POST" or path != "/" or query:
            return None
        auth = headers.get("Authorization", "")
        if not auth.startswith(f"AWS4-HMAC-SHA256 Credential={env['AWS_ACCESS_KEY_ID']}/") or f"/{REGION}/ecs/aws4_request" not in auth:
            return None
        target = headers.get("X-Amz-Target", "")
        if not target.startswith(TARGET):
            return None
        data = respond(target[len(TARGET):], json.loads(body))
        if data is not None:
            return 200, data, {"Content-Type": "application/x-amz-json-1.1"}
        return None

    def identity(resource_type, attrs):
        if resource_type != "aws_ecs_daemon":
            return attrs["id"]
        if (attrs["daemon_task_definition_arn"] != definition or attrs["capacity_provider_arns"] != [capacity]
                or attrs["name"] != "telemetry" or attrs["enable_ecs_managed_tags"] is not True
                or attrs["enable_execute_command"] is not False or attrs["propagate_tags"] != "DAEMON"):
            raise RuntimeError("daemon revision settings did not survive refresh")
        return attrs["arn"]

    return {
        "args": [key, "--resources=ecs", f"--regions={REGION}", "--profile="],
        "env": env, "sensitive": base["sensitive"], "hosts": [sts, ecs], "route": route, "identity": identity,
        "expected": {"aws_ecs_cluster": [cluster], "aws_ecs_cluster_capacity_providers": [name],
                     "aws_ecs_daemon": [daemon], "aws_ecs_service": [service], "aws_ecs_task_definition": ["web"]},
        "discovery": [TARGET + op for op in ("ListClusters", "ListServices", "ListDaemons", "ListTaskDefinitions")],
        "reads": [TARGET + op for op in ("DescribeClusters", "DescribeServices", "DescribeDaemon",
                                         "DescribeDaemonRevisions", "ListTagsForResource", "DescribeTaskDefinition")],
    }
