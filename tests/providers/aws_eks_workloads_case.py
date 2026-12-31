# SPDX-License-Identifier: Apache-2.0
"""Child-only EKS inventory: no ListClusters, sibling loaders, or IAM calls."""

import json

from aws_api import ACCOUNT, REGION, adoptable, api_case


def case(key):
    name = "fixture-workers"
    cluster = f"/clusters/{name}"
    nodes = f"{cluster}/node-groups"
    profiles = f"{cluster}/fargate-profiles"
    providers = f"{cluster}/identity-provider-configs"
    identities = f"{cluster}/pod-identity-associations"
    arn = f"arn:aws:eks:{REGION}:{ACCOUNT}"
    role = f"arn:aws:iam::{ACCOUNT}:role/platform"
    subnets = ["subnet-0123456789abcdef0", "subnet-0123456789abcdef1"]
    pod = "a-1v95i5dqqiylbo3ud"
    oidc = {"name": "workforce", "type": "oidc"}
    readers = f"{role}/readers"
    policy = "arn:aws:eks::aws:cluster-access-policy/AmazonEKSViewPolicy"
    access = f"{cluster}/access-entries"
    policies = f"{access}/{readers}/access-policies"
    association = {"clusterName": name, "associationId": pod, "namespace": "apps", "serviceAccount": "reader",
                   "associationArn": f"{arn}:podidentityassociation/{name}/{pod}"}
    responses = {
        nodes: {"nodegroups": ["batch"], "nextToken": "second"},
        profiles: {"fargateProfileNames": ["serverless"]},
        f"{profiles}/serverless": {"fargateProfile": {
            "clusterName": name, "fargateProfileName": "serverless", "status": "ACTIVE",
            "fargateProfileArn": f"{arn}:fargateprofile/{name}/serverless/11111111-2222-3333-4444-555555555555",
            "podExecutionRoleArn": f"{role}/fargate", "subnets": subnets,
            "selectors": [{"namespace": "apps", "labels": {"compute": "serverless"}}, {"namespace": "jobs"}],
        }},
        providers: {"identityProviderConfigs": [oidc]},
        identities: {"associations": [{"associationId": "a-other"}], "nextToken": "second"},
        f"{identities}/{pod}": {"association": {
            **association, "roleArn": f"{role}/reader", "disableSessionTags": True,
            "targetRoleArn": "arn:aws:iam::210987654321:role/apps/reader", "tags": {"team": "apps"},
        }},
        access: {"accessEntries": [f"{role}/unrelated", readers]},
        policies: {"associatedAccessPolicies": [
            {"policyArn": policy, "accessScope": {"type": "namespace", "namespaces": ["apps", "jobs"]}},
        ]},
    }
    for index, group in enumerate(("batch", "core")):
        update = {"maxUnavailable": 1} if index else {"maxUnavailablePercentage": 25}
        responses[f"{nodes}/{group}"] = {"nodegroup": {
            "clusterName": name, "nodegroupName": group, "status": ("DEGRADED", "UPDATING")[index], "version": "1.34",
            "nodegroupArn": f"{arn}:nodegroup/{name}/{group}/11111111-2222-3333-4444-55555555555{index}",
            "nodeRole": f"{role}/nodes", "subnets": subnets, "instanceTypes": ["m6i.large"],
            "amiType": "AL2023_x86_64_STANDARD", "capacityType": "ON_DEMAND", "labels": {"pool": group},
            "scalingConfig": {"desiredSize": 2 * index, "minSize": index, "maxSize": 4},
            "updateConfig": {"updateStrategy": "DEFAULT", **update},
        }}
    responses[f"{nodes}/batch"]["nodegroup"]["launchTemplate"] = {
        "id": "lt-0123456789abcdef0", "name": "fixture-batch", "version": "2",
    }
    responses[f"{nodes}/batch"]["nodegroup"]["health"] = {"issues": [
        {"code": "AsgInstanceLaunchFailures", "message": "fixture", "resourceIds": ["i-0123456789abcdef0"]}]}
    responses[f"{nodes}/core"]["nodegroup"]["diskSize"] = 20

    def handle(method, host, path, query, body):
        if method == "POST" and path == f"{providers}/describe" and not query:
            if json.loads(body) == {"identityProviderConfig": oidc}:
                return 200, {"identityProviderConfig": {"oidc": {
                    "clusterName": name, "identityProviderConfigName": oidc["name"], "status": "ACTIVE",
                    "identityProviderConfigArn": f"{arn}:identityproviderconfig/{name}/oidc/workforce/fixture",
                    "clientId": "workload-client", "issuerUrl": "https://issuer.example.test/tenant",
                    "groupsClaim": "teams", "groupsPrefix": "team:", "usernameClaim": "email",
                    "requiredClaims": {"tenant": "platform"}, "tags": {"Environment": "fixture"},
                }}}
        if method != "GET" or body:
            return None
        if query == {"nextToken": ["second"]}:
            if path == nodes:
                return 200, {"nodegroups": ["core", "unrelated"]}
            if path == identities:
                return 200, {"associations": [association]}
        if not query and path in responses:
            return 200, responses[path]
        if path == "/clusters/fixture-elsewhere/node-groups" and not query:
            # The filter also names a cluster that lives in another region.
            return 404, {"message": "No cluster found"}, {"x-amzn-ErrorType": "ResourceNotFoundException"}
        return None

    def identity(typ, attrs):
        # Check full role paths and both sides of the workload bindings; a
        # matching provider ID alone doesn't establish these relationships.
        checks = {"cluster_name": name}
        if typ == "aws_eks_node_group":
            checks["node_role_arn"] = f"{role}/nodes"
            if sorted(attrs["subnet_ids"]) != subnets:
                raise RuntimeError("lost node subnets")
            if attrs["node_group_name"] == "batch":
                template = attrs["launch_template"][0]
                if (template["id"], template["version"]) != ("lt-0123456789abcdef0", "2"):
                    raise RuntimeError("lost node launch template ID or version")
        elif typ == "aws_eks_fargate_profile":
            checks["pod_execution_role_arn"] = f"{role}/fargate"
        elif typ == "aws_eks_pod_identity_association":
            checks.update(association_id=pod, namespace="apps", service_account="reader", role_arn=f"{role}/reader",
                          target_role_arn="arn:aws:iam::210987654321:role/apps/reader", disable_session_tags=True)
        elif typ == "aws_eks_access_policy_association":
            checks.update(principal_arn=readers, policy_arn=policy)
            scope = attrs["access_scope"][0]
            if scope["type"] != "namespace" or sorted(scope["namespaces"]) != ["apps", "jobs"]:
                raise RuntimeError("lost namespace restrictions")
        elif typ == "aws_eks_identity_provider_config":
            if attrs["oidc"][0]["required_claims"] != {"tenant": "platform"}:
                raise RuntimeError("EKS OIDC required claims missing")
        for field, expected in checks.items():
            if attrs[field] != expected:
                raise RuntimeError(f"wrong EKS workload binding: {typ}.{field}")
        return attrs["id"]

    policy_id = f"{name}#{readers}#{policy}"
    fixture = api_case(
        key, "eks", "eks", handle,
        flags=[f"--filter=aws_eks_node_group='{name}:batch':'{name}:core':'fixture-elsewhere:batch'",
               f"--filter=eks_fargate_profile='{name}:serverless'",
               f"--filter=eks_identity_provider_config='{name}:workforce'",
               f'--filter="aws_eks_pod_identity_association={name},{pod}"',
               f"--filter=eks_access_policy_association='{policy_id}'"],
        expected={"aws_eks_node_group": [f"{name}:batch", f"{name}:core"],
                  "aws_eks_fargate_profile": [f"{name}:serverless"],
                  "aws_eks_identity_provider_config": [f"{name}:workforce"],
                  "aws_eks_pod_identity_association": [pod],
                  "aws_eks_access_policy_association": [policy_id]},
        discovery=[nodes, "/clusters/fixture-elsewhere/node-groups", profiles, providers, identities, access, policies],
        reads=[f"{nodes}/batch", f"{nodes}/core", f"{profiles}/serverless", f"{providers}/describe",
               f"{identities}/{pod}", policies],
    )
    fixture["identity"] = identity
    fixture["strict_exempt"] = {"not-found": "the filter names a node group in another region"}
    fixture["imports"] = {("aws_eks_pod_identity_association", pod): f"{name},{pod}"}
    settled = {"/clusters": {"clusters": [name]}, nodes: {"nodegroups": ["batch", "core"]}, identities: {"associations": [association]}}
    for path, field in ((f"{nodes}/batch", "nodegroup"), (f"{nodes}/core", "nodegroup"), (f"{profiles}/serverless", "fargateProfile")):
        settled[path] = {field: {**responses[path][field], "status": "ACTIVE", "tags": {}}}

    def scan(method, host, path, query, body):
        return (200, settled[path]) if path in settled else handle(method, host, path, query, body)

    return adoptable(fixture, {"aws_eks_node_group": [f"{name}:batch", f"{name}:core"], "aws_eks_fargate_profile": [f"{name}:serverless"],
                               "aws_eks_identity_provider_config": [f"{name}:workforce"],
                               "aws_eks_pod_identity_association": {pod: f"{name},{pod}"}},
                     moves_only=["aws_eks_fargate_profile", "aws_eks_identity_provider_config"],
                     scan=api_case(key, "", "eks", scan, expected={}, discovery=[], reads=[]))
