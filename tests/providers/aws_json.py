# SPDX-License-Identifier: Apache-2.0
"""Signed AWS JSON 1.1 service calls on the isolated loopback server."""

import json

import aws_case
from aws_api import REGION


def json_case(key, service, target, respond, *, expected, discovery, reads, flags=(), resource=None, region=REGION):
    base = aws_case.case(key)
    env = base["env"]
    del env["SQS_PREFIX"]
    sts = f"sts.{region}.amazonaws.com"
    endpoint = f"{service}.{region}.amazonaws.com"
    if service == "ecr":
        endpoint = "api." + endpoint

    def route(method, host, path, query, headers, body):
        if host == sts:
            # The shared STS verifier is pinned to one region. Map only the scope
            # under test, so a call signed for any other region is still rejected.
            auth = headers.get("Authorization", "").replace(f"/{region}/sts/", f"/{REGION}/sts/")
            return base["route"](method, f"sts.{REGION}.amazonaws.com", path, query, {"Authorization": auth}, body)
        if host != endpoint or method != "POST" or path != "/" or query:
            return None
        auth = headers.get("Authorization", "")
        if not auth.startswith(f"AWS4-HMAC-SHA256 Credential={env['AWS_ACCESS_KEY_ID']}/"):
            return None
        if f"/{region}/{service}/aws4_request" not in auth:
            return None
        prefix, _, operation = headers.get("X-Amz-Target", "").partition(".")
        if prefix != target:
            return None
        result = respond(operation, json.loads(body))
        if result is None:
            return None
        status, result = result if isinstance(result, tuple) else (200, result)
        return status, result, {"Content-Type": "application/x-amz-json-1.1"}

    return {
        "args": [key, f"--resources={resource or service}", f"--regions={region}", "--profile=", *flags],
        "env": env, "sensitive": base["sensitive"], "hosts": [sts, endpoint], "route": route,
        "expected": expected, "discovery": [f"{target}.{op}" for op in discovery],
        "reads": [f"{target}.{op}" for op in reads],
    }
