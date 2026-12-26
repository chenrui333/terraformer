# SPDX-License-Identifier: Apache-2.0


ACCOUNT_ID = "b" * 32
ZONES = "/client/v4/zones"
ZONE = {
    "id": "a" * 32,
    "account": {"id": ACCOUNT_ID, "name": "Fixture account"},
    "name": "example.test",
    "type": "full",
    "status": "active",
    "paused": False,
    "name_servers": ["ada.ns.cloudflare.com", "bob.ns.cloudflare.com"],
}


FOREIGN_ZONE = {**ZONE, "id": "f" * 32, "name": "foreign.example.test", "account": {"id": "e" * 32, "name": "Other"}}


def page(query, size, *items):
    if query != {"page": ["1"], "per_page": [str(size)]}:
        return None
    return {
        "result": list(items),
        "result_info": {"page": 1, "per_page": size, "count": len(items), "total_count": len(items), "total_pages": 1},
    }


def cloudflare_case(key, service, expected, discovery, reads, get, *, account=False):
    hostname = "api.cloudflare.com"
    token = "synthetic-cloudflare-qualification-token"
    env = {"CLOUDFLARE_API_TOKEN": token}
    if account:
        env["CLOUDFLARE_ACCOUNT_ID"] = ACCOUNT_ID

    def route(method, host, path, query, headers, body):
        if method != "GET" or host != hostname or headers.get("Authorization") != f"Bearer {token}":
            return None
        response = get(path, query)
        if response is None:
            return None
        return 200, {"success": True, "errors": [], "messages": [], **response}

    return {
        "args": [key, f"--resources={service}"],
        "env": env,
        "hosts": [hostname],
        "sensitive": [token],
        "expected": expected,
        "discovery": discovery,
        "reads": reads,
        "route": route,
    }


def case(key):
    zone_path = f"{ZONES}/{ZONE['id']}"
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
    # The provider declares the flags of a CAA record without a type.
    issuer = {
        **record,
        "id": "d" * 32,
        "name": "example.test",
        "type": "CAA",
        "content": '128 issue "ca.example.test"',
        "data": {"flags": 128, "tag": "issue", "value": "ca.example.test"},
        "proxiable": False,
    }
    details = {zone_path: ZONE, f"{dns}/{record['id']}": record, f"{dns}/{issuer['id']}": issuer}

    def get(path, query):
        if path in details:
            return {"result": details[path]}
        if path == ZONES:
            return page(query, 50, FOREIGN_ZONE, ZONE)
        if path == dns:
            return page(query, 100, record, issuer)
        return None

    return cloudflare_case(
        key, "dns", {"cloudflare_zone": [ZONE["id"]], "cloudflare_dns_record": [record["id"], issuer["id"]]},
        [ZONES, dns], list(details), get, account=True,
    )
