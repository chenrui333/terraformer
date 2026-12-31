# SPDX-License-Identifier: Apache-2.0
"""Connect attachments, their BGP peers and multicast domains of a transit gateway."""

from aws_api import ACCOUNT, REGION, query_case


def case(key):
    gateway, transport, connect = "tgw-0123456789abcdef0", "tgw-attach-0123456789abcdef0", "tgw-attach-0123456789abcdef1"
    peer, domain = "tgw-connect-peer-0123456789abcdef0", "tgw-mcast-domain-0123456789abcdef0"
    tags = "<tagSet><item><key>Environment</key><value>fixture</value></item></tagSet>"

    def attachment(identity, state="available"):
        return f"""<item><transitGatewayAttachmentId>{identity}</transitGatewayAttachmentId><transportTransitGatewayAttachmentId>{transport}</transportTransitGatewayAttachmentId>
          <transitGatewayId>{gateway}</transitGatewayId><state>{state}</state><options><protocol>gre</protocol></options>{tags}</item>"""

    def bgp(address):
        return f"<item><transitGatewayAsn>64512</transitGatewayAsn><peerAsn>64600</peerAsn><transitGatewayAddress>{address}</transitGatewayAddress><peerAddress>169.254.10.1</peerAddress><bgpStatus>up</bgpStatus></item>"

    def respond(action, params):
        first = not params
        if action == "DescribeTransitGatewayConnects":
            if first:
                # A deleted attachment stays in the list for some time.
                return f"<transitGatewayConnectSet>{attachment(connect[:-1] + '2', 'deleted')}</transitGatewayConnectSet><nextToken>page-2</nextToken>"
            if params in ({"NextToken": "page-2"}, {"TransitGatewayAttachmentIds.1": connect}):
                return f"<transitGatewayConnectSet>{attachment(connect)}</transitGatewayConnectSet>"
        if action == "DescribeTransitGateways" and (first or params == {"TransitGatewayIds.1": gateway}):
            return f"""<transitGatewaySet><item><transitGatewayId>{gateway}</transitGatewayId><ownerId>{ACCOUNT}</ownerId><state>available</state>
              <options><amazonSideAsn>64512</amazonSideAsn><defaultRouteTableAssociation>disable</defaultRouteTableAssociation>
              <defaultRouteTablePropagation>disable</defaultRouteTablePropagation></options></item></transitGatewaySet>"""
        if action == "DescribeTransitGatewayAttachments" and params == {"TransitGatewayAttachmentIds.1": connect}:
            return f"""<transitGatewayAttachments><item><transitGatewayAttachmentId>{connect}</transitGatewayAttachmentId><transitGatewayId>{gateway}</transitGatewayId>
              <transitGatewayOwnerId>{ACCOUNT}</transitGatewayOwnerId><resourceOwnerId>{ACCOUNT}</resourceOwnerId><resourceType>connect</resourceType>
              <resourceId>{transport}</resourceId><state>available</state></item></transitGatewayAttachments>"""
        if action == "DescribeTransitGatewayConnectPeers" and (first or params == {"TransitGatewayConnectPeerIds.1": peer}):
            return f"""<transitGatewayConnectPeerSet><item><transitGatewayConnectPeerId>{peer}</transitGatewayConnectPeerId><transitGatewayAttachmentId>{connect}</transitGatewayAttachmentId>
              <state>available</state><connectPeerConfiguration><transitGatewayAddress>10.20.0.10</transitGatewayAddress><peerAddress>10.1.0.4</peerAddress>
              <insideCidrBlocks><item>169.254.10.0/29</item></insideCidrBlocks><protocol>gre</protocol>
              <bgpConfigurations>{bgp("169.254.10.2")}{bgp("169.254.10.3")}</bgpConfigurations></connectPeerConfiguration>{tags}</item></transitGatewayConnectPeerSet>"""
        if action == "DescribeTransitGatewayMulticastDomains" and (first or params == {"TransitGatewayMulticastDomainIds.1": domain}):
            return f"""<transitGatewayMulticastDomains><item><transitGatewayMulticastDomainId>{domain}</transitGatewayMulticastDomainId><transitGatewayId>{gateway}</transitGatewayId>
              <transitGatewayMulticastDomainArn>arn:aws:ec2:{REGION}:{ACCOUNT}:transit-gateway-multicast-domain/{domain}</transitGatewayMulticastDomainArn><ownerId>{ACCOUNT}</ownerId>
              <options><igmpv2Support>enable</igmpv2Support><staticSourcesSupport>disable</staticSourcesSupport><autoAcceptSharedAssociations>disable</autoAcceptSharedAssociations></options>
              <state>available</state>{tags}</item></transitGatewayMulticastDomains>"""
        return None

    def identity(kind, attrs):
        if kind == "aws_ec2_transit_gateway_connect":
            # The gateway has no default route tables.
            if (attrs["transport_attachment_id"], attrs["transit_gateway_default_route_table_association"], attrs["transit_gateway_default_route_table_propagation"]) != (transport, False, False):
                raise RuntimeError("connect attachment lost its transport or route table settings")
        elif kind == "aws_ec2_transit_gateway_connect_peer":
            if (attrs["bgp_asn"], attrs["peer_address"], attrs["inside_cidr_blocks"]) != ("64600", "10.1.0.4", ["169.254.10.0/29"]):
                raise RuntimeError("connect peer lost its BGP or tunnel settings")
        elif (attrs["igmpv2_support"], attrs["static_sources_support"]) != ("enable", "disable"):
            raise RuntimeError("multicast domain lost its options")
        if attrs["tags"] != {"Environment": "fixture"}:
            raise RuntimeError(f"{kind} lost its tags")
        return attrs["id"]

    kinds = {"connect": connect, "connect_peer": peer, "multicast_domain": domain}
    lists = ["DescribeTransitGatewayConnects", "DescribeTransitGatewayConnectPeers", "DescribeTransitGatewayMulticastDomains"]
    result = query_case(
        key, "transit_gateway", "ec2", respond,
        expected={f"aws_ec2_transit_gateway_{kind}": [name] for kind, name in kinds.items()},
        flags=[f"--filter=Type=ec2_transit_gateway_{kind};Name=tags.Environment;Value=fixture" for kind in kinds],
        discovery=lists, reads=[*lists, "DescribeTransitGatewayAttachments"])
    result["identity"] = identity
    return result
