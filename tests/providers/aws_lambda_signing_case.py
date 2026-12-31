# SPDX-License-Identifier: Apache-2.0
"""Code signing configurations, found without a read of any function."""

from aws_api import ACCOUNT, REGION, api_case


def case(key):
    arn = f"arn:aws:lambda:{REGION}:{ACCOUNT}:code-signing-config:csc-"
    publisher = f"arn:aws:signer:{REGION}:{ACCOUNT}:/signing-profiles/fixture_profile/0a1b2c3d4e"
    configs = {arn + name: {
        "CodeSigningConfigId": "csc-" + name, "CodeSigningConfigArn": arn + name, "Description": description, "LastModified": "2026-01-02T03:04:05.000+0000",
        "AllowedPublishers": {"SigningProfileVersionArns": [publisher]}, "CodeSigningPolicies": {"UntrustedArtifactOnDeployment": policy}}
        for name, description, policy in (("0123456789abcdef0", "Release builds", "Enforce"), ("0123456789abcdef1", "Trial builds", "Warn"))}
    first, second = configs
    path = "/2020-04-22/code-signing-configs"

    def handle(method, host, requested, query, body):
        if method != "GET" or body:
            return None
        if requested == path and not query:
            return 200, {"CodeSigningConfigs": [configs[first]], "NextMarker": "page-2"}
        if requested == path and query == {"Marker": ["page-2"]}:
            return 200, {"CodeSigningConfigs": [configs[second]]}
        name = requested.removeprefix(path + "/")
        if name in configs and not query:
            return 200, {"CodeSigningConfig": configs[name]}
        if any(requested.endswith("/tags/" + name) for name in configs) and not query:
            return 200, {"Tags": {"Environment": "fixture"}}
        return None

    def identity(kind, attrs):
        source = configs[attrs["id"]]
        if (attrs["description"], attrs["allowed_publishers"][0]["signing_profile_version_arns"], attrs["policies"][0]["untrusted_artifact_on_deployment"]) != (
                source["Description"], [publisher], source["CodeSigningPolicies"]["UntrustedArtifactOnDeployment"]):
            raise RuntimeError("code signing configuration lost its publisher or policy")
        return attrs["id"]

    result = api_case(
        key, "lambda", "lambda", handle, expected={"aws_lambda_code_signing_config": sorted(configs)}, discovery=[path], reads=[f"{path}/{name}" for name in configs],
        flags=["--filter=Type=lambda_code_signing_config;Name=policies.untrusted_artifact_on_deployment;Value=Enforce:Warn"])
    result["identity"] = identity
    return result
