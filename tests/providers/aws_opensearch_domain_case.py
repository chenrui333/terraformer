# SPDX-License-Identifier: Apache-2.0
"""Domains whose access policy is owned by a separate policy resource."""

import json

from aws_api import ACCOUNT, REGION, api_case


def case(key):
    api = "/2021-01-01"
    base = f"{api}/opensearch"

    def domain(name, policy="", **extra):
        return {
            "DomainName": name, "DomainId": f"{ACCOUNT}/{name}", "ARN": f"arn:aws:es:{REGION}:{ACCOUNT}:domain/{name}",
            "Created": True, "Deleted": False, "Processing": False, "DomainProcessingStatus": "Active",
            "EngineVersion": "OpenSearch_2.19", "AccessPolicies": policy, "IPAddressType": "ipv4",
            "AdvancedOptions": {"override_main_response_version": "false", "rest.action.multi.allow_explicit_index": "true",
                                "indices.fielddata.cache.size": "20"},
            "ClusterConfig": {
                "InstanceType": "r7g.large.search", "InstanceCount": 2, "DedicatedMasterEnabled": False, "WarmEnabled": False,
                "ZoneAwarenessEnabled": True, "ZoneAwarenessConfig": {"AvailabilityZoneCount": 2},
                "MultiAZWithStandbyEnabled": False, "ColdStorageOptions": {"Enabled": False}},
            "CognitoOptions": {"Enabled": False},
            "DomainEndpointOptions": {"EnforceHTTPS": True, "TLSSecurityPolicy": "Policy-Min-TLS-1-2-PFS-2023-10",
                                      "CustomEndpointEnabled": False},
            "EBSOptions": {"EBSEnabled": True, "VolumeType": "gp3", "VolumeSize": 100, "Iops": 3000, "Throughput": 125},
            "EncryptionAtRestOptions": {"Enabled": True, "KmsKeyId": f"arn:aws:kms:{REGION}:{ACCOUNT}:key/11111111-2222-3333-4444-555555555555"},
            "NodeToNodeEncryptionOptions": {"Enabled": True}, "SnapshotOptions": {"AutomatedSnapshotStartHour": 0},
            "SoftwareUpdateOptions": {"AutoSoftwareUpdateEnabled": True},
            "OffPeakWindowOptions": {"Enabled": True, "OffPeakWindow": {"WindowStartTime": {"Hours": 2, "Minutes": 0}}},
            "LogPublishingOptions": {"ES_APPLICATION_LOGS": {
                "Enabled": True, "CloudWatchLogsLogGroupArn": f"arn:aws:logs:{REGION}:{ACCOUNT}:log-group:/fixture/{name}"}},
            **extra,
        }

    policy = json.dumps({"Version": "2012-10-17", "Statement": [{
        "Effect": "Allow", "Principal": {"AWS": f"arn:aws:iam::{ACCOUNT}:role/fixture-reader"}, "Action": "es:ESHttpGet",
        "Resource": f"arn:aws:es:{REGION}:{ACCOUNT}:domain/fixture-search/*",
        # HCL must not interpolate policy variables.
        "Condition": {"StringLike": {"aws:PrincipalTag/team": "${aws:username}"}}}]})
    domains = {
        "fixture-search": domain(
            "fixture-search", policy,
            AdvancedSecurityOptions={"Enabled": True, "InternalUserDatabaseEnabled": True, "AnonymousAuthEnabled": False},
            Endpoints={"vpc": "vpc-fixture-search.example.test"},
            VPCOptions={"VPCId": "vpc-0123456789abcdef0", "SubnetIds": ["subnet-0123456789abcdef0", "subnet-0123456789abcdef1"],
                        "SecurityGroupIds": ["sg-0123456789abcdef0"], "AvailabilityZones": [REGION + "a", REGION + "b"]}),
        "fixture-logs": domain("fixture-logs", Endpoint="search-fixture-logs.example.test"),
        "fixture-old": domain("fixture-old", policy, Deleted=True, DomainProcessingStatus="Deleting"),
    }

    def handle(method, host, path, query, body):
        if method == "GET" and not body:
            if path == f"{api}/domain" and query == {"engineType": ["OpenSearch"]}:
                return 200, {"DomainNames": [{"DomainName": name, "EngineType": "OpenSearch"} for name in domains]}
            if path.rstrip("/") == f"{api}/tags" and query.get("arn", [""])[0] in {d["ARN"] for d in domains.values()}:
                return 200, {"TagList": [{"Key": "Environment", "Value": "fixture"}]}
            if path == f"{base}/compatibleVersions" and query.get("domainName", [""])[0] in domains:
                return 200, {"CompatibleVersions": [{"SourceVersion": "OpenSearch_2.19", "TargetVersions": ["OpenSearch_3.1"]}]}
            if query:
                return None
            for name, status in domains.items():
                if path == f"{base}/domain/{name}":
                    return 200, {"DomainStatus": status}
                if path == f"{base}/domain/{name}/config":
                    return 200, {"DomainConfig": {"AutoTuneOptions": {"Options": {
                        "DesiredState": "ENABLED", "RollbackOnDisable": "NO_ROLLBACK", "UseOffPeakWindow": True}}}}
                if path == f"{api}/domain/{name}/packages":
                    return 200, {"DomainPackageDetailsList": []}
            if path == f"{base}/vpcEndpoints":
                return 200, {"VpcEndpointSummaryList": []}
        if method == "POST" and not query and path in (
            f"{base}/cc/inboundConnection/search", f"{base}/cc/outboundConnection/search",
        ) and json.loads(body) == {}:
            return 200, {"Connections": []}
        return None

    def identity(kind, attrs):
        if kind == "aws_opensearch_domain_policy":
            return f"{attrs['id']}|{json.loads(attrs['access_policies'])['Statement'][0]['Condition']['StringLike']['aws:PrincipalTag/team']}"
        security = attrs["advanced_security_options"]
        return "|".join([attrs["id"], attrs["domain_name"], str(attrs["cluster_config"][0]["instance_count"]),
                         str(bool(security) and security[0]["enabled"]), attrs["tags"]["Environment"]])

    describe = [f"{base}/domain/fixture-logs", f"{base}/domain/fixture-search"]
    result = api_case(
        key, "opensearch", "es", handle,
        expected={
            "aws_opensearch_domain": [
                f"arn:aws:es:{REGION}:{ACCOUNT}:domain/fixture-logs|fixture-logs|2|False|fixture",
                f"arn:aws:es:{REGION}:{ACCOUNT}:domain/fixture-search|fixture-search|2|True|fixture",
            ],
            "aws_opensearch_domain_policy": ["esd-policy-fixture-search|${aws:username}"],
        },
        # Denials after the domain list used to be skipped as optional features.
        discovery=[
            f"{api}/domain", *describe, f"{base}/vpcEndpoints", f"{api}/domain/fixture-search/packages",
            f"{base}/cc/outboundConnection/search", f"{base}/cc/inboundConnection/search",
        ],
        reads=[*describe, *(path + "/config" for path in describe)],
    )
    result["identity"] = identity
    return result
