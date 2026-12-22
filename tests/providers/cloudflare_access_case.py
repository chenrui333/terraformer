# SPDX-License-Identifier: Apache-2.0
"""Reusable Access groups and policies, including selectors without arguments."""
from cloudflare_case import ACCOUNT_ID, ZONE, ZONES, cloudflare_case, page
from strict import strict


def case(key):
    account = f"/client/v4/accounts/{ACCOUNT_ID}"
    zone = f"{ZONES}/{ZONE['id']}"
    moment = "2026-02-03T04:05:06Z"
    # The token can read this zone, but the selected account does not own it.
    foreign = {**ZONE, "id": "f" * 32, "name": "foreign.example.test", "account": {"id": "e" * 32, "name": "Other"}}
    staff = {
        "id": "10000000-0000-4000-8000-000000000001", "name": "Staff", "created_at": moment, "updated_at": moment,
        "include": [{"email_domain": {"domain": "example.test"}}, {"ip": {"ip": "192.0.2.0/24"}}],
        "exclude": [{"email": {"email": "former@example.test"}}], "require": [],
    }
    services = {
        "id": "10000000-0000-4000-8000-000000000002", "name": "Services", "created_at": moment, "updated_at": moment,
        "include": [{"any_valid_service_token": {}}], "exclude": [], "require": [{"geo": {"country_code": "US"}}],
    }
    zoned = {
        "id": "10000000-0000-4000-8000-000000000003", "name": "Zone visitors", "created_at": moment, "updated_at": moment,
        "include": [{"everyone": {}}], "exclude": [], "require": [],
    }
    allow = {
        "id": "20000000-0000-4000-8000-000000000001", "name": "Allow staff", "decision": "allow", "reusable": True,
        "session_duration": "12h", "created_at": moment, "updated_at": moment, "app_count": 1,
        "include": [{"group": {"id": staff["id"]}}], "exclude": [], "require": [{"auth_method": {"auth_method": "mfa"}}],
    }
    block = {
        "id": "20000000-0000-4000-8000-000000000002", "name": "Block everyone", "decision": "deny", "reusable": True,
        "session_duration": "24h", "created_at": moment, "updated_at": moment, "app_count": 0,
        "include": [{"everyone": {}}], "exclude": [], "require": [],
    }
    empty = ["apps", "identity_providers", "certificates", "service_tokens"]
    lists = {f"{scope}/access/{name}": [] for scope in (account, zone) for name in empty}
    lists.update({
        ZONES: [foreign, ZONE],
        f"{account}/access/groups": [staff, services],
        f"{zone}/access/groups": [zoned],
        f"{account}/access/policies": [allow, block],
        f"{account}/access/custom_pages": [],
        f"{account}/access/tags": [],
        f"{account}/infrastructure/targets": [],
    })
    details = {f"{account}/access/groups/{group['id']}": group for group in (staff, services)}
    details[f"{zone}/access/groups/{zoned['id']}"] = zoned
    details.update({f"{account}/access/policies/{policy['id']}": policy for policy in (allow, block)})

    def get(path, query):
        if path in details and not query:
            return {"result": details[path]}
        items = lists.get(path)
        if items is None:
            return None
        if len(items) < 2 or path == ZONES:
            return page(query, 50, *items)
        for number in (1, 2):
            if query == {"page": [str(number)], "per_page": ["50"]}:
                return {"result": [items[number - 1]], "result_info": {
                    "page": number, "per_page": 50, "count": 1, "total_count": 2, "total_pages": 2}}
        return None

    def identity(kind, attrs):
        rule = attrs["include"][0]
        checks = {
            staff["id"]: lambda: (rule["email_domain"], attrs["account_id"]) == ({"domain": "example.test"}, ACCOUNT_ID),
            services["id"]: lambda: rule["any_valid_service_token"] == {},
            zoned["id"]: lambda: (rule["everyone"], attrs["zone_id"], attrs["account_id"]) == ({}, ZONE["id"], None),
            allow["id"]: lambda: (rule["group"], attrs["decision"], attrs["session_duration"]) == (
                {"id": staff["id"]}, "allow", "12h"),
            block["id"]: lambda: (rule["everyone"], attrs["decision"]) == ({}, "deny"),
        }
        if not checks[attrs["id"]]():
            raise RuntimeError(f"incorrect {kind} after refresh: {attrs}")
        return attrs["id"]

    # Accounts without the infrastructure add-on legitimately refuse its list.
    required = [path for path in lists if not path.endswith("/infrastructure/targets")]
    config = cloudflare_case(key, "access", {
        "cloudflare_zero_trust_access_group": [staff["id"], services["id"], zoned["id"]],
        "cloudflare_zero_trust_access_policy": [allow["id"], block["id"]],
    }, required, list(details), get, account=True)
    return strict({**config, "identity": identity}, individually=required)
