# SPDX-License-Identifier: Apache-2.0
"""Internet and NAT gateways with the Elastic IPs that are not run by a service."""

from aws_api import ACCOUNT, REGION, adoptable, query_case


def case(key):
    gateways = [f"igw-0123456789abcdef{digit}" for digit in range(2)]
    public, private, regional, failed = (f"nat-0123456789abcdef{digit}" for digit in range(4))
    idle, nat, extra, instance, interface, service = (f"eipalloc-0123456789abcdef{digit}" for digit in range(6))
    enis = {nat: "eni-0123456789abcdef1", extra: "eni-0123456789abcdef1", instance: "eni-0123456789abcdef3",
            interface: "eni-0123456789abcdef4"}
    node = "i-0123456789abcdef0"
    tags = "<tagSet><item><key>Name</key><value>fixture</value></item></tagSet>"

    def igw(identity, owner=ACCOUNT):
        attached = ""
        if identity == gateways[1]:  # A detached gateway is still user-owned.
            attached = "<item><vpcId>vpc-0123456789abcdef0</vpcId><state>available</state></item>"
        return f"""<item><internetGatewayId>{identity}</internetGatewayId><ownerId>{owner}</ownerId>
          <attachmentSet>{attached}</attachmentSet>{tags}</item>"""

    def natgw(identity):
        def address(index, allocation="", primary="true"):
            elastic = ""
            if allocation:
                elastic = (f"<allocationId>{allocation}</allocationId><publicIp>198.51.100.{index}</publicIp>"
                           f"<associationId>eipassoc-0123456789abcdef{index}</associationId>")
            return f"""<item>{elastic}<networkInterfaceId>eni-0123456789abcdef1</networkInterfaceId>
              <privateIp>10.0.0.{10 + index}</privateIp><isPrimary>{primary}</isPrimary><status>succeeded</status></item>"""

        zonal = "<subnetId>subnet-0123456789abcdef0</subnetId><availabilityMode>zonal</availabilityMode>"
        state, kind, fields, addresses = {
            public: ("available", "public", zonal, address(1, nat) + address(2, extra, "false")),
            private: ("available", "private", zonal, address(3)),
            failed: ("failed", "public", zonal, ""),
            regional: ("available", "public", """<availabilityMode>regional</availabilityMode>
              <autoProvisionZones>enabled</autoProvisionZones><autoScalingIps>enabled</autoScalingIps>
              <routeTableId>rtb-0123456789abcdef0</routeTableId>""",
                       f"""<item><allocationId>{service}</allocationId><publicIp>198.51.100.5</publicIp>
                       <availabilityZone>{REGION}a</availabilityZone><availabilityZoneId>usw2-az1</availabilityZoneId>
                       <status>succeeded</status></item>"""),
        }[identity]
        return f"""<item><natGatewayId>{identity}</natGatewayId><state>{state}</state><connectivityType>{kind}</connectivityType>
          <vpcId>vpc-0123456789abcdef0</vpcId>{fields}<natGatewayAddressSet>{addresses}</natGatewayAddressSet>{tags}</item>"""

    def eip(identity):
        index = int(identity[-1])
        binding = "<serviceManaged>rnat</serviceManaged>" if identity == service else ""
        if identity in enis:
            binding = f"""<networkInterfaceId>{enis[identity]}</networkInterfaceId><privateIpAddress>10.0.0.{10 + index}</privateIpAddress>
              <networkInterfaceOwnerId>{ACCOUNT}</networkInterfaceOwnerId><associationId>eipassoc-0123456789abcdef{index}</associationId>"""
        if identity == instance:
            binding += f"<instanceId>{node}</instanceId>"
        return f"""<item><allocationId>{identity}</allocationId><publicIp>198.51.100.{index}</publicIp><domain>vpc</domain>
          <publicIpv4Pool>amazon</publicIpv4Pool><networkBorderGroup>{REGION}</networkBorderGroup>{binding}{tags}</item>"""

    owned = [idle, nat, extra, instance, interface]

    def respond(action, params):
        if action == "DescribeInternetGateways":
            if params == {"InternetGatewayId.1": params.get("InternetGatewayId.1")} and params["InternetGatewayId.1"] in gateways:
                return f'<internetGatewaySet>{igw(params["InternetGatewayId.1"])}</internetGatewaySet>'
            if params in ({}, {"NextToken": "gateways-2"}):
                more = "" if params else "<nextToken>gateways-2</nextToken>"
                # Participants also see the gateway of a VPC shared by its owner.
                foreign = "" if params else igw("igw-0123456789abcdef9", "210987654321")
                return f"<internetGatewaySet>{foreign}{igw(gateways[1 if params else 0])}</internetGatewaySet>{more}"
        if action == "DescribeNatGateways":
            if params == {"NatGatewayId.1": params.get("NatGatewayId.1")} and params["NatGatewayId.1"] in (public, private, regional):
                return f'<natGatewaySet>{natgw(params["NatGatewayId.1"])}</natGatewaySet>'
            if params.get("Filter.1.Name") == "state" and params.get("NextToken") in (None, "nat-2"):
                if "NextToken" in params:
                    return f"<natGatewaySet>{natgw(private)}{natgw(regional)}</natGatewaySet>"
                return f"<natGatewaySet>{natgw(failed)}{natgw(public)}</natGatewaySet><nextToken>nat-2</nextToken>"
        if action == "DescribeAddresses":
            if not params:
                return f'<addressesSet>{"".join(map(eip, [service, *owned]))}</addressesSet>'
            if params == {"AllocationId.1": params.get("AllocationId.1")} and params["AllocationId.1"] in owned:
                return f'<addressesSet>{eip(params["AllocationId.1"])}</addressesSet>'
        if action == "DescribeAddressesAttribute" and params == {
                "AllocationId.1": params.get("AllocationId.1"), "Attribute": "domain-name"}:
            return "<addressSet/>"
        if action == "DescribeNetworkInterfaces":
            wanted = {"Filter.1.Name": "requester-managed", "Filter.1.Value.1": "true"}
            if params == wanted:
                return "<networkInterfaceSet/><nextToken>interfaces-2</nextToken>"
            if params == {**wanted, "NextToken": "interfaces-2"}:
                return ("<networkInterfaceSet><item><networkInterfaceId>eni-0123456789abcdef1</networkInterfaceId>"
                        "</item></networkInterfaceSet>")
        return None

    def identity(kind, attrs):
        name = attrs["id"]
        if attrs["tags"] != {"Name": "fixture"}:
            raise RuntimeError(f"{kind} lost its tags")
        if kind == "aws_internet_gateway":
            if (attrs["vpc_id"] or "") != ("vpc-0123456789abcdef0" if name == gateways[1] else ""):
                raise RuntimeError("internet gateway attachment changed")
        elif kind == "aws_nat_gateway":
            want = {public: ("zonal", "public", nat, [extra]), private: ("zonal", "private", "", []),
                    regional: ("regional", "public", "", [])}[name]
            got = (attrs["availability_mode"], attrs["connectivity_type"], attrs["allocation_id"] or "",
                   attrs["secondary_allocation_ids"] or [])
            if got != want:
                raise RuntimeError(f"NAT gateway addressing lost: {got}")
        elif (attrs["instance"] or "") != (node if name == instance else "") or attrs["domain"] != "vpc":
            raise RuntimeError("Elastic IP association lost")
        return name

    result = query_case(
        key, "igw,nat,eip", "ec2", respond,
        expected={"aws_internet_gateway": gateways, "aws_nat_gateway": [public, private, regional], "aws_eip": owned},
        discovery=["DescribeInternetGateways", "DescribeNatGateways", "DescribeAddresses", "DescribeNetworkInterfaces"],
        reads=["DescribeAddressesAttribute"],
    )
    def check_hcl(files):
        text = "\n".join(files.values())
        # Only the user's own interface binding belongs to an address.
        if text.count("network_interface ") != 1 or enis[interface] not in text:
            raise RuntimeError("an address claims a binding owned by a gateway or instance")
        if "secondary_private_ip_address_count" in text:
            raise RuntimeError("NAT gateway configures a conflicting address count")

    result["identity"] = identity
    result["check_hcl"] = check_hcl

    def scan(action, params):
        if action == "DescribeVpcs":
            return f"""<vpcSet><item><vpcId>vpc-0123456789abcdef0</vpcId><ownerId>{ACCOUNT}</ownerId>
              <isDefault>false</isDefault><state>available</state></item></vpcSet>"""
        if action == "DescribeNatGateways":
            return f"<natGatewaySet>{natgw(failed)}{natgw(public)}{natgw(private)}{natgw(regional)}</natGatewaySet>"
        return respond(action, params)

    return adoptable(result, {"aws_internet_gateway": gateways[1:], "aws_nat_gateway": [public, private]},
                     parents=["aws_vpc"], scan=query_case(key, "", "ec2", scan, expected={}, discovery=[], reads=[]))
