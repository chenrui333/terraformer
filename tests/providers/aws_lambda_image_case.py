# SPDX-License-Identifier: Apache-2.0
"""A signed image-only import must not retrieve ZIP source or copy a resolved digest."""
from aws_api import ACCOUNT, REGION, api_case


def case(key):
    name = "fixture-image"
    base = f"arn:aws:lambda:{REGION}:{ACCOUNT}:function"
    arn = f"{base}:{name}"
    role = f"arn:aws:iam::{ACCOUNT}:role/fixture-worker"
    repository = f"{ACCOUNT}.dkr.ecr.{REGION}.amazonaws.com/fixture-worker"
    image = f"{repository}:v2"
    functions = "/2015-03-31/functions"
    config = {"FunctionName": name, "FunctionArn": arn, "PackageType": "Image", "Role": role,
              "Version": "$LATEST", "Architectures": ["arm64"], "MemorySize": 512, "Timeout": 12,
              "Description": "fixture image worker", "EphemeralStorage": {"Size": 512},
              "TracingConfig": {"Mode": "PassThrough"}}
    detail = {"Configuration": dict(config, State="Active", LastUpdateStatus="Successful"),
              "Code": {"ImageUri": image, "ResolvedImageUri": f"{repository}@sha256:{'a' * 64}"},
              "Concurrency": {"ReservedConcurrentExecutions": 0}, "Tags": {"Environment": "fixture"}}

    def handle(method, host, path, query, body):
        if method != "GET" or body:
            return None
        if path == functions and not query:
            return 200, {"Functions": [{"FunctionName": "zip-worker", "FunctionArn": f"{base}:zip-worker",
                                        "PackageType": "Zip"}], "NextMarker": "images"}
        if path == functions and query == {"Marker": ["images"]}:
            return 200, {"Functions": [config]}
        if path in (f"{functions}/{arn}", f"{functions}/{name}") and not query:
            return 200, detail
        if path == f"{functions}/{name}/versions" and query == {"MaxItems": ["10000"]}:
            return 200, {"Versions": [config, dict(config, FunctionArn=f"{arn}:2", Version="2")]}
        return None

    def identity(kind, attrs):
        if (attrs["arn"] != arn or attrs["function_name"] != name or attrs["role"] != role or attrs["image_uri"] != image
                or attrs["package_type"] != "Image" or attrs["architectures"] != ["arm64"]
                or attrs["reserved_concurrent_executions"] != 0 or attrs["qualified_arn"] != f"{arn}:2"
                or attrs["tags"] != {"Environment": "fixture"} or attrs.get("environment")):
            raise RuntimeError("incomplete Lambda image state")
        return attrs["id"]

    result = api_case(key, "lambda", "lambda", handle,
                      flags=["--filter=Type=lambda_function;Name=package_type;Value=Image"],
                      expected={"aws_lambda_function": [name]}, discovery=[functions, f"{functions}/{arn}"],
                      reads=[f"{functions}/{name}", f"{functions}/{name}/versions"])
    result["identity"] = identity
    return result
