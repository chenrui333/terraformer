# SPDX-License-Identifier: Apache-2.0
"""Lambda child discovery and provider reads against signed REST requests."""
import json

from aws_api import ACCOUNT, REGION, api_case


def case(key):
    name = "fixture-worker"
    layer = "fixture-utils"
    base = f"arn:aws:lambda:{REGION}:{ACCOUNT}"
    arn = f"{base}:function:{name}"
    functions = "/2015-03-31/functions"
    aliases = f"{functions}/{name}/aliases"
    alias = {"AliasArn": f"{arn}:prod", "Name": "prod", "FunctionVersion": "3", "Description": "Production"}
    # These function and alias names join to the same generated address.
    other_aliases = f"{functions}/{name}_blue/aliases"
    blue = {"AliasArn": f"{arn}:blue_prod", "Name": "blue_prod", "FunctionVersion": "2"}
    other_blue = {"AliasArn": f"{arn}_blue:prod", "Name": "prod", "FunctionVersion": "1"}
    events = "/2019-09-25/functions"
    configs = f"{events}/{name}/event-invoke-config/list"
    read_config = f"{events}/{arn}/event-invoke-config"
    latest = {"FunctionArn": arn, "MaximumEventAgeInSeconds": 600, "MaximumRetryAttempts": 1}
    prod = {"FunctionArn": f"{arn}:prod", "MaximumEventAgeInSeconds": 300, "MaximumRetryAttempts": 2}
    layers = "/2018-10-31/layers"
    versions = f"{layers}/{layer}/versions"
    layer_arn = f"{base}:layer:{layer}"
    policy = {"Version": "2012-10-17", "Statement": [{
        "Sid": "share", "Effect": "Allow", "Action": "lambda:GetLayerVersion",
        "Principal": {"AWS": "arn:aws:iam::210987654321:root"}, "Resource": f"{layer_arn}:2",
    }]}
    responses = {
        functions: {"Functions": [{"FunctionName": "other", "FunctionArn": f"{base}:function:other"},
                                  {"FunctionName": name, "FunctionArn": arn},
                                  {"FunctionName": f"{name}_blue", "FunctionArn": f"{arn}_blue"}]},
        aliases: {"Aliases": [alias, blue]},
        other_aliases: {"Aliases": [other_blue]},
        f"{aliases}/blue_prod": blue,
        f"{other_aliases}/prod": other_blue,
        f"{aliases}/prod": alias,
        configs: {"FunctionEventInvokeConfigs": [latest], "NextMarker": "more-configs"},
        read_config: latest,
        layers: {"Layers": [{"LayerName": layer, "LayerArn": layer_arn}]},
        versions: {"LayerVersions": [{"Version": 3, "LayerVersionArn": f"{layer_arn}:3"}], "NextMarker": "more-versions"},
        f"{versions}/2/policy": {"Policy": json.dumps(policy), "RevisionId": "fixture-revision"},
    }

    def handle(method, host, path, query, body):
        if method != "GET" or body:
            return None
        if path == versions and query == {"Marker": ["more-versions"]}:
            return 200, {"LayerVersions": [{"Version": 2, "LayerVersionArn": f"{layer_arn}:2"}]}
        if path == configs and query == {"Marker": ["more-configs"]}:
            return 200, {"FunctionEventInvokeConfigs": [prod]}
        if path == read_config and query == {"Qualifier": ["prod"]}:
            return 200, prod
        if not query and path == f"{versions}/3/policy":
            return 404, {"message": "No policy"}, {"x-amzn-ErrorType": "ResourceNotFoundException"}
        if not query and path in responses:
            return 200, responses[path]
        return None

    return api_case(
        key, "lambda", "lambda", handle,
        flags=[f"--filter=Type=lambda_alias;Name=function_name;Value={name}:{name}_blue",
               f"--filter=Type=lambda_function_event_invoke_config;Name=id;Value='{arn}':'{arn}:prod'",
               "--filter=Type=lambda_function_event_invoke_config;Name=maximum_event_age_in_seconds;Value=600:300",
               f"--filter=Type=lambda_layer_version_permission;Name=layer_name;Value={layer}"],
        expected={"aws_lambda_alias": [blue["AliasArn"], alias["AliasArn"], other_blue["AliasArn"]], "aws_lambda_function_event_invoke_config": [arn, f"{arn}:prod"],
                  "aws_lambda_layer_version_permission": [f"{layer},2"]},
        discovery=[functions, aliases, other_aliases, configs, layers, versions, f"{versions}/3/policy"],
        reads=[f"{aliases}/prod", f"{aliases}/blue_prod", f"{other_aliases}/prod", read_config, f"{versions}/2/policy"],
    )
