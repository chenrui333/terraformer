# SPDX-License-Identifier: Apache-2.0

from urllib.parse import urlencode


def case(key):
    org = "terraformer-fixture"
    domain = "okta.com"
    hostname = f"{org}.{domain}"
    token = "synthetic-okta-qualification-token-only"
    collection = "/api/v1/groups"
    group_filter = 'type eq "OKTA_GROUP"'
    groups = [
        {
            "id": f"00gfixture000000000{i}",
            "type": "OKTA_GROUP",
            "objectClass": ["okta:user_group"],
            "profile": {"name": name, "description": f"Fixture {name}"},
        }
        for i, name in enumerate(("Editors", "Readers"), 1)
    ]
    details = {f"{collection}/{g['id']}": g for g in groups}
    cursor = groups[0]["id"]
    next_query = urlencode({"filter": group_filter, "after": cursor})

    def route(method, host, path, query, headers, body):
        if method != "GET" or host != hostname or headers.get("Authorization") != f"SSWS {token}":
            return None
        if path == "/api/v1/users/me":
            return 200, {
                "id": "00ufixture0000000001",
                "status": "ACTIVE",
                "profile": {"login": "operator@example.test", "email": "operator@example.test"},
            }
        if path == collection and query.get("filter") == [group_filter]:
            if "after" not in query:
                link = f'<https://{hostname}{collection}?{next_query}>; rel="next"'
                return 200, groups[:1], {"Link": link}
            if query["after"] == [cursor]:
                return 200, groups[1:]
        if path in details:
            return 200, details[path]
        return None

    return {
        "args": ["okta", "--resources=okta_group"],
        "env": {"OKTA_ORG_NAME": org, "OKTA_BASE_URL": domain, "OKTA_API_TOKEN": token},
        "hosts": [hostname],
        "sensitive": [token],
        "expected": {"okta_group": sorted(g["id"] for g in groups)},
        "discovery": [collection],
        "reads": list(details),
        "route": route,
    }
