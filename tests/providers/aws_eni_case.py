# SPDX-License-Identifier: Apache-2.0
"""A standalone network interface among those that AWS services create."""

from aws_api import ACCOUNT, REGION, query_case
from aws_xml import items, xml


def case(key):
    owned, service = (f"eni-0123456789abcdef{digit}" for digit in range(2))
    groups = [f"sg-0123456789abcdef{digit}" for digit in range(2)]
    addresses = ["10.0.0.10", "10.0.0.11"]

    def interface(identity, **fields):
        return {
            "networkInterfaceId": identity, "subnetId": "subnet-0123456789abcdef0", "vpcId": "vpc-0123456789abcdef0",
            "availabilityZone": f"{REGION}a", "description": "Fixture appliance", "ownerId": ACCOUNT, "requesterManaged": False,
            "status": "available", "macAddress": "02:00:00:00:00:01", "privateIpAddress": addresses[0], "interfaceType": "interface",
            "sourceDestCheck": False, "groupSet": items("item", *({"groupId": group, "groupName": "fixture"} for group in groups)),
            "privateIpAddressesSet": items("item", *({"privateIpAddress": address, "primary": address == addresses[0]} for address in addresses)),
            "tagSet": items("item", {"key": "Environment", "value": "fixture"}), **fields}

    def respond(action, params):
        if action != "DescribeNetworkInterfaces":
            return None
        if not params:
            return xml(networkInterfaceSet=items("item", interface(service, requesterManaged=True, interfaceType="nat_gateway")), nextToken="page-2")
        if params in ({"NextToken": "page-2"}, {"NetworkInterfaceId.1": owned}):
            return xml(networkInterfaceSet=items("item", interface(owned)))
        return None

    def identity(kind, attrs):
        if (sorted(attrs["security_groups"]), sorted(attrs["private_ips"]), attrs["source_dest_check"]) != (groups, addresses, False):
            raise RuntimeError("interface lost its groups, addresses or forwarding")
        return attrs["id"]

    result = query_case(key, "eni", "ec2", respond, expected={"aws_network_interface": [owned]},
                        discovery=["DescribeNetworkInterfaces"], reads=["DescribeNetworkInterfaces"])
    result["identity"] = identity
    return result
