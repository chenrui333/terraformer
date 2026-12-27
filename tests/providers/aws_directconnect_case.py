# SPDX-License-Identifier: Apache-2.0
"""Private, public and transit virtual interfaces with BGP keys."""

import json

import aws_cbor
from aws_api import ACCOUNT
from aws_json import json_case


# AWS returns the key of every interface. It must not reach generated files.
BGP_KEY = "fixture-bgp-auth-key"


def case(key):
    service = "/service/OvertureService/operation/"
    connection, gateway = "dxcon-fixture1", "11111111-2222-3333-4444-555555555555"
    common = {
        "ownerAccount": ACCOUNT, "connectionId": connection, "virtualInterfaceState": "available",
        "addressFamily": "ipv4", "authKey": BGP_KEY, "amazonSideAsn": 64512, "awsDeviceV2": "fixture-device",
        "tags": [{"key": "Name", "value": "fixture"}],
    }
    interfaces = {
        "dxvif-private1": {"virtualInterfaceType": "private", "virtualInterfaceName": "private", "vlan": 101,
                           "asn": 65010, "asnLong": 65010, "mtu": 9001, "virtualGatewayId": "vgw-0123456789abcdef0",
                           "amazonAddress": "169.254.10.1/30", "customerAddress": "169.254.10.2/30"},
        "dxvif-public1": {"virtualInterfaceType": "public", "virtualInterfaceName": "public", "vlan": 102,
                          "asn": 65020, "asnLong": 65020, "mtu": 1500, "routeFilterPrefixes": [{"cidr": "203.0.113.0/24"}],
                          "amazonAddress": "198.51.100.1/30", "customerAddress": "198.51.100.2/30"},
        "dxvif-transit1": {"virtualInterfaceType": "transit", "virtualInterfaceName": "transit", "vlan": 103,
                           "asn": 65030, "asnLong": 65030, "mtu": 8500, "directConnectGatewayId": gateway,
                           "amazonAddress": "169.254.20.1/30", "customerAddress": "169.254.20.2/30"},
    }
    empty = {"DescribeConnections": "connections", "DescribeLags": "lags",
             "DescribeDirectConnectGateways": "directConnectGateways"}

    def respond(operation, body):
        if operation in empty and not body:
            return {empty[operation]: []}
        if operation == "DescribeVirtualInterfaces" and not body.keys() - {"virtualInterfaceId"}:
            wanted = body.get("virtualInterfaceId")
            return {"virtualInterfaces": [
                {**common, **settings, "virtualInterfaceId": name} for name, settings in interfaces.items()
                if wanted in (None, name)]}
        if operation == "DescribeTags" and body.keys() == {"resourceArns"}:
            return {"resourceTags": [{"resourceArn": arn, "tags": common["tags"]} for arn in body["resourceArns"]]}
        return None

    def identity(kind, attrs):
        settings = interfaces[attrs["id"]]
        want = (settings["vlan"], connection, settings["amazonAddress"], {"Name": "fixture"}, None)
        got = tuple(attrs[field] for field in ("vlan", "connection_id", "amazon_address", "tags", "bgp_auth_key"))
        if got != want:
            # Never print the settings: they hold the key if this fails.
            raise RuntimeError(f"wrong {kind} settings, or a BGP key in state")
        return attrs["id"]

    def check_hcl(files):
        if any("bgp_auth_key" in text for text in files.values()):
            raise RuntimeError("wrote a BGP key argument")

    result = json_case(
        key, "directconnect", "OvertureService", respond, resource="dx",
        expected={f"aws_dx_{settings['virtualInterfaceType']}_virtual_interface": [name]
                  for name, settings in interfaces.items()},
        discovery=[], reads=["DescribeVirtualInterfaces", "DescribeTags"],
    )
    signed_json = result["route"]

    def route(method, host, path, query, headers, body):
        if not path.startswith(service):
            return signed_json(method, host, path, query, headers, body)
        # Terraformer's SDK uses CBOR, and the provider's older one uses JSON.
        headers = {"Authorization": headers.get("Authorization", ""),
                   "X-Amz-Target": "OvertureService." + path.removeprefix(service)}
        body = json.dumps(aws_cbor.loads(body) if body else {})
        response = signed_json(method, host, "/", query, headers, body)
        if response is None:
            return None
        return response[0], aws_cbor.dumps(response[1]), {"Content-Type": "application/cbor", "Smithy-Protocol": "rpc-v2-cbor"}

    result.update(route=route, identity=identity, check_hcl=check_hcl, sensitive=[*result["sensitive"], BGP_KEY],
                  discovery=[service + operation for operation in (*empty, "DescribeVirtualInterfaces")])
    return result
