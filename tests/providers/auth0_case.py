# SPDX-License-Identifier: Apache-2.0

from base64 import b64encode
from urllib.parse import parse_qs


def case(key):
    hostname = "auth0.fixture.test"
    client = "fixture-inventory"
    secret = "synthetic-auth0-qualification-secret"
    basic = b64encode(f"{client}:{secret}".encode()).decode()
    token = "synthetic-auth0-management-token"
    collection = "/api/v2/roles"
    roles = [
        {"id": f"rol_fixture00000000{i}", "name": name, "type": "tenant", "description": f"Fixture {name}"}
        for i, name in enumerate(("Readers", "Editors"), 1)
    ]
    details = {f"{collection}/{role['id']}": role for role in roles}

    def route(method, host, path, query, headers, body):
        if host != hostname:
            return None
        if method == "POST" and path == "/oauth/token":
            form = parse_qs(body.decode())
            if (headers.get("Authorization") == f"Basic {basic}"
                    and form.get("grant_type") == ["client_credentials"]
                    and form.get("audience") == [f"https://{hostname}/api/v2/"]):
                return 200, {"access_token": token, "token_type": "Bearer", "expires_in": 3600}
            return None
        if method != "GET" or headers.get("Authorization") != f"Bearer {token}":
            return None
        if path == collection and query.get("include_totals") == ["true"]:
            # The v3 offset pager requests an empty page to terminate.
            if query.get("page") in (["0"], ["1"], ["2"]):
                page = int(query["page"][0])
                return 200, {"roles": roles[page:page + 1], "start": page, "limit": 1, "total": len(roles)}
        if path in details:
            return 200, details[path]
        return None

    return {
        "args": [key, "--resources=auth0_role"],
        "env": {"AUTH0_DOMAIN": hostname, "AUTH0_CLIENT_ID": client, "AUTH0_CLIENT_SECRET": secret},
        "hosts": [hostname],
        "sensitive": [secret, basic, token],
        "expected": {"auth0_role": sorted(role["id"] for role in roles)},
        "discovery": [collection],
        "reads": list(details),
        "route": route,
    }
