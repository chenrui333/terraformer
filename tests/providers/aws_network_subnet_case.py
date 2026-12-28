# SPDX-License-Identifier: Apache-2.0
"""Dual-stack and IPv4 subnets, excluding a subnet shared by another account."""

from aws_api import ACCOUNT, REGION, adoptable, query_case


def case(key):
    public, dual, shared = (f"subnet-0123456789abcdef{digit}" for digit in range(3))
    ipv6 = "2001:db8:1234:1a00::/64"

    def subnet(identity, owner=ACCOUNT):
        index = int(identity[-1])
        association = ""
        if identity == dual:
            association = f"""<ipv6CidrBlockAssociationSet><item><associationId>subnet-cidr-assoc-0123456789abcdef0</associationId>
              <ipv6CidrBlock>{ipv6}</ipv6CidrBlock><ipv6CidrBlockState><state>associated</state></ipv6CidrBlockState></item>
              </ipv6CidrBlockAssociationSet>"""
        launch = "true" if identity == public else "false"
        return f"""<item><subnetId>{identity}</subnetId><subnetArn>arn:aws:ec2:{REGION}:{owner}:subnet/{identity}</subnetArn>
          <state>available</state><vpcId>vpc-0123456789abcdef0</vpcId><ownerId>{owner}</ownerId>
          <cidrBlock>10.0.{index}.0/24</cidrBlock><availabilityZone>{REGION}a</availabilityZone>
          <availabilityZoneId>usw2-az1</availabilityZoneId><defaultForAz>false</defaultForAz>
          <mapPublicIpOnLaunch>{launch}</mapPublicIpOnLaunch><mapCustomerOwnedIpOnLaunch>false</mapCustomerOwnedIpOnLaunch>
          <assignIpv6AddressOnCreation>{"true" if association else "false"}</assignIpv6AddressOnCreation>
          <enableDns64>false</enableDns64><ipv6Native>false</ipv6Native>{association}
          <privateDnsNameOptionsOnLaunch><hostnameType>ip-name</hostnameType>
          <enableResourceNameDnsARecord>false</enableResourceNameDnsARecord>
          <enableResourceNameDnsAAAARecord>false</enableResourceNameDnsAAAARecord></privateDnsNameOptionsOnLaunch>
          <tagSet><item><key>Name</key><value>fixture</value></item></tagSet></item>"""

    def respond(action, params):
        if action != "DescribeSubnets":
            return None
        if not params:
            return f'<subnetSet>{subnet(shared, "210987654321")}{subnet(public)}</subnetSet><nextToken>subnets-2</nextToken>'
        if params == {"NextToken": "subnets-2"}:
            return f"<subnetSet>{subnet(dual)}</subnetSet>"
        if set(params) == {"SubnetId.1"} and params["SubnetId.1"] in (public, dual):
            return f'<subnetSet>{subnet(params["SubnetId.1"])}</subnetSet>'
        return None

    def identity(kind, attrs):
        if attrs["availability_zone"] != REGION + "a" or attrs["tags"] != {"Name": "fixture"}:
            raise RuntimeError("subnet zone or tags lost")
        if (attrs["ipv6_cidr_block"] or "") != (ipv6 if attrs["id"] == dual else ""):
            raise RuntimeError("subnet IPv6 assignment lost")
        if attrs["map_public_ip_on_launch"] != (attrs["id"] == public):
            raise RuntimeError("subnet launch addressing lost")
        return attrs["id"]

    result = query_case(key, "subnet", "ec2", respond, expected={"aws_subnet": [public, dual]},
                        discovery=["DescribeSubnets"], reads=["DescribeSubnets"])
    def check_hcl(files):
        text = "\n".join(files.values())
        if text.count(f'"{REGION}a"') != 2 or "availability_zone_id" in text:
            raise RuntimeError("subnet placement is missing or configured twice")

    result["identity"] = identity
    result["check_hcl"] = check_hcl
    return adoptable(result, {"aws_subnet": [public, dual]})
