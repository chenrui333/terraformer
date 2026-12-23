# SPDX-License-Identifier: Apache-2.0
"""Same-name account and zone rulesets, with a managed ruleset excluded."""
from cloudflare_case import ACCOUNT_ID, FOREIGN_ZONE, ZONE, ZONES, cloudflare_case, page


def case(key):
    account = f"/client/v4/accounts/{ACCOUNT_ID}/rulesets"
    zone = f"{ZONES}/{ZONE['id']}/rulesets"
    common = {
        "name": "Fixture rules",
        "description": "Fixture traffic policy",
        "phase": "http_request_firewall_custom",
        "version": "2",
        "last_updated": "2026-01-15T12:00:00Z",
    }
    custom = {**common, "id": "1" * 32, "kind": "custom"}
    entrypoint = {**common, "id": "2" * 32, "kind": "zone"}
    managed = {**common, "id": "3" * 32, "name": "Managed rules", "kind": "managed",
               "phase": "http_request_firewall_managed"}
    rule = {
        "action": "block",
        "description": "Block fixture requests",
        "enabled": True,
        "expression": "(ip.src eq 192.0.2.10)",
        "ref": "fixture_block",
    }
    # Only the detail API returns the rules. Refresh uses the bare ruleset ID
    # together with the scope seeded by discovery, not the composite import ID.
    details = {
        f"{account}/{custom['id']}": {**custom, "rules": [{**rule, "id": "4" * 32}]},
        f"{zone}/{entrypoint['id']}": {**entrypoint, "rules": [{**rule, "id": "5" * 32}]},
    }

    def get(path, query):
        if path == ZONES:
            return page(query, 50, FOREIGN_ZONE, ZONE)
        if path == account:
            if query == {"page": ["1"], "per_page": ["50"]}:
                return {"result": [managed], "result_info": {"cursors": {"after": "next-ruleset"}}}
            if query == {"cursor": ["next-ruleset"], "per_page": ["50"]}:
                return {"result": [custom], "result_info": {"cursors": {}}}
        if path == zone:
            return page(query, 50, entrypoint)
        # A 404 would silently drop this resource during refresh, hiding a
        # regression in discovery's managed-ruleset exclusion.
        if path == f"{account}/{managed['id']}" and not query:
            return {"result": {**managed, "rules": []}}
        if path in details and not query:
            return {"result": details[path]}
        return None

    return cloudflare_case(
        key, "ruleset", {"cloudflare_ruleset": [custom["id"], entrypoint["id"]]},
        [account, ZONES, zone], list(details), get, account=True,
    )
