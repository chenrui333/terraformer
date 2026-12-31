# SPDX-License-Identifier: Apache-2.0
"""Recursion and runtime settings of functions. Neither type has an ID in its schema."""

from aws_api import ACCOUNT, REGION, api_case


def case(key):
    base = f"arn:aws:lambda:{REGION}:{ACCOUNT}:function:"
    zipped, image = "fixture-worker", "fixture-image"
    runtime = f"arn:aws:lambda:{REGION}::runtime:0a1b2c3d4e5f60718293a4b5c6d7e8f90a1b2c3d4e5f60718293a4b5c6d7e8f9"
    functions = "/2015-03-31/functions"
    versions = f"{functions}/{zipped}/versions"
    recursion = {f"/2024-08-31/functions/{zipped}/recursion-config": "Allow", f"/2024-08-31/functions/{image}/recursion-config": "Terminate"}
    settings = f"/2021-07-20/functions/{zipped}/runtime-management-config"
    pinned = {"FunctionArn": f"{base}{zipped}:3", "UpdateRuntimeOn": "Manual", "RuntimeVersionArn": runtime}
    latest = {"FunctionArn": f"{base}{zipped}", "UpdateRuntimeOn": "FunctionUpdate"}

    def function(name, package):
        return {"FunctionName": name, "FunctionArn": base + name, "PackageType": package}

    def handle(method, host, path, query, body):
        if method != "GET" or body:
            return None
        if path == functions and not query:
            return 200, {"Functions": [function(image, "Image")], "NextMarker": "page-2"}
        if path == functions and query == {"Marker": ["page-2"]}:
            return 200, {"Functions": [function(zipped, "Zip")]}
        if path in recursion and not query:
            return 200, {"RecursiveLoop": recursion[path]}
        if path == versions and not query:
            return 200, {"Versions": [{"FunctionName": zipped, "FunctionArn": f"{base}{zipped}:$LATEST", "Version": "$LATEST"}], "NextMarker": "page-2"}
        if path == versions and query == {"Marker": ["page-2"]}:
            return 200, {"Versions": [{"FunctionName": zipped, "FunctionArn": f"{base}{zipped}:3", "Version": "3"}]}
        # The image has no runtime to manage, so nothing may ask for it.
        if path == settings and query in ({}, {"Qualifier": ["$LATEST"]}):
            return 200, latest
        if path == settings and query == {"Qualifier": ["3"]}:
            return 200, pinned
        return None

    def identity(kind, attrs):
        if kind == "aws_lambda_function_recursion_config":
            return f"{attrs['function_name']}|{attrs['recursive_loop']}"
        return f"{attrs['function_name']},{attrs['qualifier']}|{attrs['update_runtime_on']}|{attrs['runtime_version_arn']}"

    result = api_case(
        key, "lambda", "lambda", handle,
        flags=["--filter=Type=lambda_function_recursion_config;Name=recursive_loop;Value=Allow:Terminate",
               f"--filter=Type=lambda_runtime_management_config;Name=function_name;Value={zipped}"],
        expected={"aws_lambda_function_recursion_config": [f"{image}|Terminate", f"{zipped}|Allow"],
                  "aws_lambda_runtime_management_config": [f"{zipped},$LATEST|FunctionUpdate|None", f"{zipped},3|Manual|{runtime}"]},
        discovery=[functions, versions, settings, *recursion], reads=[settings, *recursion])
    result["identity"] = identity
    return result
