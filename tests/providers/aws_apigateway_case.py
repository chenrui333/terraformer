# SPDX-License-Identifier: Apache-2.0
"""One tagged REST API with its methods, plus shared API keys and usage plans."""
import json

from aws_api import ACCOUNT, REGION, adoptable, api_case


KEY_VALUE = "fixture-client-key-value-0001"
STAGE_PASSWORD = "fixture-stage-database-password"
STATIC_HEADER = "fixture-static-upstream-token"


def case(key):
    api = "petstore01"
    base = f"/restapis/{api}"
    pets, pet = "res0pets", "res1item"
    role = f"arn:aws:iam::{ACCOUNT}:role/gateway"
    account = f"arn:aws:apigateway:{REGION}"
    functions = f"{account}:lambda:path/2015-03-31/functions/arn:aws:lambda:{REGION}:{ACCOUNT}:function"
    template = "#set($id = $input.params('petId'))\n{\"id\": \"$id\", \"stage\": \"${context.stage}\"}"
    policy = {"Version": "2012-10-17", "Statement": [{
        "Effect": "Allow", "Principal": "*", "Action": "execute-api:Invoke", "Resource": "*",
        "Condition": {"StringEquals": {"aws:PrincipalTag/team": "${aws:SourceAccount}"}}}]}
    tags = {"Environment": "fixture"}
    rest = {"id": api, "name": "petstore", "apiStatus": "AVAILABLE", "createdDate": 1700000000, "apiKeySource": "HEADER", "tags": tags,
            "endpointConfiguration": {"types": ["REGIONAL"], "ipAddressType": "ipv4"},
            "binaryMediaTypes": ["application/octet-stream"], "minimumCompressionSize": 1024,
            # The service returns the document with its quotes escaped.
            "policy": json.dumps(json.dumps(policy))[1:-1], "disableExecuteApiEndpoint": False,
            "rootResourceId": "rootres00", "securityPolicy": "TLS_1_2"}
    proxy = {"httpMethod": "GET", "authorizationType": "CUSTOM", "authorizerId": "authreq1", "apiKeyRequired": True,
             "requestParameters": {"method.request.path.petId": True, "method.request.header.X-Trace": False},
             "requestModels": {"application/json": "Empty"}, "operationName": "GetPet",
             "methodResponses": {"200": {"statusCode": "200", "responseModels": {"application/json": "Empty"},
                                         "responseParameters": {"method.response.header.Cache-Control": False}}},
             "methodIntegration": {
                 "type": "HTTP", "httpMethod": "POST", "uri": "https://${stageVariables.upstream}/pets/{petId}",
                 "connectionType": "INTERNET", "credentials": role, "passthroughBehavior": "WHEN_NO_TEMPLATES",
                 "requestParameters": {"integration.request.path.petId": "method.request.path.petId",
                                       "integration.request.header.Authorization": "method.request.header.Authorization"},
                 "requestTemplates": {"application/json": template}, "timeoutInMillis": 15000,
                 "cacheNamespace": pet, "cacheKeyParameters": ["method.request.path.petId"],
                 "responseTransferMode": "BUFFERED",
                 "integrationResponses": {"200": {"statusCode": "200", "responseTemplates": {"application/json": "$input.json('$')"},
                                                  "responseParameters": {"method.response.header.Cache-Control": "'no-store'"}}}}}
    options = {"httpMethod": "OPTIONS", "authorizationType": "NONE", "apiKeyRequired": False, "methodIntegration": {
        "type": "MOCK", "passthroughBehavior": "WHEN_NO_MATCH", "timeoutInMillis": 29000, "cacheNamespace": pets,
        "cacheKeyParameters": [], "requestTemplates": {"application/json": "{\"statusCode\": 200}"}}}
    # A literal header credential cannot be published. Its method still can.
    static = {"httpMethod": "POST", "authorizationType": "AWS_IAM", "apiKeyRequired": False, "methodIntegration": {
        "type": "HTTP_PROXY", "httpMethod": "POST", "uri": "https://example.test/pets", "timeoutInMillis": 29000,
        "passthroughBehavior": "WHEN_NO_MATCH", "cacheNamespace": pets,
        "requestParameters": {"integration.request.header.X-Upstream-Token": f"'{STATIC_HEADER}'"}}}
    resources = [
        {"id": "rootres00", "path": "/"},
        {"id": pets, "parentId": "rootres00", "pathPart": "pets", "path": "/pets",
         "resourceMethods": {"OPTIONS": options, "POST": static}},
        {"id": pet, "parentId": pets, "pathPart": "{petId}", "path": "/pets/{petId}", "resourceMethods": {"GET": proxy}},
    ]
    prod = {"stageName": "prod", "deploymentId": "deploy01", "description": "Production", "cacheClusterEnabled": False,
            "cacheClusterStatus": "NOT_AVAILABLE", "tracingEnabled": True, "tags": tags,
            "variables": {"upstream": "pets.example.test", "tokenUrl": "https://login.example.test/oauth"},
            "accessLogSettings": {"destinationArn": f"arn:aws:logs:{REGION}:{ACCOUNT}:log-group:gateway",
                                  "format": '{"id":"$context.requestId","path":"${context.path}"}'},
            "canarySettings": {"percentTraffic": 12.5, "deploymentId": "deploy02", "useStageCache": False,
                               "stageVariableOverrides": {"upstream": "canary.example.test"}}}
    legacy = {"stageName": "legacy", "deploymentId": "deploy00", "variables": {"dbPassword": STAGE_PASSWORD}}
    # A request authorizer without caching has no identity source.
    request = {"id": "authreq1", "name": "edge", "type": "REQUEST", "authorizerCredentials": role,
               "authorizerUri": f"{functions}:authorize/invocations", "authorizerResultTtlInSeconds": 0}
    cognito = {"id": "authcog1", "name": "users", "type": "COGNITO_USER_POOLS", "identitySource": "method.request.header.Authorization",
               "providerARNs": [f"arn:aws:cognito-idp:{REGION}:{ACCOUNT}:userpool/{REGION}_Fixture01"], "authorizerResultTtlInSeconds": 300}
    # Usage plan names are not unique.
    metered = {"id": "plan01", "name": "partners", "description": "Metered", "tags": tags,
               "apiStages": [{"apiId": api, "stage": "prod", "throttle": {"/pets/GET": {"burstLimit": 5, "rateLimit": 2.5}}}],
               "quota": {"limit": 1000, "offset": 0, "period": "MONTH"}, "throttle": {"burstLimit": 20, "rateLimit": 10.0}}
    unlimited = {"id": "plan02", "name": "partners"}
    client = {"id": "client0001", "name": "client", "enabled": True, "createdDate": 1700000000, "lastUpdatedDate": 1700000000}
    member = {"id": client["id"], "name": "client", "type": "API_KEY"}

    get = {
        base: rest,
        f"{base}/stages": {"item": [legacy, prod]},
        f"{base}/stages/prod": prod,
        f"{base}/stages/legacy": legacy,
        f"{base}/authorizers/authreq1": request,
        f"{base}/authorizers/authcog1": cognito,
        f"{base}/models": {}, f"{base}/gatewayresponses": {"item": [
            {"responseType": "DEFAULT_4XX", "defaultResponse": True}]},
        f"{base}/documentation/parts": {}, f"{base}/documentation/versions": {}, f"{base}/requestvalidators": {},
        "/account": {}, "/clientcertificates": {}, "/domainnames": {}, "/vpclinks": {},
        "/usageplans/plan01": metered, "/usageplans/plan02": unlimited,
    }
    for plan in ("plan01", "plan02"):
        get[f"/usageplans/{plan}/keys"] = {"item": [member]}
        get[f"/usageplans/{plan}/keys/{client['id']}"] = {**member, "value": KEY_VALUE}
    for resource in resources:
        path = f"{base}/resources/{resource['id']}"
        get[path] = resource
        for verb, method in resource.get("resourceMethods", {}).items():
            integration = method["methodIntegration"]
            get[f"{path}/methods/{verb}"] = method
            get[f"{path}/methods/{verb}/integration"] = integration
            for status, response in method.get("methodResponses", {}).items():
                get[f"{path}/methods/{verb}/responses/{status}"] = response
            for status, response in integration.get("integrationResponses", {}).items():
                get[f"{path}/methods/{verb}/integration/responses/{status}"] = response
    pages = {
        # The other team's API is filtered before any of its children is read.
        "/restapis": [{"id": "foreign001", "name": "petstore", "tags": {"Environment": "other"}}, rest],
        f"{base}/authorizers": [request, cognito],
        "/usageplans": [metered, unlimited],
    }

    def handle(method, host, path, query, body):
        if method != "GET" or body:
            return None
        if path == f"{base}/resources":
            if not query:  # the provider locates the root resource
                return 200, {"item": [{k: v for k, v in r.items() if k != "resourceMethods"} for r in resources]}
            if query == {"embed": ["methods"], "limit": ["500"]}:
                return 200, {"item": resources[:2], "position": "more"}
            if query == {"embed": ["methods"], "limit": ["500"], "position": ["more"]}:
                return 200, {"item": resources[2:]}
            return None
        if path in pages:
            if not query:
                return 200, {"item": pages[path][:1], "position": "more"}
            if query == {"position": ["more"]}:
                return 200, {"item": pages[path][1:]}
            return None
        if path == "/apikeys" and query in ({}, {"includeValues": ["false"]}):
            return 200, {"item": [client]}
        if path == f"/apikeys/{client['id']}" and query == {"includeValue": ["true"]}:
            return 200, {**client, "value": KEY_VALUE}
        if not query and path in get:
            return 200, get[path]
        return None

    def identity(kind, attrs):
        check = {
            "aws_api_gateway_rest_api": lambda: (
                attrs["tags"] == tags and json.loads(attrs["policy"]) == policy and attrs["minimum_compression_size"] == "1024"
                and attrs["endpoint_configuration"][0]["types"] == ["REGIONAL"] and attrs["root_resource_id"] == "rootres00"),
            "aws_api_gateway_resource": lambda: attrs["rest_api_id"] == api and attrs["parent_id"] != "",
            "aws_api_gateway_method": lambda: attrs["http_method"] != "GET" or (
                attrs["authorizer_id"] == "authreq1" and attrs["api_key_required"] is True
                and attrs["request_parameters"] == proxy["requestParameters"]),
            "aws_api_gateway_integration": lambda: attrs["http_method"] != "GET" or (
                attrs["uri"] == proxy["methodIntegration"]["uri"] and attrs["integration_http_method"] == "POST"
                and attrs["request_templates"] == {"application/json": template} and attrs["timeout_milliseconds"] == 15000
                and attrs["request_parameters"] == proxy["methodIntegration"]["requestParameters"]),
            "aws_api_gateway_stage": lambda: (
                attrs["variables"] == prod["variables"] and attrs["deployment_id"] == "deploy01"
                and attrs["canary_settings"][0]["percent_traffic"] == 12.5 and attrs["xray_tracing_enabled"] is True),
            "aws_api_gateway_authorizer": lambda: attrs["id"] == "authcog1" or (
                not attrs["identity_source"] and attrs["authorizer_result_ttl_in_seconds"] == 0),
            "aws_api_gateway_usage_plan": lambda: attrs["id"] == "plan02" or (
                attrs["quota_settings"][0]["limit"] == 1000 and attrs["api_stages"][0]["throttle"][0]["path"] == "/pets/GET"),
            "aws_api_gateway_api_key": lambda: attrs["value"] is None,
            "aws_api_gateway_usage_plan_key": lambda: attrs["value"] is None and attrs["key_id"] == client["id"],
        }.get(kind)
        if check and not check():
            raise RuntimeError(f"wrong refreshed settings: {kind} {attrs['id']}")
        if kind == "aws_api_gateway_usage_plan_key":
            return f"{attrs['usage_plan_id']}/{attrs['id']}"
        return attrs["id"]

    fixture = api_case(
        key, "api_gateway", "apigateway", handle,
        flags=["--filter=Type=api_gateway_rest_api;Name=tags.Environment;Value=fixture"],
        expected={
            "aws_api_gateway_rest_api": [api],
            "aws_api_gateway_resource": [pets, pet],
            "aws_api_gateway_method": [f"agm-{api}-{pets}-OPTIONS", f"agm-{api}-{pets}-POST", f"agm-{api}-{pet}-GET"],
            "aws_api_gateway_method_response": [f"agmr-{api}-{pet}-GET-200"],
            "aws_api_gateway_integration": [f"agi-{api}-{pets}-OPTIONS", f"agi-{api}-{pet}-GET"],
            "aws_api_gateway_integration_response": [f"agir-{api}-{pet}-GET-200"],
            "aws_api_gateway_stage": [f"ags-{api}-prod"],
            "aws_api_gateway_authorizer": ["authcog1", "authreq1"],
            "aws_api_gateway_usage_plan": ["plan01", "plan02"],
            "aws_api_gateway_usage_plan_key": ["plan01/client0001", "plan02/client0001"],
            "aws_api_gateway_api_key": [client["id"]],
        },
        discovery=["/restapis", f"{base}/stages", f"{base}/resources", f"{base}/authorizers", "/usageplans", "/apikeys"],
        reads=[base, f"{base}/stages/prod", f"{base}/authorizers/authcog1", f"{base}/resources/{pet}/methods/GET",
               f"{base}/resources/{pet}/methods/GET/integration", "/usageplans/plan01"],
    )
    fixture["identity"] = identity
    fixture["sensitive"] += [KEY_VALUE, STAGE_PASSWORD, STATIC_HEADER]
    fixture["deny_individually"] = ["/restapis", f"{base}/authorizers", "/usageplans/plan02/keys", "/domainnames"]
    fixture["discovery"] += ["/usageplans/plan02/keys", "/domainnames"]
    return adoptable(fixture, {"aws_api_gateway_rest_api": [api]})
