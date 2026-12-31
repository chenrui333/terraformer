# SPDX-License-Identifier: Apache-2.0
"""HTTP, WebSocket and quick-create APIs. Two of them have a stage named prod."""
from aws_api import ACCOUNT, REGION, adoptable, api_case


STATIC_HEADER = "Basic Zml4dHVyZTpnYXRld2F5LXBhc3N3b3Jk"


def case(key):
    http, chat, quick = "http000001", "chat000001", "quick00001"
    functions = f"arn:aws:lambda:{REGION}:{ACCOUNT}:function"
    invoke = f"arn:aws:apigateway:{REGION}:lambda:path/2015-03-31/functions/{functions}"
    tags = {"Environment": "fixture"}

    def api(ident, name, protocol, **extra):
        return {"apiId": ident, "name": name, "protocolType": protocol, "createdDate": "2024-01-01T00:00:00Z",
                "apiEndpoint": f"https://{ident}.execute-api.{REGION}.amazonaws.com", "ipAddressType": "ipv4",
                "apiKeySelectionExpression": "$request.header.x-api-key", "disableExecuteApiEndpoint": False,
                "routeSelectionExpression": "$request.method $request.path", "tags": tags, **extra}

    apis = [
        api(http, "pets", "HTTP", description="Pets", version="v1", corsConfiguration={
            "allowCredentials": False, "allowHeaders": ["authorization"], "allowMethods": ["GET", "POST"],
            "allowOrigins": ["https://example.test"], "exposeHeaders": [], "maxAge": 300}),
        api(chat, "chat", "WEBSOCKET", routeSelectionExpression="${request.body.action}"),
        # Quick create makes the route, integration and stage below.
        api(quick, "quick", "HTTP"),
    ]
    limits = {"detailedMetricsEnabled": True, "throttlingBurstLimit": 20, "throttlingRateLimit": 10.5}
    children = {
        (http, "stages"): [
            {"stageName": "prod", "deploymentId": "manual1", "autoDeploy": False, "tags": tags,
             "stageVariables": {"upstream": "pets.example.test"}, "defaultRouteSettings": limits,
             "routeSettings": {"GET /pets/{id}": {"detailedMetricsEnabled": False, "throttlingBurstLimit": 2, "throttlingRateLimit": 1.0}},
             "accessLogSettings": {"destinationArn": f"arn:aws:logs:{REGION}:{ACCOUNT}:log-group:gateway",
                                   "format": '{"id":"$context.requestId","path":"${context.path}"}'}},
            {"stageName": "$default", "deploymentId": "auto001", "autoDeploy": True, "stageVariables": {}, "routeSettings": {},
             "defaultRouteSettings": {"detailedMetricsEnabled": False}},
        ],
        (http, "routes"): [
            {"routeId": "getpet1", "routeKey": "GET /pets/{id}", "target": "integrations/lambda1", "apiKeyRequired": False,
             "authorizationType": "JWT", "authorizerId": "jwt0001", "authorizationScopes": ["pets:read"]},
            {"routeId": "private1", "routeKey": "ANY /private/{proxy+}", "target": "integrations/links01", "apiKeyRequired": False,
             "authorizationType": "CUSTOM", "authorizerId": "lambda9"},
        ],
        (http, "integrations"): [
            {"integrationId": "lambda1", "integrationType": "AWS_PROXY", "integrationUri": f"{functions}:pets",
             "integrationMethod": "POST", "payloadFormatVersion": "2.0", "connectionType": "INTERNET", "timeoutInMillis": 30000},
            {"integrationId": "links01", "integrationType": "HTTP_PROXY", "integrationMethod": "ANY",
             "integrationUri": f"arn:aws:elasticloadbalancing:{REGION}:{ACCOUNT}:listener/app/api/0123456789abcdef/0123456789abcdef",
             "connectionType": "VPC_LINK", "connectionId": "link01", "payloadFormatVersion": "1.0", "timeoutInMillis": 5000,
             "requestParameters": {"overwrite:path": "/v2/${request.path.proxy}",
                                   "append:header.Authorization": "$request.header.X-Original-Authorization"},
             "responseParameters": {"200": {"overwrite:header.Cache-Control": "no-store"}},
             "tlsConfig": {"serverNameToVerify": "internal.example.test"}},
            # A literal credential in a mapped header is never published.
            {"integrationId": "static1", "integrationType": "HTTP_PROXY", "integrationMethod": "GET",
             "integrationUri": "https://example.test/", "connectionType": "INTERNET", "payloadFormatVersion": "1.0",
             "timeoutInMillis": 30000, "requestParameters": {"overwrite:header.Authorization": STATIC_HEADER}},
        ],
        (http, "authorizers"): [
            {"authorizerId": "jwt0001", "authorizerType": "JWT", "name": "users", "identitySource": ["$request.header.Authorization"],
             "jwtConfiguration": {"audience": ["pets"], "issuer": "https://login.example.test/"}},
            {"authorizerId": "lambda9", "authorizerType": "REQUEST", "name": "edge", "authorizerPayloadFormatVersion": "2.0",
             "authorizerUri": f"{invoke}:edge/invocations", "authorizerResultTtlInSeconds": 0, "enableSimpleResponses": True,
             "identitySource": []},
        ],
        # Auto-deploy creates and retires its own deployments.
        (http, "deployments"): [{"deploymentId": "auto001", "autoDeployed": True, "deploymentStatus": "DEPLOYED"},
                                {"deploymentId": "manual1", "autoDeployed": False, "description": "Release 1",
                                 "deploymentStatus": "DEPLOYED"}],
        (chat, "stages"): [{"stageName": "prod", "deploymentId": "manual2", "defaultRouteSettings": {
            "dataTraceEnabled": False, "loggingLevel": "INFO", **limits}, "routeSettings": {}, "stageVariables": {}}],
        (chat, "routes"): [{"routeId": "connect", "routeKey": "$connect", "target": "integrations/chat001",
                            "apiKeyRequired": True, "authorizationType": "AWS_IAM", "operationName": "Connect",
                            "requestParameters": {"route.request.querystring.room": {"required": True}}}],
        (chat, "integrations"): [{"integrationId": "chat001", "integrationType": "AWS", "integrationMethod": "POST",
                                  "integrationUri": f"{invoke}:chat/invocations", "connectionType": "INTERNET",
                                  "contentHandlingStrategy": "CONVERT_TO_TEXT", "passthroughBehavior": "WHEN_NO_TEMPLATES",
                                  "payloadFormatVersion": "1.0", "timeoutInMillis": 29000, "templateSelectionExpression": "\\$default",
                                  "integrationResponseSelectionExpression": "${integration.response.statuscode}",
                                  "requestTemplates": {"$default": "{\"room\": \"$context.connectionId\"}"}}],
        (chat, "authorizers"): [], (chat, "deployments"): [], (chat, "models"): [],
        (quick, "stages"): [{"stageName": "$default", "apiGatewayManaged": True, "autoDeploy": True}],
        (quick, "routes"): [{"routeId": "managed", "routeKey": "$default", "apiGatewayManaged": True}],
        (quick, "integrations"): [{"integrationId": "managed", "integrationType": "HTTP_PROXY", "apiGatewayManaged": True}],
        (quick, "authorizers"): [], (quick, "deployments"): [],
    }
    names = {"stages": "stageName", "routes": "routeId", "integrations": "integrationId", "authorizers": "authorizerId",
             "deployments": "deploymentId"}
    base = "/v2/apis"
    get = {f"{base}/{entry['apiId']}": entry for entry in apis}
    lists = {base: apis, "/v2/vpclinks": [], "/v2/domainnames": [],
             f"{base}/{chat}/routes/connect/routeresponses": [],
             f"{base}/{chat}/integrations/chat001/integrationresponses": []}
    for (parent, kind), entries in children.items():
        lists[f"{base}/{parent}/{kind}"] = entries
        for entry in entries:
            if not entry.get("apiGatewayManaged"):
                get[f"{base}/{parent}/{kind}/{entry[names[kind]]}"] = entry

    def handle(method, host, path, query, body):
        if method != "GET" or body:
            return None
        if path in lists:
            entries = lists[path]
            if len(entries) < 2 and not query:
                return 200, {"items": entries}
            if not query:
                return 200, {"items": entries[:1], "nextToken": "more"}
            if len(entries) > 1 and query == {"nextToken": ["more"]}:
                return 200, {"items": entries[1:]}
            return None
        if path in get and not query:
            return 200, get[path]
        return None

    def identity(kind, attrs):
        ident = attrs["id"]
        check = {
            "aws_apigatewayv2_api": lambda: attrs["tags"] == tags and (ident != http or (
                attrs["cors_configuration"][0]["max_age"] == 300 and attrs["version"] == "v1")),
            "aws_apigatewayv2_stage": lambda: attrs["name"] == ident and (ident != "prod" or attrs["api_id"] != http or (
                attrs["stage_variables"] == {"upstream": "pets.example.test"}
                and attrs["default_route_settings"][0]["throttling_rate_limit"] == 10.5
                and attrs["route_settings"][0]["throttling_burst_limit"] == 2)),
            "aws_apigatewayv2_route": lambda: ident != "getpet1" or (
                attrs["authorizer_id"] == "jwt0001" and attrs["authorization_scopes"] == ["pets:read"]
                and attrs["target"] == "integrations/lambda1"),
            "aws_apigatewayv2_integration": lambda: ident != "links01" or (
                attrs["request_parameters"]["overwrite:path"] == "/v2/${request.path.proxy}"
                and attrs["connection_id"] == "link01" and attrs["response_parameters"][0]["status_code"] == "200"
                and attrs["tls_config"][0]["server_name_to_verify"] == "internal.example.test"),
            "aws_apigatewayv2_authorizer": lambda: ident != "jwt0001" or (
                attrs["jwt_configuration"][0] == {"audience": ["pets"], "issuer": "https://login.example.test/"}),
            "aws_apigatewayv2_deployment": lambda: attrs["description"] == "Release 1",
        }[kind]
        if not check():
            raise RuntimeError(f"wrong refreshed settings: {kind} {ident}")
        return ident if kind == "aws_apigatewayv2_api" else f"{attrs['api_id']}/{ident}"

    fixture = api_case(
        key, "api_gatewayv2", "apigateway", handle,
        # Any filter runs the post-refresh cleanup, where stage IDs are bare names.
        flags=["--filter=Type=apigatewayv2_api;Name=tags.Environment;Value=fixture",
               "--filter=Type=apigatewayv2_stage;Name=name;Value=prod:'$default'",
               "--filter=Type=apigatewayv2_route;Name=api_id;Value=" + ":".join((http, chat, quick)),
               "--filter=Type=apigatewayv2_integration;Name=api_id;Value=" + ":".join((http, chat, quick)),
               "--filter=Type=apigatewayv2_authorizer;Name=api_id;Value=" + http,
               "--filter=Type=apigatewayv2_deployment;Name=api_id;Value=" + http],
        expected={
            "aws_apigatewayv2_api": [chat, http, quick],
            "aws_apigatewayv2_stage": [f"{chat}/prod", f"{http}/$default", f"{http}/prod"],
            "aws_apigatewayv2_route": [f"{chat}/connect", f"{http}/getpet1", f"{http}/private1"],
            "aws_apigatewayv2_integration": [f"{chat}/chat001", f"{http}/lambda1", f"{http}/links01"],
            "aws_apigatewayv2_authorizer": [f"{http}/jwt0001", f"{http}/lambda9"],
            "aws_apigatewayv2_deployment": [f"{http}/manual1"],
        },
        discovery=[base, *(f"{base}/{http}/{kind}" for kind in names), f"{base}/{quick}/routes"],
        reads=[f"{base}/{http}", f"{base}/{http}/stages/prod", f"{base}/{chat}/stages/prod", f"{base}/{http}/routes/getpet1",
               f"{base}/{http}/integrations/links01", f"{base}/{http}/authorizers/jwt0001"],
    )
    fixture["identity"] = identity
    fixture["sensitive"].append(STATIC_HEADER)
    fixture["deny_individually"] = [base, f"{base}/{http}/authorizers", f"{base}/{quick}/routes"]
    return adoptable(fixture, {"aws_apigatewayv2_api": [chat, http]})
