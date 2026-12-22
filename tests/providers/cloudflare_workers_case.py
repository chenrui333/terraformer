# SPDX-License-Identifier: Apache-2.0
"""Worker configuration and routing, without ownership of deployed code."""
from contextlib import contextmanager

from cloudflare_case import ACCOUNT_ID, ZONE, ZONES, cloudflare_case, page
from functional import serve


def case(key):
    root = f"/client/v4/accounts/{ACCOUNT_ID}/workers"
    workers = f"{root}/workers"
    routes = f"{ZONES}/{ZONE['id']}/workers/routes"
    domains = f"{root}/domains"
    scripts = f"{root}/scripts"
    namespaces = f"{root}/dispatch/namespaces"
    timestamp = "2026-01-15T12:00:00Z"
    source = "synthetic-worker-source-not-for-export"
    secret = "synthetic-binding-value-not-for-export"
    worker = {"id": "1" * 32, "name": "edge-api"}
    # The token can read this zone, but it is not in CLOUDFLARE_ACCOUNT_ID.
    # Reading its routes counts as an unexpected request.
    foreign = {**ZONE, "id": "9" * 32, "name": "foreign.test", "account": {"id": "8" * 32, "name": "Other account"}}
    route = {"id": "2" * 32, "pattern": "example.test/*", "script": worker["name"]}
    bypass = {"id": "3" * 32, "pattern": "example.test/static/*"}
    domain = {
        "id": "4" * 32, "hostname": "edge.example.test", "service": worker["name"],
        "zone_id": ZONE["id"], "zone_name": ZONE["name"], "environment": "production",
        "enabled": False, "previews_enabled": True, "cert_id": "00000000-0000-4000-8000-000000000005",
    }
    namespace = {
        "namespace_id": "6" * 32, "namespace_name": "fixture-dispatch", "script_count": 2,
        "created_on": timestamp, "modified_on": timestamp, "trusted_workers": True,
    }
    crons = ["0 3 * * *", "*/15 * * * *"]
    schedules = f"{scripts}/{worker['name']}/schedules"
    empty = f"{scripts}/unscheduled/schedules"
    details = {
        f"{workers}/{worker['id']}": {
            **worker, "created_on": timestamp, "updated_on": timestamp, "deployed_on": timestamp,
            "logpush": True, "tags": ["fixture", "edge"], "tail_consumers": [{"name": "tail"}],
            "subdomain": {"enabled": True, "previews_enabled": False, "url": "edge-api.fixture.workers.dev",
                          "preview_url_suffix": "-edge-api.fixture.workers.dev"},
            "observability": {
                "enabled": True, "head_sampling_rate": 0.5, "redact_query_string": True,
                "logs": {"enabled": True, "head_sampling_rate": 0.5, "invocation_logs": False,
                         "persist": True, "destinations": []},
                "traces": {"enabled": False, "head_sampling_rate": 1, "persist": True, "destinations": []},
            },
            # Only the binding type belongs to the preview schema. An unexpected
            # value in the API response must not reach state, HCL, reports or logs.
            "previews_base_config": {"env": {"API_KEY": {"type": "secret_text", "text": secret}}},
            "references": {"domains": [{"id": domain["id"], "hostname": domain["hostname"]}]},
        },
        f"{routes}/{route['id']}": route,
        f"{routes}/{bypass['id']}": bypass,
        f"{domains}/{domain['id']}": domain,
        f"{namespaces}/{namespace['namespace_name']}": namespace,
        schedules: {"schedules": [{"cron": cron, "created_on": timestamp, "modified_on": timestamp}
                                  for cron in crons]},
    }
    lists = {
        ZONES: [ZONE, foreign], workers: [worker], domains: [domain], namespaces: [namespace],
        scripts: [{"id": worker["name"], "content": source,
                   "bindings": [{"type": "secret_text", "name": "API_KEY", "text": secret}]},
                  {"id": "unscheduled"}],
    }
    remaining = {*lists, routes, empty}
    unexpected = set()

    def get(path, query):
        remaining.discard(path)
        if path in lists:
            return page(query, 50, *lists[path])
        if path == routes:
            if query == {"page": ["1"], "per_page": ["50"]}:
                return {"result": [route], "result_info": {"cursors": {"after": "next-route"}}}
            if query == {"cursor": ["next-route"], "per_page": ["50"]}:
                return {"result": [bypass], "result_info": {"cursors": {}}}
        if path == empty and not query:
            return {"result": {"schedules": []}}
        if path in details and not query:
            return {"result": details[path]}
        # A caller treating an unhandled endpoint as an optional 404 must
        # still fail qualification if it tried to fetch source or secrets.
        unexpected.add(path)
        return None

    def identity(kind, attrs):
        if remaining:
            raise RuntimeError(f"missing Workers discovery requests: {sorted(remaining)}")
        if kind == "cloudflare_worker":
            if (attrs["previews_base_config"]["env"] != {"API_KEY": {"type": "secret_text"}}
                    or attrs["previews_base_config"]["placement"] is not None
                    or not attrs["observability"]["redact_query_string"]
                    or attrs["subdomain"]["previews_enabled"] is not False):
                raise RuntimeError("incorrect Worker configuration after refresh")
        if kind == "cloudflare_workers_route":
            expected = route if attrs["id"] == route["id"] else bypass
            if attrs["pattern"] != expected["pattern"] or attrs["script"] != expected.get("script"):
                raise RuntimeError("incorrect Worker route or bypass target")
        if kind == "cloudflare_workers_cron_trigger" and [s["cron"] for s in attrs["schedules"]] != crons:
            raise RuntimeError("incorrect Worker schedules")
        if kind == "cloudflare_workers_for_platforms_dispatch_namespace" and attrs["name"] != namespace["namespace_name"]:
            raise RuntimeError("missing dispatch namespace name")
        return attrs["id"]

    # Deny the Worker inventory after successful zone and route discovery.
    # Otherwise a failure listing zones would mask a swallowed Worker 403.
    fixture = cloudflare_case(key, "workers", {
        "cloudflare_worker": [worker["id"]],
        "cloudflare_workers_route": [route["id"], bypass["id"]],
        "cloudflare_workers_custom_domain": [domain["id"]],
        "cloudflare_workers_cron_trigger": [worker["name"]],
        "cloudflare_workers_for_platforms_dispatch_namespace": [namespace["namespace_name"]],
    }, [workers], list(details), get, account=True)
    fixture["sensitive"].extend([source, secret])

    @contextmanager
    def checked_server(tools, denied):
        with serve(fixture) as server:
            yield server
        if unexpected:
            raise RuntimeError("unexpected Workers API request during import or planning")

    return {**fixture, "identity": identity, "serve": checked_server}
