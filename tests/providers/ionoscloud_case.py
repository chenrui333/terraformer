# SPDX-License-Identifier: Apache-2.0


def case(key):
    hostname = "ionos.fixture.test"
    token = "synthetic-ionos-qualification-token"
    collection = "/cloudapi/v6/datacenters"
    dc_id = "2d070205-8c77-4ccd-8f50-000000000001"
    detail = f"{collection}/{dc_id}"
    datacenter = {
        "id": dc_id,
        "type": "datacenter",
        "href": f"https://{hostname}{detail}",
        "metadata": {"state": "AVAILABLE"},
        "properties": {"name": "inventory", "location": "de/fra", "description": "Fixture datacenter",
                       "version": 1, "secAuthProtection": False, "features": ["SSD"],
                       "cpuArchitecture": [{"cpuFamily": "INTEL_SKYLAKE", "vendor": "Intel",
                                            "maxCores": 24, "maxRam": 98304}]},
    }

    def route(method, host, path, query, headers, body):
        if method != "GET" or host != hostname or headers.get("Authorization") != f"Bearer {token}":
            return None
        if path == collection and query.get("depth") == ["1"]:
            return 200, {"id": "datacenters", "type": "collection", "href": f"https://{hostname}{collection}",
                         "items": [datacenter]}
        if path == detail:
            return 200, datacenter
        return None

    return {
        "args": [key, "--resources=datacenter"],
        "env": {"IONOS_API_URL": f"https://{hostname}", "IONOS_TOKEN": token},
        "hosts": [hostname],
        "sensitive": [token],
        "expected": {"ionoscloud_datacenter": [dc_id]},
        "discovery": [collection],
        "reads": [detail],
        "route": route,
    }
