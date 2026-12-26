# SPDX-License-Identifier: Apache-2.0
"""Both ends of a site-to-site VPN: attached and detached gateways, 2- and 4-byte ASNs."""

from aws_api import ACCOUNT, REGION, query_case
from aws_xml import items, xml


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
    kinds = {
        "DescribeVpnGateways": ("vpnGatewaySet", "vpnGatewayId", "VpnGatewayId.1", virtual),
        "DescribeCustomerGateways": ("customerGatewaySet", "customerGatewayId", "CustomerGatewayId.1", customer),
    }
    live = {"Filter.1.Name": "state", "Filter.1.Value.1": "pending", "Filter.1.Value.2": "available"}

    def respond(action, params):
        if action not in kinds:
            return None
        collection, field, selector, rows = kinds[action]
        # Neither API is paginated. Without the filter it also lists deleted gateways.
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

    result = query_case(
        key, "vpn_gateway,customer_gateway", "ec2", respond,
        expected={"aws_vpn_gateway": [attached, detached], "aws_customer_gateway": [static, extended]},
        discovery=list(kinds), reads=list(kinds),
    )
    result.update(identity=identity, check_hcl=check_hcl, imports={
        (kind, name): name for kind, names in result["expected"].items() for name in names})
    return result
