# SPDX-License-Identifier: Apache-2.0
"""Published layer versions, whose archive AWS keeps to itself."""

from aws_api import ACCOUNT, REGION, api_case


def case(key):
    layer = f"arn:aws:lambda:{REGION}:{ACCOUNT}:layer:fixture-tools"
    layers = "/2018-10-31/layers"
    versions = f"{layers}/fixture-tools/versions"
    arns = [f"{layer}:{number}" for number in (1, 2)]

    def version(number):
        return {"LayerVersionArn": f"{layer}:{number}", "Version": number, "Description": "Shared tools", "CreatedDate": "2024-01-02T03:04:05.000+0000",
                "CompatibleRuntimes": ["python3.13"], "CompatibleArchitectures": ["arm64"], "LicenseInfo": "Apache-2.0"}

    def handle(method, host, path, query, body):
        if method != "GET" or body:
            return None
        if path == layers and not query:
            return 200, {"Layers": [{"LayerName": "fixture-tools", "LayerArn": layer, "LatestMatchingVersion": version(2)}]}
        if path == versions and query in ({}, {"Marker": ["page-2"]}):
            return 200, {"LayerVersions": [version(1)]} if query else {"LayerVersions": [version(2)], "NextMarker": "page-2"}
        number = path.removeprefix(versions + "/")
        if number in ("1", "2") and not query:
            return 200, {**version(int(number)), "LayerArn": layer,
                         "Content": {"CodeSha256": "c2hhMjU2LWZpeHR1cmU=", "CodeSize": 1024, "Location": f"https://example.test/layers/{number}?signature=fixture"}}
        return None

    def identity(kind, attrs):
        if (attrs["layer_name"], attrs["compatible_runtimes"], attrs["compatible_architectures"]) != ("fixture-tools", ["python3.13"], ["arm64"]):
            raise RuntimeError("layer lost its name, runtimes or architectures")
        return attrs["id"]

    result = api_case(
        key, "lambda", "lambda", handle, flags=["--filter=Type=lambda_layer_version;Name=layer_name;Value=fixture-tools"],
        expected={"aws_lambda_layer_version": arns}, discovery=[layers, versions], reads=[f"{versions}/1", f"{versions}/2"])
    result["identity"] = identity
    return result
