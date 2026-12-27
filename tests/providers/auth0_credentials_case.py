# SPDX-License-Identifier: Apache-2.0
"""A signing secret is left out, and streams that hold a credential are skipped."""
from urllib.parse import parse_qs


def case(key):
    hostname = "auth0.fixture.test"
    secret = "synthetic-auth0-qualification-secret"
    token = "synthetic-auth0-management-token"
    signing = "synthetic-auth0-signing-secret"
    sink = "synthetic-auth0-datadog-key"
    apis = "/api/v2/resource-servers"
    streams = "/api/v2/log-streams"
    api = {"id": "69a006b6f39293776f28ab5d", "name": "Orders", "identifier": "https://orders.example.test",
           "allow_offline_access": False, "skip_consent_for_verifiable_first_party_clients": True,
           "token_lifetime": 7200, "token_lifetime_for_web": 3600, "signing_alg": "HS256",
           "signing_secret": signing, "enforce_policies": False}
    plain = {"id": "lst_0000000000000001", "name": "events", "type": "http", "status": "active", "isPriority": False,
             "sink": {"httpContentFormat": "JSONLINES", "httpContentType": "application/json",
                      "httpEndpoint": "https://logs.example.test/events"}}
    keyed = {"id": "lst_0000000000000002", "name": "metrics", "type": "datadog", "status": "active", "isPriority": False,
             "sink": {"datadogApiKey": sink, "datadogRegion": "us"}}
    header = "synthetic-auth0-header-key"
    signed = {**plain, "id": "lst_0000000000000003", "name": "partner", "sink": {
        **plain["sink"], "httpCustomHeaders": [{"header": "X-Api-Key", "value": header}]}}
    private = {f"{streams}/{stream['id']}": stream for stream in (keyed, signed)}
    details = {f"{apis}/{api['id']}": api, f"{streams}/{plain['id']}": plain}

    def route(method, host, path, query, headers, body):
        if host != hostname:
            return None
        if method == "POST" and path == "/oauth/token":
            if parse_qs(body.decode()).get("grant_type") != ["client_credentials"]:
                return None
            return 200, {"access_token": token, "token_type": "Bearer", "expires_in": 3600}
        if method != "GET" or headers.get("Authorization") != f"Bearer {token}":
            return None
        if path == apis:
            # The v3 offset pager requests an empty page to terminate.
            found = [api] if query.get("page", ["0"]) == ["0"] else []
            return 200, {"resource_servers": found, "start": 1 - len(found), "limit": 1, "total": 1}
        if path == streams:
            return 200, [plain, keyed, signed]
        if path in private:
            return 200, private[path]
        if path in details:
            return 200, details[path]
        return None

    return {
        "args": [key, "--resources=auth0_resource_server,auth0_log_stream"],
        "env": {"AUTH0_DOMAIN": hostname, "AUTH0_CLIENT_ID": "fixture-inventory", "AUTH0_CLIENT_SECRET": secret},
        "hosts": [hostname],
        "sensitive": [secret, token, signing, sink, header],
        "expected": {"auth0_log_stream": [plain["id"]], "auth0_resource_server": [api["id"]]},
        "discovery": [apis, streams],
        "reads": list(details),
        "route": route,
    }
