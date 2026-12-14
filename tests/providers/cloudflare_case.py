# SPDX-License-Identifier: Apache-2.0


def case(key):
    hostname = "api.cloudflare.com"
    token = "synthetic-cloudflare-qualification-token"
    zones = "/client/v4/zones"
    zone = {
        "id": "a" * 32,
        "account": {"id": "b" * 32, "name": "Fixture account"},
        "name": "example.test",
        "type": "full",
        "status": "active",
        "paused": False,
        "name_servers": ["ada.ns.cloudflare.com", "bob.ns.cloudflare.com"],
    }
    zone_path = f"{zones}/{zone['id']}"
    dns = f"{zone_path}/dns_records"
    record = {
        "id": "c" * 32,
        "name": "www.example.test",
        "type": "A",
        "content": "192.0.2.10",
        "ttl": 300,
        "proxied": False,
        "proxiable": True,
        "settings": {},
        "tags": [],
    }
    details = {zone_path: zone, f"{dns}/{record['id']}": record}
    collections = {zones: (50, zone), dns: (100, record)}

    def route(method, host, path, query, headers, body):
        if method != "GET" or host != hostname or headers.get("Authorization") != f"Bearer {token}":
            return None
        response = {"success": True, "errors": [], "messages": []}
        if path in details:
            return 200, {**response, "result": details[path]}
        if path not in collections:
            return None
        size, item = collections[path]
        if query != {"page": ["1"], "per_page": [str(size)]}:
            return None
        return 200, {
            **response,
            "result": [item],
            "result_info": {"page": 1, "per_page": size, "count": 1, "total_count": 1, "total_pages": 1},
        }

    return {
        "args": ["cloudflare", "--resources=dns"],
        "env": {"CLOUDFLARE_API_TOKEN": token},
        "hosts": [hostname],
        "sensitive": [token],
        "expected": {"cloudflare_zone": [zone["id"]], "cloudflare_dns_record": [record["id"]]},
        "discovery": list(collections),
        "reads": list(details),
        "route": route,
    }
