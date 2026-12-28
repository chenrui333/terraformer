# SPDX-License-Identifier: Apache-2.0
"""Default and foreign groups are external even when used by a local rule."""

import re

from aws_api import ACCOUNT, adoptable, query_case


def case(key):
    group = "sg-0123456789abcdef0"
    shared = "sg-0123456789abcdef1"
    foreign = "210987654321"

    def item(identity, owner, name, rules=""):
        return f"""<item><groupId>{identity}</groupId><groupName>{name}</groupName>
          <groupDescription>Fixture group</groupDescription><ownerId>{owner}</ownerId>
          <vpcId>vpc-0123456789abcdef0</vpcId>{rules}</item>"""

    def respond(action, params):
        if action != "DescribeSecurityGroups":
            return None
        if not params:
            external = item(shared, foreign, "external") + item("sg-0123456789abcdef2", ACCOUNT, "default")
            return f"<securityGroupInfo>{external}</securityGroupInfo><nextToken>managed</nextToken>"
        if params in ({"NextToken": "managed"}, {"GroupId.1": group}):
            rules = f"""<ipPermissions><item><ipProtocol>tcp</ipProtocol><fromPort>443</fromPort><toPort>443</toPort>
              <groups><item><userId>{foreign}</userId><groupId>{shared}</groupId></item></groups></item></ipPermissions>
              <ipPermissionsEgress><item><ipProtocol>-1</ipProtocol><ipRanges><item><cidrIp>0.0.0.0/0</cidrIp></item>
              </ipRanges></item></ipPermissionsEgress>"""
            return f'<securityGroupInfo>{item(group, ACCOUNT, "fixture-web", rules)}</securityGroupInfo>'
        return None

    def check_hcl(files):
        # Inline rules are optional and computed: omitting them still plans clean.
        hcl = " ".join(" ".join(files.values()).split())
        for direction, rule in (
            ("ingress", rf'\bfrom_port = "?443"?[^}}]*\bsecurity_groups = \[ "{foreign}/{shared}"'),
            ("egress", r'\bcidr_blocks = \[ "0\.0\.0\.0/0"[^}]*\bprotocol = "-1"'),
        ):
            if not re.search(rf"\b{direction} (= \[ )?\{{[^}}]*{rule}", hcl):
                raise RuntimeError(f"the {direction} rule is missing from the generated configuration")

    result = query_case(
        key, "sg", "ec2", respond, expected={"aws_security_group": [group]},
        discovery=["DescribeSecurityGroups"], reads=["DescribeSecurityGroups"],
    )
    result["check_hcl"] = check_hcl
    return adoptable(result, {"aws_security_group": [group]})
