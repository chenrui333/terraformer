# SPDX-License-Identifier: Apache-2.0
"""Outbound cross-cluster connections owned by an account without local OpenSearch inventory."""
import json
import re

from aws_api import ACCOUNT, REGION, api_case


def case(key):
    api = "/2021-01-01"
    base = f"{api}/opensearch"
    outbound, inbound = (f"{base}/cc/{side}Connection/search" for side in ("outbound", "inbound"))

    def domain(owner, region, name):
        return {"AWSDomainInformation": {"OwnerId": owner, "Region": region, "DomainName": name}}

    def connection(identifier, status, **fields):
        return {"ConnectionId": identifier, "ConnectionAlias": identifier + "-alias", "ConnectionStatus": {"StatusCode": status},
                "LocalDomainInfo": domain(ACCOUNT, REGION, "fixture-search"),
                "RemoteDomainInfo": domain("210987654321", "us-east-1", "fixture-archive"), "ConnectionMode": "DIRECT", **fields}

    rows = {row["ConnectionId"]: row for row in (
        connection("active", "ACTIVE", ConnectionProperties={"CrossClusterSearch": {"SkipUnavailable": "ENABLED"}}),
        connection("pending", "PENDING_ACCEPTANCE", RemoteDomainInfo=domain(ACCOUNT, "eu-west-1", "fixture-remote"),
                   ConnectionProperties={"Endpoint": "remote.example.test", "CrossClusterSearch": {"SkipUnavailable": "DISABLED"}}))}

    active_reads = 0
    preferences = {}

    def handle(method, host, path, query, body):
        nonlocal active_reads
        if method == "GET" and not body:
            if path == f"{api}/domain" and query == {"engineType": ["OpenSearch"]}:
                return 200, {"DomainNames": []}
            if path == f"{base}/vpcEndpoints" and not query:
                return 200, {"VpcEndpointSummaryList": []}
        if method != "POST" or query:
            return None
        request = json.loads(body)
        if path == inbound and not request:
            return 200, {"Connections": []}
        if path == outbound:
            if not request:
                return 200, {"Connections": [connection("removed", "DELETED")], "NextToken": "more"}
            if request == {"NextToken": "more"}:
                active_reads = 0
                return 200, {"Connections": list(rows.values())}
            for identifier, row in rows.items():
                if request == {"Filters": [{"Name": "connection-id", "Values": [identifier]}]}:
                    if identifier == "active":
                        active_reads += 1
                        # Empty results clear the seed without a retry. Recover
                        # active on every scan; pending is the direct-read control.
                        if active_reads == 1:
                            return 200, {"Connections": []}
                    return 200, {"Connections": [row]}
        return None

    def identity(kind, attrs):
        row = rows[attrs["id"]]
        preferences[attrs["id"]] = attrs.get("accept_connection")
        # Import returns null; a direct read may return an all-null object.
        if any(value is not None for value in (attrs.get("timeouts") or {}).values()):
            raise RuntimeError("connection acquired a configured timeout")
        for side in ("local", "remote"):
            info = row[side.title() + "DomainInfo"]["AWSDomainInformation"]
            if attrs[side + "_domain_info"] != [{"owner_id": info["OwnerId"], "region": info["Region"], "domain_name": info["DomainName"]}]:
                raise RuntimeError("connection lost a domain")
        search = attrs["connection_properties"][0]["cross_cluster_search"][0]
        if (attrs["connection_alias"] != row["ConnectionAlias"] or attrs["connection_mode"] != "DIRECT"
                or search["skip_unavailable"] != row["ConnectionProperties"]["CrossClusterSearch"]["SkipUnavailable"]):
            raise RuntimeError("connection lost its alias, mode or search settings")
        return attrs["id"]

    def check_hcl(files):
        if active_reads < 2:
            raise RuntimeError("outbound connection was not read after disappearing")
        if any(preferences[name] is not False for name in rows):
            raise RuntimeError("connection state lost its acceptance preference")
        if len(re.findall(r'\baccept_connection\s*=\s*"?false\b', "\n".join(files.values()))) != len(rows):
            raise RuntimeError("the acceptance preference is unset")

    fixture = api_case(
        key, "opensearch", "es", handle, expected={"aws_opensearch_outbound_connection": sorted(rows)},
        discovery=[f"{api}/domain", f"{base}/vpcEndpoints", outbound, inbound], reads=[outbound])
    fixture.update(identity=identity, check_hcl=check_hcl)
    fixture["imports"] = {("aws_opensearch_outbound_connection", identifier): identifier for identifier in rows}
    return fixture
