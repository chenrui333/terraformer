# SPDX-License-Identifier: Apache-2.0

from base64 import b64encode


def case(key):
    hostname = "rabbitmq.fixture.test"
    endpoint = f"https://{hostname}"
    username = "inventory"
    password = "synthetic-rabbitmq-qualification-password"
    basic = b64encode(f"{username}:{password}".encode()).decode()
    collection = "/api/vhosts"
    name = "jobs"
    detail = f"{collection}/{name}"
    limits = f"/api/vhost-limits/{name}"

    def route(method, host, path, query, headers, body):
        if method != "GET" or host != hostname or headers.get("Authorization") != f"Basic {basic}":
            return None
        if path == collection and query.get("columns") == ["name"]:
            return 200, [{"name": name}]
        if path == detail:
            return 200, {"name": name, "description": "Background jobs", "tracing": False}
        if path == limits:
            return 200, [{"vhost": name, "value": {"max-connections": 32, "max-queues": 16}}]
        return None

    return {
        "args": [key, "--resources=vhosts"],
        # Discovery and the Terraform provider use different endpoint variables.
        "env": {"RABBITMQ_SERVER_URL": endpoint, "RABBITMQ_ENDPOINT": endpoint,
                "RABBITMQ_USERNAME": username, "RABBITMQ_PASSWORD": password},
        "hosts": [hostname],
        "sensitive": [password, basic],
        "expected": {"rabbitmq_vhost": [name]},
        "discovery": [collection],
        "reads": [detail, limits],
        "route": route,
    }
