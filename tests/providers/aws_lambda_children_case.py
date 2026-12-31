# SPDX-License-Identifier: Apache-2.0
"""Qualified grants with a shared Sid, URL, provisioned concurrency and SQS mapping."""
import json

from aws_api import ACCOUNT, REGION, adoptable, api_case


def case(key):
    base = f"arn:aws:lambda:{REGION}:{ACCOUNT}"
    name = "fixture-worker"
    arn = f"{base}:function:{name}"
    other = f"{base}:function:fixture-other"
    functions = "/2015-03-31/functions"
    policies = {f"{functions}/{parent}/policy": parent for parent in (arn, other)}
    bucket = "arn:aws:s3:::fixture-events"
    urls = f"/2021-10-31/functions/{name}/url"
    url = {"FunctionArn": f"{arn}:prod", "AuthType": "AWS_IAM", "InvokeMode": "BUFFERED",
           "FunctionUrl": f"https://fixtureworker.lambda-url.{REGION}.on.aws/"}
    concurrency = f"/2019-09-30/functions/{name}/provisioned-concurrency"
    ready = {"FunctionArn": f"{arn}:prod", "Status": "READY", "AllocatedProvisionedConcurrentExecutions": 3,
             "AvailableProvisionedConcurrentExecutions": 2, "RequestedProvisionedConcurrentExecutions": 3}
    mappings = "/2015-03-31/event-source-mappings"
    uuid = "12345678-1234-4234-8234-123456789abc"
    mapping_arn = f"{base}:event-source-mapping:{uuid}"
    queue = f"arn:aws:sqs:{REGION}:{ACCOUNT}:fixture-queue"
    mapping = {"UUID": uuid, "EventSourceMappingArn": mapping_arn, "FunctionArn": f"{arn}:prod",
               "EventSourceArn": queue, "State": "Disabled", "BatchSize": 10, "MaximumBatchingWindowInSeconds": 0,
               "FunctionResponseTypes": ["ReportBatchItemFailures"], "ScalingConfig": {"MaximumConcurrency": 3}}

    def handle(method, host, path, query, body):
        if method != "GET" or body:
            return None
        if path == functions and not query:
            return 200, {"Functions": [{"FunctionName": name, "FunctionArn": arn}], "NextMarker": "other"}
        if path == functions and query == {"Marker": ["other"]}:
            return 200, {"Functions": [{"FunctionName": "fixture-other", "FunctionArn": other}]}
        if path in policies and query == {"Qualifier": ["prod"]}:
            grant = {"Sid": "AllowEvents", "Effect": "Allow", "Action": "lambda:InvokeFunction",
                     "Resource": f"{policies[path]}:prod", "Principal": {"Service": "s3.amazonaws.com"},
                     "Condition": {"ArnLike": {"AWS:SourceArn": bucket}, "StringEquals": {"AWS:SourceAccount": ACCOUNT}}}
            public = {"Sid": "FunctionURLAllowPublicAccess", "Effect": "Allow", "Action": "lambda:InvokeFunctionUrl",
                      "Resource": f"{policies[path]}:prod", "Principal": "*",
                      "Condition": {"StringEquals": {"lambda:FunctionUrlAuthType": "NONE"}}}
            return 200, {"Policy": json.dumps({"Version": "2012-10-17", "Statement": [public, grant]})}
        if path == urls + "s" and not query:
            return 200, {"FunctionUrlConfigs": [url]}
        if path == urls and query == {"Qualifier": ["prod"]}:
            return 200, url
        if path == concurrency and query == {"List": ["ALL"]}:
            return 200, {"ProvisionedConcurrencyConfigs": [dict(ready, FunctionArn=f"{arn}:dev", Status="IN_PROGRESS"), ready]}
        if path == concurrency and query == {"Qualifier": ["prod"]}:
            return 200, ready
        if path == mappings and query == {"FunctionName": [f"{arn}:prod"]}:
            return 200, {"EventSourceMappings": [dict(mapping, UUID="retiring", State="Deleting")], "NextMarker": "next"}
        if path == mappings and query == {"FunctionName": [f"{arn}:prod"], "Marker": ["next"]}:
            return 200, {"EventSourceMappings": [mapping]}
        if path == f"{mappings}/{uuid}" and not query:
            return 200, mapping
        if path == f"/2017-03-31/tags/{mapping_arn}" and not query:
            return 200, {"Tags": {"Environment": "fixture"}}
        return None

    def identity(kind, attrs):
        if kind == "aws_lambda_permission":
            if (attrs["source_arn"] != bucket or attrs["source_account"] != ACCOUNT or attrs["principal"] != "s3.amazonaws.com"
                    or attrs["action"] != "lambda:InvokeFunction" or attrs["statement_id"] != attrs["id"]):
                raise RuntimeError("permission lost its source conditions or principal")
            return f"{attrs['function_name']}:{attrs['qualifier']}/{attrs['id']}"
        if kind == "aws_lambda_event_source_mapping":
            if (attrs["enabled"] is not False or attrs["event_source_arn"] != queue or attrs["function_name"] != f"{arn}:prod"
                    or attrs["scaling_config"][0]["maximum_concurrency"] != 3
                    or attrs["function_response_types"] != ["ReportBatchItemFailures"]):
                raise RuntimeError("mapping lost its disabled state, source, target or delivery options")
        if kind == "aws_lambda_function_url" and (attrs["authorization_type"] != "AWS_IAM" or attrs["qualifier"] != "prod"):
            raise RuntimeError("URL lost authorization or qualifier")
        if kind == "aws_lambda_provisioned_concurrency_config" and attrs["provisioned_concurrent_executions"] != 3:
            raise RuntimeError("allocated concurrency changed")
        return attrs["id"]

    result = api_case(
        key, "lambda", "lambda", handle,
        flags=["--filter=Type=lambda_permission;Name=qualifier;Value=prod",
               f"--filter=Type=lambda_event_source_mapping;Name=function_name;Value='{arn}:prod'",
               f"--filter=Type=lambda_function_url;Name=function_name;Value={name}",
               f"--filter=Type=lambda_provisioned_concurrency_config;Name=function_name;Value={name}"],
        expected={"aws_lambda_permission": [f"{other}:prod/AllowEvents", f"{arn}:prod/AllowEvents"],
                  "aws_lambda_event_source_mapping": [uuid], "aws_lambda_function_url": [f"{name}/prod"],
                  "aws_lambda_provisioned_concurrency_config": [f"{name},prod"]},
        discovery=[functions, mappings, urls + "s"], reads=[*policies, urls, concurrency, f"{mappings}/{uuid}"],
    )
    result["identity"] = identity

    def scan(method, host, path, query, body):
        # An inventory lists the mappings of all functions.
        return (200, {"EventSourceMappings": [mapping]}) if path == mappings and not query else handle(method, host, path, query, body)

    return adoptable(result, {"aws_lambda_event_source_mapping": [uuid]},
                     scan=api_case(key, "", "lambda", scan, expected={}, discovery=[], reads=[]))
