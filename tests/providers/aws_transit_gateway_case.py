# SPDX-License-Identifier: Apache-2.0
"""Cross-account RAM participants own their VPC attachment, not the shared gateway."""

from aws_api import ACCOUNT, REGION, adoptable, query_case


def case(key):
    local, shared = "tgw-0123456789abcdef0", "tgw-0123456789abcdef1"
    foreign = "210987654321"
    # A custom table and one designated as the propagation default.
    tables = ["tgw-rtb-0123456789abcdef0", "tgw-rtb-0123456789abcdef1"]
    attachments = ["tgw-attach-0123456789abcdef0", "tgw-attach-0123456789abcdef1"]
    tags = "<tagSet><item><key>Environment</key><value>fixture</value></item></tagSet>"

    def gateway(identity):
        owner = ACCOUNT if identity == local else foreign
        return f"""<item><transitGatewayId>{identity}</transitGatewayId><ownerId>{owner}</ownerId>
          <transitGatewayArn>arn:aws:ec2:{REGION}:{owner}:transit-gateway/{identity}</transitGatewayArn>
          <state>{"modifying" if identity == local else "available"}</state>
          <description>fixture</description><options><amazonSideAsn>64512</amazonSideAsn>
          <autoAcceptSharedAttachments>disable</autoAcceptSharedAttachments><dnsSupport>enable</dnsSupport>
          <defaultRouteTableAssociation>disable</defaultRouteTableAssociation>
          <defaultRouteTablePropagation>disable</defaultRouteTablePropagation><vpnEcmpSupport>enable</vpnEcmpSupport>
          <securityGroupReferencingSupport>disable</securityGroupReferencingSupport>
          <multicastSupport>disable</multicastSupport></options>{tags}</item>"""

    def route_table(identity):
        association = str(identity not in tables).lower()
        propagation = str(identity == tables[1]).lower()
        return f"""<item><transitGatewayId>{local}</transitGatewayId><transitGatewayRouteTableId>{identity}</transitGatewayRouteTableId>
          <state>available</state><defaultAssociationRouteTable>{association}</defaultAssociationRouteTable>
          <defaultPropagationRouteTable>{propagation}</defaultPropagationRouteTable>{tags}</item>"""

    def attachment(identity, owner=ACCOUNT, state="available"):
        parent = shared if identity == attachments[1] else local
        return f"""<item><transitGatewayAttachmentId>{identity}</transitGatewayAttachmentId>
          <transitGatewayId>{parent}</transitGatewayId><vpcOwnerId>{owner}</vpcOwnerId>
          <vpcId>vpc-{identity[-17:]}</vpcId><state>{state}</state><subnetIds><item>subnet-{identity[-17:]}</item></subnetIds>
          <options><applianceModeSupport>disable</applianceModeSupport><dnsSupport>enable</dnsSupport>
          <ipv6Support>disable</ipv6Support><securityGroupReferencingSupport>enable</securityGroupReferencingSupport>
          </options>{tags}</item>"""

    destinations = ["10.20.0.0/16", "10.30.0.0/16"]
    link = f"""<transitGatewayAttachmentId>{attachments[0]}</transitGatewayAttachmentId>
      <resourceId>vpc-0123456789abcdef0</resourceId><resourceType>vpc</resourceType>"""

    def route(destination):
        target = (f"<transitGatewayAttachments><item>{link}</item></transitGatewayAttachments>"
                  if destination == destinations[0] else "")
        return f"""<item><destinationCidrBlock>{destination}</destinationCidrBlock><type>static</type>
          <state>{"active" if target else "blackhole"}</state>{target}</item>"""

    def respond(action, params):
        if action == "DescribeTransitGateways":
            if not params:
                return f"<transitGatewaySet>{gateway(shared)}{gateway(local)}</transitGatewaySet>"
            identity = params.get("TransitGatewayIds.1")
            if identity in (local, shared):
                return f"<transitGatewaySet>{gateway(identity)}</transitGatewaySet>"
        if action == "DescribeTransitGatewayRouteTables":
            if not params:
                data = "".join(route_table(identity) for identity in ["tgw-rtb-0123456789abcdef2", *tables])
            elif set(params) == {"TransitGatewayRouteTableIds.1"} and params["TransitGatewayRouteTableIds.1"] in tables:
                data = route_table(params["TransitGatewayRouteTableIds.1"])
            else:
                return None
            return f"<transitGatewayRouteTables>{data}</transitGatewayRouteTables>"
        if action in ("GetTransitGatewayRouteTableAssociations", "GetTransitGatewayRouteTablePropagations"):
            assoc = action.endswith("Associations")
            field = "associations" if assoc else "transitGatewayRouteTablePropagations"
            if params.get("TransitGatewayRouteTableId") != tables[0]:
                return None
            if len(params) == 1:
                return f"""<{field}><item>{link}<state>{"associating" if assoc else "enabling"}</state>
                  </item></{field}><nextToken>ready</nextToken>"""
            if params.get("NextToken") == "ready" or (params.get("Filter.1.Name") == "transit-gateway-attachment-id"
                                                       and params.get("Filter.1.Value.1") == attachments[0]):
                return f"<{field}><item>{link}<state>{'associated' if assoc else 'enabled'}</state></item></{field}>"
        if action == "SearchTransitGatewayRoutes" and params.get("TransitGatewayRouteTableId") == tables[0]:
            filters = {params.get(f"Filter.{i}.Name"): params.get(f"Filter.{i}.Value.1") for i in (1, 2)}
            if filters.get("type") != "static":
                return None
            if filters.get("state") == "active" and params.get("Filter.2.Value.2") == "blackhole":
                if "NextToken" not in params:
                    return f"<routeSet>{route(destinations[0])}</routeSet><nextToken>discard</nextToken>"
                if params["NextToken"] == "discard":
                    return f"<routeSet>{route(destinations[1])}</routeSet>"
            if filters.get("route-search.exact-match") in destinations:
                return f"<routeSet>{route(filters['route-search.exact-match'])}</routeSet>"
        if action == "DescribeTransitGatewayVpcAttachments":
            token = ""
            if not params:
                data = (attachment("tgw-attach-0123456789abcdef2", foreign)
                        + attachment("tgw-attach-0123456789abcdef3", state="pendingAcceptance"))
                token = "<nextToken>participant</nextToken>"
            elif params == {"NextToken": "participant"}:
                data = "".join(attachment(identity) for identity in attachments)
            elif params.get("TransitGatewayAttachmentIds.1") in attachments:
                data = attachment(params["TransitGatewayAttachmentIds.1"])
            else:
                return None
            return f"<transitGatewayVpcAttachments>{data}</transitGatewayVpcAttachments>{token}"
        return None

    expected = {"aws_ec2_transit_gateway": [local], "aws_ec2_transit_gateway_route_table": tables,
                "aws_ec2_transit_gateway_vpc_attachment": attachments}
    actions = ["DescribeTransitGateways", "DescribeTransitGatewayRouteTables", "DescribeTransitGatewayVpcAttachments"]
    flags = [f"--filter=Type={name};Name=tags.Environment;Value=fixture" for name in expected]
    for suffix in ("association", "propagation"):
        name = "aws_ec2_transit_gateway_route_table_" + suffix
        expected[name] = [f"{tables[0]}_{attachments[0]}"]
        flags.append(f"--filter={name}={expected[name][0]}")
    expected["aws_ec2_transit_gateway_route"] = [f"{tables[0]}_{cidr}" for cidr in destinations]
    flags.append("--filter=aws_ec2_transit_gateway_route=" + ":".join(expected["aws_ec2_transit_gateway_route"]))
    actions.extend(["GetTransitGatewayRouteTableAssociations", "GetTransitGatewayRouteTablePropagations",
                    "SearchTransitGatewayRoutes"])
    fixture = query_case(
        key, "transit_gateway", "ec2", respond, expected=expected, discovery=actions, reads=actions,
        flags=flags,
    )
    # The association and the propagation become ready on the second page.
    fixture["outcome"] = {("not-ready", "aws_ec2_transit_gateway_vpc_attachment"): 1,
                          ("ownership", "aws_ec2_transit_gateway_vpc_attachment"): 1,
                          ("unsupported", "aws_ec2_transit_gateway_route_table"): 1}

    def scan(action, params):
        if action == "DescribeTransitGateways":
            return respond(action, params).replace("modifying", "available")
        if action == "DescribeTransitGatewayAttachments":
            data = "".join(f"""<item><transitGatewayAttachmentId>{identity}</transitGatewayAttachmentId><state>available</state>
              <transitGatewayId>{parent}</transitGatewayId><transitGatewayOwnerId>{owner}</transitGatewayOwnerId>
              <resourceType>vpc</resourceType><resourceId>vpc-{identity[-17:]}</resourceId>
              <resourceOwnerId>{ACCOUNT}</resourceOwnerId>{tags}</item>"""
                           for identity, parent, owner in zip(attachments, (local, shared), (ACCOUNT, foreign)))
            return f"<transitGatewayAttachments>{data}</transitGatewayAttachments>"
        return respond(action, params)

    return adoptable(fixture, {"aws_ec2_transit_gateway": [local], "aws_ec2_transit_gateway_route_table": tables[:1],
                               "aws_ec2_transit_gateway_vpc_attachment": attachments},
                     scan=query_case(key, "", "ec2", scan, expected={}, discovery=[], reads=[]))
