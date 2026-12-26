# SPDX-License-Identifier: Apache-2.0
"""A site-to-site VPN: attached and detached gateways, 2- and 4-byte ASNs, and a connection."""

from aws_api import ACCOUNT, REGION, query_case
from aws_xml import items, xml


# The API returns both keys in the device configuration. The provider reads
# them, but they must not reach generated files.
TUNNEL_KEYS = ("fixture_tunnel_one_key", "fixture_tunnel_two_key")


def tunnel(number, outside):
    network = f"169.254.{number}0"
    return {
        "customer_gateway": {"tunnel_outside_address": {"ip_address": "198.51.100.10"},
                             "tunnel_inside_address": {"ip_address": f"{network}.2"}},
        "vpn_gateway": {"tunnel_outside_address": {"ip_address": outside},
                        "tunnel_inside_address": {"ip_address": f"{network}.1"}},
        "ike": {"pre_shared_key": TUNNEL_KEYS[number - 1]},
    }


def case(key):
    vpc = "vpc-0123456789abcdef0"
    attached, detached = (f"vgw-0123456789abcdef{digit}" for digit in range(2))
    static, extended = (f"cgw-0123456789abcdef{digit}" for digit in range(2))
    certificate = f"arn:aws:acm:{REGION}:{ACCOUNT}:certificate/11111111-2222-3333-4444-555555555555"
    tags = items("item", {"key": "Name", "value": "fixture"})
    virtual = {
        # A gateway keeps the record of its previous VPC after a move.
        attached: {"attachments": items("item", {"vpcId": "vpc-0123456789abcdef9", "state": "detached"},
                                        {"vpcId": vpc, "state": "attached"}),
                   "amazonSideAsn": 64620, "availabilityZone": REGION + "a"},
        detached: {"attachments": [], "amazonSideAsn": 4200000000},
    }
    customer = {
        static: {"bgpAsn": 65010, "ipAddress": "198.51.100.10", "deviceName": "fixture-router"},
        # AWS returns ASNs above 2147483647 in a separate field, and certificate
        # authentication does not need an address.
        extended: {"bgpAsnExtended": 4200000001, "certificateArn": certificate},
    }
    connection = "vpn-0123456789abcdef0"
    outside = ("203.0.113.20", "203.0.113.10")
    # Neither the order of the document nor of the addresses is the tunnel order.
    # Without a key, the provider matches the inside range of the first tunnel.
    device = xml(vpn_connection=items("ipsec_tunnel", tunnel(2, outside[1]), tunnel(1, outside[0])))
    connections = {connection: {
        "customerGatewayId": static, "vpnGatewayId": attached, "customerGatewayConfiguration": device,
        "routes": items("item", {"destinationCidrBlock": "192.0.2.0/24", "state": "available"}),
        "options": {"enableAcceleration": False, "staticRoutesOnly": True, "localIpv4NetworkCidr": "0.0.0.0/0",
                    "remoteIpv4NetworkCidr": "0.0.0.0/0", "tunnelInsideIpVersion": "ipv4",
                    "outsideIpAddressType": "PublicIpv4",
                    "tunnelOptionSet": items("item", *[
                        {"outsideIpAddress": address, "tunnelInsideCidr": f"169.254.{number}0.0/30"}
                        for number, address in enumerate(outside, 1)])},
    }}
    kinds = {
        "DescribeVpnGateways": ("vpnGatewaySet", "vpnGatewayId", "VpnGatewayId.1", virtual),
        "DescribeCustomerGateways": ("customerGatewaySet", "customerGatewayId", "CustomerGatewayId.1", customer),
        "DescribeVpnConnections": ("vpnConnectionSet", "vpnConnectionId", "VpnConnectionId.1", connections),
    }
    live = {"Filter.1.Name": "state", "Filter.1.Value.1": "pending", "Filter.1.Value.2": "available"}

    def respond(action, params):
        if action not in kinds:
            return None
        collection, field, selector, rows = kinds[action]
        # None of these are paginated. Without the filter they also list deleted objects.
        if params != live:
            if params.keys() != {selector} or params[selector] not in rows:
                return None
            rows = {params[selector]: rows[params[selector]]}
        return xml(**{collection: items("item", *[
            {field: name, "state": "available", "type": "ipsec.1", "tagSet": tags, **row} for name, row in rows.items()])})

    def identity(kind, attrs):
        name = attrs["id"]
        if attrs["tags"] != {"Name": "fixture"}:
            raise RuntimeError(f"{kind} lost its tags")
        if kind == "aws_vpn_connection":
            want = (static, attached, True, *outside, None, None, None)
            got = tuple(attrs[field] for field in (
                "customer_gateway_id", "vpn_gateway_id", "static_routes_only", "tunnel1_address", "tunnel2_address",
                "tunnel1_preshared_key", "tunnel2_preshared_key", "customer_gateway_configuration"))
            if got != want:
                # Never print the settings: they hold the keys if this fails.
                raise RuntimeError("wrong tunnel order, or tunnel keys in state")
            return name
        if kind == "aws_vpn_gateway":
            want = {attached: (vpc, "64620", REGION + "a"), detached: ("", "4200000000", "")}[name]
            got = tuple(attrs[field] or "" for field in ("vpc_id", "amazon_side_asn", "availability_zone"))
        else:
            want = {static: ("65010", "", "198.51.100.10", "fixture-router", ""),
                    extended: ("", "4200000001", "", "", certificate)}[name]
            got = tuple(attrs[field] or "" for field in
                        ("bgp_asn", "bgp_asn_extended", "ip_address", "device_name", "certificate_arn"))
        if got != want:
            raise RuntimeError(f"wrong {kind} settings: {got}")
        return name

    def check_hcl(files):
        text = "\n".join(files.values())
        # The attachment and ASN are optional and computed: losing them plans clean.
        if text.count("vpc_id") != 1 or vpc not in text or not all(
                asn in text for asn in ("64620", "4200000000", "65010", "4200000001")):
            raise RuntimeError("lost a gateway attachment or ASN")
        if any(f"tunnel{number}_preshared_key" in text for number in (1, 2)):
            raise RuntimeError("wrote a tunnel key argument")

    gateways = {"aws_vpn_gateway": [attached, detached], "aws_customer_gateway": [static, extended]}
    result = query_case(
        key, "vpn_gateway,customer_gateway,vpn_connection", "ec2", respond,
        expected={**gateways, "aws_vpn_connection": [connection]}, discovery=list(kinds), reads=list(kinds),
    )
    # `terraform import` of a connection stores its keys in state, by design of
    # the provider, so only the gateways repeat that check.
    result.update(identity=identity, check_hcl=check_hcl, sensitive=[*result["sensitive"], *TUNNEL_KEYS], imports={
        (kind, name): name for kind, names in gateways.items() for name in names})
    return result
