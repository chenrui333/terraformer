# SPDX-License-Identifier: Apache-2.0
"""Provisioned and serverless Kafka clusters, and the broker configuration one of them uses."""
from base64 import b64encode

from aws_api import ACCOUNT, REGION, api_case


def case(key):
    arn = f"arn:aws:kafka:{REGION}:{ACCOUNT}"
    provisioned = f"{arn}:cluster/fixture-events/11111111-2222-3333-4444-555555555555-7"
    serverless = f"{arn}:cluster/fixture-burst/22222222-2222-3333-4444-555555555555-s1"
    settings = f"{arn}:configuration/fixture-brokers/33333333-2222-3333-4444-555555555555-7"
    kms = f"arn:aws:kms:{REGION}:{ACCOUNT}:key/11111111-2222-4333-8444-555555555555"
    subnets = ["subnet-0123456789abcdef0", "subnet-0123456789abcdef1"]
    group = "sg-0123456789abcdef0"
    created = "2024-01-01T00:00:00.000Z"
    properties = "auto.create.topics.enable=false\nmin.insync.replicas=2\n"
    brokers = "broker.kafka.example.test"
    tags = {"Environment": "fixture"}
    disabled = {"enabled": False}
    cluster = {
        "clusterArn": provisioned, "clusterName": "fixture-events", "state": "ACTIVE", "creationTime": created,
        "currentVersion": "K3P5ROKL5A1OLE", "numberOfBrokerNodes": 2, "enhancedMonitoring": "PER_BROKER", "storageMode": "LOCAL",
        "brokerNodeGroupInfo": {
            "brokerAZDistribution": "DEFAULT", "clientSubnets": subnets, "instanceType": "kafka.m7g.large", "securityGroups": [group],
            "storageInfo": {"ebsStorageInfo": {"volumeSize": 200}},
            "connectivityInfo": {"networkType": "IPV4", "publicAccess": {"type": "DISABLED"}, "vpcConnectivity": {
                "clientAuthentication": {"sasl": {"iam": disabled, "scram": disabled}, "tls": disabled}}}},
        "clientAuthentication": {"sasl": {"iam": {"enabled": True}, "scram": disabled},
                                 "tls": {"enabled": False, "certificateAuthorityArnList": []}, "unauthenticated": disabled},
        "currentBrokerSoftwareInfo": {"kafkaVersion": "3.8.x", "configurationArn": settings, "configurationRevision": 3},
        "encryptionInfo": {"encryptionAtRest": {"dataVolumeKMSKeyId": kms},
                           "encryptionInTransit": {"clientBroker": "TLS", "inCluster": True}},
        "loggingInfo": {"brokerLogs": {"cloudWatchLogs": {"enabled": True, "logGroup": "/fixture/brokers"},
                                       "firehose": disabled, "s3": disabled}},
        "openMonitoring": {"prometheus": {"jmxExporter": {"enabledInBroker": False}, "nodeExporter": {"enabledInBroker": True}}},
        "tags": tags,
    }
    burst = {
        "clusterArn": serverless, "clusterName": "fixture-burst", "clusterType": "SERVERLESS", "state": "ACTIVE",
        "creationTime": created, "currentVersion": "K2EUQ1WTGCTBG2", "tags": tags,
        "serverless": {"vpcConfigs": [{"subnetIds": subnets, "securityGroupIds": [group]}],
                       "clientAuthentication": {"sasl": {"iam": {"enabled": True}}}},
    }
    revision = {"revision": 3, "creationTime": created, "description": "Durable topics"}
    configuration = {"arn": settings, "name": "fixture-brokers", "state": "ACTIVE", "creationTime": created,
                     "description": "Durable topics", "kafkaVersions": ["3.8.x"], "latestRevision": revision}
    clusters, configurations = "/v1/clusters", "/v1/configurations"
    policies = [f"{clusters}/{identifier}/policy" for identifier in (provisioned, serverless)]
    scram = f"{clusters}/{provisioned}/scram-secrets"
    responses = {
        clusters: {"clusterInfoList": [cluster]},
        "/replication/v1/replicators": {"replicators": []},
        "/v1/vpc-connections": {"vpcConnections": []},
        f"{clusters}/{provisioned}": {"clusterInfo": cluster},
        f"{clusters}/{provisioned}/bootstrap-brokers": {"bootstrapBrokerStringSaslIam": f"b-1.{brokers}:9098,b-2.{brokers}:9098"},
        f"/api/v2/clusters/{serverless}": {"clusterInfo": burst},
        f"{clusters}/{serverless}/bootstrap-brokers": {"bootstrapBrokerStringSaslIam": f"boot.{brokers}:9098"},
        f"{configurations}/{settings}": configuration,
        f"{configurations}/{settings}/revisions/3": {
            **revision, "arn": settings, "serverProperties": b64encode(properties.encode()).decode()},
    }

    def handle(method, host, path, query, body):
        if method != "GET" or body:
            return None
        if path == "/api/v2/clusters" and query == {"clusterTypeFilter": ["SERVERLESS"]}:
            return 200, {"clusterInfoList": [burst]}
        if path == configurations and query in ({}, {"nextToken": ["more"]}):
            return 200, {"configurations": [configuration]} if query else {"configurations": [], "nextToken": "more"}
        if query:
            return None
        if path in policies:
            return 404, {"message": "No cluster policy"}, {"X-Amzn-ErrorType": "NotFoundException"}
        if path == scram:
            # MSK rejects this for a cluster without SCRAM authentication.
            return 400, {"message": "SCRAM is not enabled"}, {"X-Amzn-ErrorType": "BadRequestException"}
        return (200, responses[path]) if path in responses else None

    def identity(kind, attrs):
        if kind == "aws_msk_configuration":
            if attrs["server_properties"] != properties or attrs["kafka_versions"] != ["3.8.x"] or attrs["latest_revision"] != 3:
                raise RuntimeError("broker configuration lost its properties, versions or revision")
            return attrs["id"]
        if attrs["tags"] != tags:
            raise RuntimeError("Kafka cluster lost its tags")
        if kind == "aws_msk_serverless_cluster":
            network = attrs["vpc_config"][0]
            if (sorted(network["subnet_ids"]) != subnets or network["security_group_ids"] != [group]
                    or attrs["client_authentication"][0]["sasl"][0]["iam"][0]["enabled"] is not True):
                raise RuntimeError("serverless cluster lost its network or authentication")
            return attrs["id"]
        nodes, encryption = attrs["broker_node_group_info"][0], attrs["encryption_info"][0]
        logs = attrs["logging_info"][0]["broker_logs"][0]["cloudwatch_logs"][0]
        if (attrs["configuration_info"] != [{"arn": settings, "revision": 3}] or attrs["kafka_version"] != "3.8.x"
                or attrs["number_of_broker_nodes"] != 2 or attrs["enhanced_monitoring"] != "PER_BROKER"
                or nodes["instance_type"] != "kafka.m7g.large" or sorted(nodes["client_subnets"]) != subnets
                or nodes["storage_info"][0]["ebs_storage_info"][0]["volume_size"] != 200
                or encryption["encryption_at_rest_kms_key_arn"] != kms or encryption["encryption_in_transit"][0]["client_broker"] != "TLS"
                or attrs["client_authentication"][0]["sasl"][0]["iam"] is not True or logs != {"enabled": True, "log_group": "/fixture/brokers"}
                or attrs["open_monitoring"][0]["prometheus"][0]["node_exporter"][0]["enabled_in_broker"] is not True):
            raise RuntimeError("provisioned cluster lost its brokers, configuration, encryption, authentication or monitoring")
        return attrs["id"]

    def check_hcl(files):
        text = "\n".join(files.values())
        if brokers in text or "min.insync.replicas=2" not in text:
            raise RuntimeError("configuration exposed broker endpoints or omitted broker properties")

    expected = {"aws_msk_cluster": [provisioned], "aws_msk_serverless_cluster": [serverless], "aws_msk_configuration": [settings]}
    fixture = api_case(
        key, "msk", "kafka", handle, expected=expected,
        discovery=[clusters, configurations, "/replication/v1/replicators", "/v1/vpc-connections", "/api/v2/clusters", *policies, scram],
        reads=[path for path in responses if path.startswith((f"{clusters}/", f"{configurations}/", "/api/v2/clusters/"))])
    fixture["identity"] = identity
    fixture["check_hcl"] = check_hcl
    fixture["imports"] = {(kind, identifier): identifier for kind, (identifier,) in expected.items()}
    return fixture
