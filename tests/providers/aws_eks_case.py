# SPDX-License-Identifier: Apache-2.0

from aws_api import ACCOUNT, REGION, adoptable, api_case


def case(key):
    name = "fixture-platform"
    cluster = f"/clusters/{name}"
    addons = f"{cluster}/addons"
    arn = f"arn:aws:eks:{REGION}:{ACCOUNT}"
    versions = {"coredns": "v1.12.4-eksbuild.1", "vpc-cni": "v1.20.4-eksbuild.1"}
    principal = f"arn:aws:iam::{ACCOUNT}:role/fixture-readers"
    entry = f"{cluster}/access-entries/{principal}"
    policy = "arn:aws:eks::aws:cluster-access-policy/AmazonEKSViewPolicy"
    associations = f"{entry}/access-policies"
    pod = "a-1abcdefghijklmno1"
    identities = f"{cluster}/pod-identity-associations"
    owned = {"clusterName": name, "namespace": "kube-system", "serviceAccount": "aws-node",
             "associationId": pod, "associationArn": f"{arn}:podidentityassociation/{name}/{pod}",
             "ownerArn": f"{arn}:addon/{name}/vpc-cni/11111111-2222-3333-4444-555555555551"}
    role = f"arn:aws:iam::{ACCOUNT}:role/platform/cni"
    responses = {
        "/clusters": {"clusters": [name]},
        cluster: {"cluster": {
            "name": name, "arn": f"{arn}:cluster/{name}", "createdAt": 1750000000,
            "status": "ACTIVE", "version": "1.34", "platformVersion": "eks.8",
            "roleArn": f"arn:aws:iam::{ACCOUNT}:role/fixture-control-plane",
            "endpoint": "https://fixture.eks.example.test",
            "accessConfig": {"authenticationMode": "API"},
            "kubernetesNetworkConfig": {"ipFamily": "ipv4", "serviceIpv4Cidr": "172.20.0.0/16"},
            "resourcesVpcConfig": {
                "vpcId": "vpc-0123456789abcdef0", "clusterSecurityGroupId": "sg-0123456789abcdef0",
                "subnetIds": ["subnet-0123456789abcdef0", "subnet-0123456789abcdef1"],
                "securityGroupIds": ["sg-0123456789abcdef1"], "controlPlaneEgressMode": "AWS_MANAGED",
                "endpointPrivateAccess": True, "endpointPublicAccess": False, "publicAccessCidrs": ["0.0.0.0/0"],
            },
            "tags": {"Environment": "fixture"},
        }},
        f"{cluster}/node-groups": {"nodegroups": []},
        f"{cluster}/fargate-profiles": {"fargateProfileNames": []},
        f"{cluster}/identity-provider-configs": {"identityProviderConfigs": []},
        identities: {"associations": [owned]},
        f"{identities}/{pod}": {"association": {**owned, "roleArn": role}},
        f"{cluster}/access-entries": {"accessEntries": [principal]},
        entry: {"accessEntry": {
            "principalArn": principal, "clusterName": name, "type": "STANDARD",
            "username": "fixture-readers", "kubernetesGroups": ["readers"], "tags": {},
            "accessEntryArn": f"{arn}:access-entry/{name}/role/{ACCOUNT}/fixture-readers/fixture",
        }},
        associations: {"associatedAccessPolicies": [
            {"policyArn": policy, "accessScope": {"type": "namespace", "namespaces": ["apps"]}},
        ]},
        addons: {"addons": ["coredns"], "nextToken": "addons-2"},
    }
    for index, (addon, version) in enumerate(versions.items()):
        responses[f"{addons}/{addon}"] = {"addon": {
            "clusterName": name, "addonName": addon, "addonVersion": version, "status": "ACTIVE",
            "addonArn": f"{arn}:addon/{name}/{addon}/11111111-2222-3333-4444-55555555555{index}",
            "createdAt": 1750000000, "modifiedAt": 1750001000, "tags": {"Environment": "fixture"},
        }}

    responses[f"{addons}/vpc-cni"]["addon"]["podIdentityAssociations"] = [owned["associationArn"]]

    def identity(typ, attrs):
        if typ == "aws_eks_addon" and attrs["addon_name"] == "vpc-cni":
            if attrs["pod_identity_association"] != [{"role_arn": role, "service_account": "aws-node"}]:
                raise RuntimeError("lost inline CNI pod identity association")
        if typ == "aws_eks_access_policy_association":
            if (attrs["principal_arn"], attrs["policy_arn"], attrs["access_scope"]) != (
                    principal, policy, [{"type": "namespace", "namespaces": ["apps"]}]):
                raise RuntimeError("lost access entry binding or namespace restriction")
        return attrs["id"]

    def handle(method, host, path, query, body):
        if method != "GET" or body:
            return None
        if path == addons and query == {"nextToken": ["addons-2"]}:
            return 200, {"addons": ["vpc-cni"]}
        if not query and path in responses:
            return 200, responses[path]
        return None

    fixture = api_case(
        key, "eks", "eks", handle,
        expected={"aws_eks_cluster": [name], "aws_eks_addon": [f"{name}:{addon}" for addon in versions],
                  "aws_eks_access_entry": [f"{name}:{principal}"],
                  "aws_eks_access_policy_association": [f"{name}#{principal}#{policy}"]},
        discovery=["/clusters", addons, f"{cluster}/access-entries", identities, associations],
        reads=[cluster, entry, associations, f"{identities}/{pod}", *(f"{addons}/{addon}" for addon in versions)],
    )
    fixture["identity"] = identity
    return adoptable(fixture, {"aws_eks_cluster": [name], "aws_eks_addon": [f"{name}:{addon}" for addon in versions]}, moves_only=["aws_eks_cluster", "aws_eks_addon"])
