# SPDX-License-Identifier: Apache-2.0
"""Cross-account RAM participants own their VPC attachment, not the shared gateway."""

from aws_api import ACCOUNT, REGION, query_case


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
    return query_case(
        key, "transit_gateway", "ec2", respond, expected=expected, discovery=actions, reads=actions,
        flags=[f"--filter=Type={name};Name=tags.Environment;Value=fixture" for name in expected],
    )
