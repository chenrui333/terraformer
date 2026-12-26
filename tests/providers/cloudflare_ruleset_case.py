# SPDX-License-Identifier: Apache-2.0
"""Same-name account and zone rulesets, with a managed ruleset excluded.

The zone rulesets hold what replaced cloudflare_firewall_rule, cloudflare_filter
and cloudflare_rate_limit: custom rules, skip actions and rate limits.
"""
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
    limits = {**common, "id": "6" * 32, "kind": "zone", "phase": "http_ratelimit"}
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
        f"{zone}/{entrypoint['id']}": {**entrypoint, "rules": [
            {**rule, "id": "5" * 32},
            # Former allow and bypass actions.
            {**rule, "id": "7" * 32, "ref": "fixture_allow", "action": "skip",
             "action_parameters": {"ruleset": "current"}, "logging": {"enabled": True}},
            {**rule, "id": "8" * 32, "ref": "fixture_bypass", "action": "skip",
             "action_parameters": {"products": ["uaBlock", "zoneLockdown"]}, "logging": {"enabled": False}},
        ]},
        f"{zone}/{limits['id']}": {**limits, "rules": [
            {**rule, "id": "9" * 32, "ref": "fixture_limit", "ratelimit": {
                "characteristics": ["cf.colo.id", "ip.src"], "period": 60,
                "requests_per_period": 100, "mitigation_timeout": 600}},
        ]},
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
            return page(query, 50, entrypoint, limits)
        # A 404 would silently drop this resource during refresh, hiding a
        # regression in discovery's managed-ruleset exclusion.
        if path == f"{account}/{managed['id']}" and not query:
            return {"result": {**managed, "rules": []}}
        if path in details and not query:
            return {"result": details[path]}
        return None

    result = cloudflare_case(
        key, "ruleset", {"cloudflare_ruleset": [custom["id"], entrypoint["id"], limits["id"]]},
        [account, ZONES, zone], list(details), get, account=True,
    )
    result["check_hcl"] = check_hcl
    return result


def check_hcl(files):
    text = "\n".join(files.values())
    for value in ("requests_per_period", "mitigation_timeout", "cf.colo.id", "uaBlock", "zoneLockdown", '"current"'):
        if value not in text:
            raise RuntimeError(f"generated rulesets lost {value}")
