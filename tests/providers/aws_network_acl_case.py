# SPDX-License-Identifier: Apache-2.0
"""Custom and default network ACLs own their rules and subnet bindings inline."""

from aws_api import ACCOUNT, adoptable, query_case


def case(key):
    custom, default, shared = (f"acl-0123456789abcdef{digit}" for digit in range(3))
    subnets = {custom: "subnet-0123456789abcdef0", default: "subnet-0123456789abcdef1", shared: "subnet-0123456789abcdef2"}

    def entry(number, protocol, action, egress, fields):
        return f"""<item><ruleNumber>{number}</ruleNumber><protocol>{protocol}</protocol><ruleAction>{action}</ruleAction>
          <egress>{egress}</egress>{fields}</item>"""

    anywhere = "<cidrBlock>0.0.0.0/0</cidrBlock>"
    # AWS appends these immutable denies; they are not configuration.
    implicit = "".join(entry(number, -1, "deny", egress, cidr) for egress in ("true", "false") for number, cidr in (
        (32767, anywhere), (32768, "<ipv6CidrBlock>::/0</ipv6CidrBlock>")))
    rules = {
        custom: entry(100, 6, "allow", "false", anywhere + "<portRange><from>443</from><to>443</to></portRange>")
        + entry(110, 6, "allow", "false", "<ipv6CidrBlock>::/0</ipv6CidrBlock><portRange><from>443</from><to>443</to></portRange>")
        + entry(120, 1, "allow", "false", anywhere + "<icmpTypeCode><code>-1</code><type>8</type></icmpTypeCode>")
        + entry(100, -1, "allow", "true", anywhere),
        default: entry(100, -1, "allow", "false", anywhere) + entry(100, -1, "allow", "true", anywhere),
        shared: "",
    }

    def acl(identity, owner=ACCOUNT):
        return f"""<item><networkAclId>{identity}</networkAclId><vpcId>vpc-0123456789abcdef0</vpcId><ownerId>{owner}</ownerId>
          <default>{"true" if identity == default else "false"}</default><entrySet>{rules[identity]}{implicit}</entrySet>
          <associationSet><item><networkAclAssociationId>aclassoc-{identity[4:]}</networkAclAssociationId>
          <networkAclId>{identity}</networkAclId><subnetId>{subnets[identity]}</subnetId></item></associationSet>
          <tagSet><item><key>Name</key><value>fixture</value></item></tagSet></item>"""

    def respond(action, params):
        if action != "DescribeNetworkAcls":
            return None
        if not params:
            return f'<networkAclSet>{acl(shared, "210987654321")}{acl(default)}</networkAclSet><nextToken>acls-2</nextToken>'
        if params == {"NextToken": "acls-2"}:
            return f"<networkAclSet>{acl(custom)}</networkAclSet>"
        if set(params) == {"NetworkAclId.1"} and params["NetworkAclId.1"] in (custom, default):
            return f'<networkAclSet>{acl(params["NetworkAclId.1"])}</networkAclSet>'
        return None

    def identity(kind, attrs):
        counts = (3, 1) if kind == "aws_network_acl" else (1, 1)
        if (len(attrs["ingress"]), len(attrs["egress"])) != counts or attrs["subnet_ids"] != [subnets[attrs["id"]]]:
            raise RuntimeError("network ACL rules or subnets lost")
        if kind == "aws_default_network_acl" and attrs["default_network_acl_id"] != default:
            raise RuntimeError("default network ACL identity lost")
        return attrs["id"]

    result = query_case(key, "nacl", "ec2", respond,
                        expected={"aws_network_acl": [custom], "aws_default_network_acl": [default]},
                        discovery=["DescribeNetworkAcls"], reads=["DescribeNetworkAcls"])
    result["identity"] = identity
    return adoptable(result, {"aws_network_acl": [custom]})
