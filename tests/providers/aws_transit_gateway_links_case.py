# SPDX-License-Identifier: Apache-2.0
"""Requester peering, policy-table associations and prefix routes on an owned transit gateway."""

from aws_api import ACCOUNT, REGION, adoptable, query_case


def case(key):
    local, shared = "tgw-0123456789abcdef0", "tgw-0123456789abcdef1"
    foreign = "210987654321"
    remote = "tgw-0123456789abcdef2"
    peer = "tgw-attach-0123456789abcdef5"
    policy = "tgw-ptb-0123456789abcdef0"
    table = "tgw-rtb-0123456789abcdef0"
    prefix, discard = "pl-0123456789abcdef0", "pl-0123456789abcdef1"
    tags = "<tagSet><item><key>Environment</key><value>fixture</value></item></tagSet>"

    def peering(identity, incoming=False, status="available"):
        requester = f"<transitGatewayId>{local}</transitGatewayId><ownerId>{ACCOUNT}</ownerId><region>{REGION}</region>"
        accepter = f"<transitGatewayId>{remote}</transitGatewayId><ownerId>{foreign}</ownerId><region>us-east-1</region>"
        if incoming:
            requester, accepter = accepter, requester
        return f"""<item><transitGatewayAttachmentId>{identity}</transitGatewayAttachmentId><state>{status}</state>
          <requesterTgwInfo>{requester}</requesterTgwInfo><accepterTgwInfo>{accepter}</accepterTgwInfo>
          <options><dynamicRouting>enable</dynamicRouting></options>{tags}</item>"""

    def policy_table(identity, gateway=local, status="available"):
        return f"""<item><transitGatewayId>{gateway}</transitGatewayId><state>{status}</state>
          <transitGatewayPolicyTableId>{identity}</transitGatewayPolicyTableId>{tags}</item>"""

    def association(status):
        return f"""<item><transitGatewayPolicyTableId>{policy}</transitGatewayPolicyTableId>
          <transitGatewayAttachmentId>{peer}</transitGatewayAttachmentId><resourceId>{remote}</resourceId>
          <resourceType>peering</resourceType><state>{status}</state></item>"""

    def reference(identity, status="available"):
        target = "" if identity == discard else f"""<transitGatewayAttachment><transitGatewayAttachmentId>{peer}</transitGatewayAttachmentId>
          <resourceType>peering</resourceType><resourceId>{remote}</resourceId></transitGatewayAttachment>"""
        return f"""<item><transitGatewayRouteTableId>{table}</transitGatewayRouteTableId>
          <prefixListId>{identity}</prefixListId><prefixListOwnerId>{ACCOUNT if target else foreign}</prefixListOwnerId>
          <blackhole>{str(not target).lower()}</blackhole><state>{status}</state>{target}</item>"""

    def respond(action, params):
        if action == "DescribeTransitGateways" and not params:
            return f"""<transitGatewaySet><item><transitGatewayId>{local}</transitGatewayId><ownerId>{ACCOUNT}</ownerId>
              <state>available</state></item><item><transitGatewayId>{shared}</transitGatewayId><ownerId>{foreign}</ownerId>
              <state>available</state></item></transitGatewaySet>"""
        if action == "DescribeTransitGatewayPeeringAttachments":
            if not params:
                ignored = peering(peer[:-1] + "6", incoming=True) + peering(peer[:-1] + "7", status="pendingAcceptance")
                return f"<transitGatewayPeeringAttachments>{ignored}</transitGatewayPeeringAttachments><nextToken>out</nextToken>"
            if params in ({"NextToken": "out"}, {"TransitGatewayAttachmentIds.1": peer}):
                return f"<transitGatewayPeeringAttachments>{peering(peer)}</transitGatewayPeeringAttachments>"
        if action == "DescribeTransitGatewayPolicyTables":
            if not params:
                ignored = policy_table(policy[:-1] + "1", shared) + policy_table(policy[:-1] + "2", status="pending")
                return f"<transitGatewayPolicyTables>{ignored}</transitGatewayPolicyTables><nextToken>owned</nextToken>"
            if params in ({"NextToken": "owned"}, {"TransitGatewayPolicyTableIds.1": policy}):
                return f"<transitGatewayPolicyTables>{policy_table(policy)}</transitGatewayPolicyTables>"
        if action == "GetTransitGatewayPolicyTableAssociations" and params.get("TransitGatewayPolicyTableId") == policy:
            if len(params) == 1:
                return f"<associations>{association('associating')}</associations><nextToken>linked</nextToken>"
            if params.get("NextToken") == "linked" or (params.get("Filter.1.Name") == "transit-gateway-attachment-id"
                                                        and params.get("Filter.1.Value.1") == peer):
                return f"<associations>{association('associated')}</associations>"
        if action == "DescribeTransitGatewayRouteTables" and not params:
            return f"""<transitGatewayRouteTables><item><transitGatewayId>{local}</transitGatewayId><state>available</state>
              <transitGatewayRouteTableId>{table}</transitGatewayRouteTableId><defaultAssociationRouteTable>true</defaultAssociationRouteTable>
              </item></transitGatewayRouteTables>"""
        if action == "GetTransitGatewayPrefixListReferences" and params.get("TransitGatewayRouteTableId") == table:
            field = "transitGatewayPrefixListReferenceSet"
            if len(params) == 1:
                return f"<{field}>{reference(prefix)}{reference('pl-pending', 'pending')}</{field}><nextToken>drop</nextToken>"
            if params.get("NextToken") == "drop":
                return f"<{field}>{reference(discard)}</{field}>"
            if params.get("Filter.1.Name") == "prefix-list-id" and params.get("Filter.1.Value.1") in (prefix, discard):
                return f"<{field}>{reference(params['Filter.1.Value.1'])}</{field}>"
        return None

    def check_hcl(files):
        hcl = "\n".join(files.values())
        for value in ("dynamic_routing", "blackhole", prefix, discard, peer, table, policy, remote):
            if value not in hcl:
                raise RuntimeError(f"missing transit gateway link: {value}")

    reads = ["DescribeTransitGatewayPeeringAttachments", "DescribeTransitGatewayPolicyTables",
             "GetTransitGatewayPolicyTableAssociations", "GetTransitGatewayPrefixListReferences"]
    result = query_case(
        key, "transit_gateway", "ec2", respond,
        expected={"aws_ec2_transit_gateway_peering_attachment": [peer], "aws_ec2_transit_gateway_policy_table": [policy],
                  "aws_ec2_transit_gateway_policy_table_association": [f"{policy}_{peer}"],
                  "aws_ec2_transit_gateway_prefix_list_reference": [f"{table}_{prefix}", f"{table}_{discard}"]},
        flags=["--filter=Type=ec2_transit_gateway_peering_attachment;Name=tags.Environment;Value=fixture",
               "--filter=Type=ec2_transit_gateway_policy_table;Name=tags.Environment;Value=fixture",
               f"--filter=Type=ec2_transit_gateway_policy_table_association;Name=transit_gateway_policy_table_id;Value={policy}",
               f"--filter=Type=ec2_transit_gateway_prefix_list_reference;Name=transit_gateway_route_table_id;Value={table}"],
        discovery=["DescribeTransitGateways", "DescribeTransitGatewayRouteTables", *reads], reads=reads,
    )
    result["check_hcl"] = check_hcl
    return adoptable(result, {"aws_ec2_transit_gateway_peering_attachment": [peer]})
