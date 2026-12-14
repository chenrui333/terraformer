# SPDX-License-Identifier: Apache-2.0
"""Cloudflare account IP list with cursor-paged inline items."""
from cloudflare_case import ACCOUNT_ID, cloudflare_case, page


def case(key):
    lists = f"/client/v4/accounts/{ACCOUNT_ID}/rules/lists"
    ip_list = {
        "id": "9" * 32,
        "kind": "ip",
        "name": "fixture_networks",
        "description": "Fixture IP addresses",
        "num_items": 2,
        "num_referencing_filters": 0,
    }
    detail = f"{lists}/{ip_list['id']}"
    items = f"{detail}/items"
    first = {"id": "1" * 32, "ip": "192.0.2.40", "comment": "Office"}
    second = {"id": "2" * 32, "ip": "198.51.100.30", "comment": "Warehouse"}

    def get(path, query):
        if path == lists:
            return page(query, 50, ip_list)
        if path == detail and not query:
            return {"result": ip_list}
        if path == items:
            if query == {"per_page": ["50"]}:
                return {"result": [first], "result_info": {"cursors": {"after": "next-item"}}}
            if query == {"per_page": ["50"], "cursor": ["next-item"]}:
                return {"result": [second], "result_info": {"cursors": {}}}
            # The provider uses a larger page and only fetches items if the
            # discovery seed includes inline items, not just the list ID.
            if query in ({"per_page": ["500"]}, {"per_page": ["500"], "search": [""]}):
                return {"result": [first, second], "result_info": {"cursors": {}}}
        return None

    return cloudflare_case(
        key, "lists", {"cloudflare_list": [ip_list["id"]]}, [lists, items], [detail, items], get, account=True,
    )
