# SPDX-License-Identifier: Apache-2.0


def case(key):
    hostname = "myra.fixture.test"
    api_key = "synthetic-myra-qualification-key"
    secret = "synthetic-myra-qualification-secret"
    collection = "/domains"
    domain = {"id": 42, "name": "edge.example.test", "autoUpdate": True, "environment": "test",
              "template": "edge", "verified": True, "reversed": False}
    detail = f"{collection}/{domain['id']}"

    def route(method, host, path, query, headers, body):
        if method != "GET" or host != hostname or not headers.get("Authorization", "").startswith(f"MYRA {api_key}:"):
            return None
        if path == collection and query.get("page") == ["1"] and query.get("pageSize") == ["250"]:
            return 200, {"error": False, "pageSize": 250, "page": 1, "count": 1, "data": [domain]}
        if path == detail:
            return 200, {"error": False, "count": 1, "data": [domain]}
        return None

    return {
        "args": [key, "--resources=domain"],
        "env": {"MYRASEC_API_BASE_URL": f"https://{hostname}/%s", "MYRASEC_API_KEY": api_key,
                "MYRASEC_API_SECRET": secret},
        "hosts": [hostname],
        "sensitive": [api_key, secret],
        "expected": {"myrasec_domain": [str(domain["id"])]},
        "discovery": [collection],
        "reads": [detail],
        "route": route,
    }
