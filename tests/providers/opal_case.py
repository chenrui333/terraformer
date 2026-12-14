# SPDX-License-Identifier: Apache-2.0


def case(key):
    hostname = "opal.fixture.test"
    token = "synthetic-opal-qualification-token"
    collection = "/v1/message-channels"
    channel = {
        "message_channel_id": "5beb0517-567d-4b36-ab97-000000000001",
        "third_party_provider": "SLACK",
        "remote_id": "C0000000001",
        "name": "access-reviews",
        "is_private": False,
    }
    detail = f"{collection}/{channel['message_channel_id']}"

    def route(method, host, path, query, headers, body):
        if method != "GET" or host != hostname or headers.get("Authorization") != f"Bearer {token}":
            return None
        if path == collection:
            return 200, {"channels": [channel]}
        if path == detail:
            return 200, channel
        return None

    return {
        "args": [key, "--resources=message_channel"],
        "env": {"OPAL_BASE_URL": f"https://{hostname}/v1", "OPAL_AUTH_TOKEN": token},
        "hosts": [hostname],
        "sensitive": [token],
        "expected": {"opal_message_channel": [channel["message_channel_id"]]},
        "discovery": [collection],
        "reads": [detail],
        "route": route,
    }
