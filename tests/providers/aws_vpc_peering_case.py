# SPDX-License-Identifier: Apache-2.0
"""Only an active peering in the requester's account and region is ours."""

from aws_api import ACCOUNT, REGION, adoptable, query_case


def case(key):
    connection = "pcx-0123456789abcdef0"
    other = "210987654321"

    def peer(identity, owner=ACCOUNT, region=REGION, status="active"):
        return f"""<item><vpcPeeringConnectionId>{identity}</vpcPeeringConnectionId>
          <requesterVpcInfo><ownerId>{owner}</ownerId><region>{region}</region><vpcId>vpc-0123456789abcdef0</vpcId>
          <peeringOptions><allowDnsResolutionFromRemoteVpc>true</allowDnsResolutionFromRemoteVpc></peeringOptions>
          </requesterVpcInfo><accepterVpcInfo><ownerId>{ACCOUNT if identity != connection else other}</ownerId>
          <region>{REGION if identity != connection else 'us-east-1'}</region><vpcId>vpc-0123456789abcdef1</vpcId>
          <peeringOptions><allowDnsResolutionFromRemoteVpc>true</allowDnsResolutionFromRemoteVpc></peeringOptions>
          </accepterVpcInfo><status><code>{status}</code></status>
          <tagSet><item><key>Name</key><value>edge</value></item></tagSet></item>"""

    def respond(action, params):
        if action != "DescribeVpcPeeringConnections":
            return None
        if not params:
            skipped = (peer(connection[:-1] + "1", owner=other) + peer(connection[:-1] + "2", region="us-east-1")
                       + peer(connection[:-1] + "3", status="pending-acceptance"))
            return f"<vpcPeeringConnectionSet>{skipped}</vpcPeeringConnectionSet><nextToken>owned</nextToken>"
        if params in ({"NextToken": "owned"}, {"VpcPeeringConnectionId.1": connection}):
            return f"<vpcPeeringConnectionSet>{peer(connection)}</vpcPeeringConnectionSet>"
        return None

    def check_hcl(files):
        hcl = "\n".join(files.values())
        if hcl.count("allow_remote_vpc_dns_resolution") != 1 or "requester" not in hcl or other not in hcl or "us-east-1" not in hcl:
            raise RuntimeError("missing cross-account peer identity or requester DNS options")

    result = query_case(key, "vpc_peering", "ec2", respond, expected={"aws_vpc_peering_connection": [connection]},
                        discovery=["DescribeVpcPeeringConnections"], reads=["DescribeVpcPeeringConnections"])
    result["check_hcl"] = check_hcl
    return adoptable(result, {"aws_vpc_peering_connection": [connection]})
