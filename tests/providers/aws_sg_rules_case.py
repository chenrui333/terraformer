# SPDX-License-Identifier: Apache-2.0
"""Security group rules as separate resources, without inline rules on their group."""

import re

from aws_api import ACCOUNT, query_case
from aws_xml import items, xml


def case(key):
    group, peer, default = "sg-0123456789abcdef0", "sg-0123456789abcdef1", "sg-0123456789abcdef2"
    foreign, prefix = "210987654321", "pl-0123456789abcdef0"
    ids = {name: f"sgr-0123456789abcdef{n}" for n, name in enumerate(("https", "peer", "icmp", "all", "list", "default"))}

    def rule(name, owner, egress, protocol, ports, **source):
        # EC2 returns -1 for ports that do not apply.
        return items("item", {"securityGroupRuleId": ids[name], "groupId": owner, "groupOwnerId": ACCOUNT, "isEgress": egress, "ipProtocol": protocol,
                              "fromPort": ports[0], "toPort": ports[1], **source,
                              "tagSet": items("item", {"key": "Name", "value": name}) if name == "https" else []})[0]

    rules = {
        "https": rule("https", group, False, "tcp", (443, 443), cidrIpv4="10.0.0.0/8", description="Internal clients"),
        "peer": rule("peer", group, False, "tcp", (5432, 5433), referencedGroupInfo={"groupId": peer, "userId": foreign}),
        "icmp": rule("icmp", group, False, "icmp", (-1, -1), cidrIpv4="10.0.0.0/8"),
        "all": rule("all", group, True, "-1", (-1, -1), cidrIpv6="::/0"),
        "list": rule("list", group, True, "tcp", (443, 443), prefixListId=prefix),
        "default": rule("default", default, True, "-1", (-1, -1), cidrIpv4="0.0.0.0/0"),
    }

    def described(id, name, **fields):
        return items("item", {"groupId": id, "groupName": name, "groupDescription": "Fixture group", "ownerId": ACCOUNT, "vpcId": "vpc-0123456789abcdef0", **fields})[0]

    # The group response repeats the same rules in its older, combined form.
    web = described(
        group, "fixture-web",
        ipPermissions=[*items("item", {"ipProtocol": "tcp", "fromPort": 443, "toPort": 443, "ipRanges": items("item", {"cidrIp": "10.0.0.0/8", "description": "Internal clients"})}),
                       *items("item", {"ipProtocol": "tcp", "fromPort": 5432, "toPort": 5433, "groups": items("item", {"userId": foreign, "groupId": peer})}),
                       *items("item", {"ipProtocol": "icmp", "fromPort": -1, "toPort": -1, "ipRanges": items("item", {"cidrIp": "10.0.0.0/8"})})],
        ipPermissionsEgress=[*items("item", {"ipProtocol": "-1", "ipv6Ranges": items("item", {"cidrIpv6": "::/0"})}),
                             *items("item", {"ipProtocol": "tcp", "fromPort": 443, "toPort": 443, "prefixListIds": items("item", {"prefixListId": prefix})})])

    def respond(action, params):
        params.pop("MaxResults", None)
        if action == "DescribeSecurityGroups":
            if not params:
                return xml(securityGroupInfo=[described(default, "default"), web])
            return xml(securityGroupInfo=[web]) if params == {"GroupId.1": group} else None
        if action != "DescribeSecurityGroupRules":
            return None
        if not params:
            return xml(securityGroupRuleSet=[rules["default"], rules["https"], rules["peer"]], nextToken="page-2")
        if params == {"NextToken": "page-2"}:
            return xml(securityGroupRuleSet=[rules["icmp"], rules["all"], rules["list"]])
        for name, id in ids.items():
            if name != "default" and params == {"SecurityGroupRuleId.1": id}:
                return xml(securityGroupRuleSet=[rules[name]])
        return None

    names = {id: name for name, id in ids.items()}
    sources = {"https": ("cidr_ipv4", "10.0.0.0/8"), "peer": ("referenced_security_group_id", f"{foreign}/{peer}"), "icmp": ("cidr_ipv4", "10.0.0.0/8"),
               "all": ("cidr_ipv6", "::/0"), "list": ("prefix_list_id", prefix)}

    def identity(kind, attrs):
        if kind == "aws_security_group":
            return attrs["id"]
        name = names[attrs["id"]]
        fields = ("cidr_ipv4", "cidr_ipv6", "prefix_list_id", "referenced_security_group_id")
        if {field: attrs[field] for field in fields if attrs[field]} != dict([sources[name]]) or attrs["security_group_id"] != group:
            raise RuntimeError(f"wrong source for {name}: {attrs}")
        if name == "all" and (attrs["from_port"], attrs["to_port"]) != (None, None):
            raise RuntimeError("a rule for all protocols acquired ports")
        return attrs["id"]

    def check_hcl(files):
        text = "\n".join(files.values())
        parent = re.search(r'resource "aws_security_group" .*?\n}', text, re.S)[0]
        if re.search(r"\b(ingress|egress)\b", parent):
            raise RuntimeError("the group still has inline rules")
        icmp = next(block for block in re.findall(r'resource "aws_vpc_security_group_ingress_rule" .*?\n}', text, re.S) if '"icmp"' in block)
        if not re.search(r'\bfrom_port\s*=\s*"?-1\b', icmp) or not re.search(r'\bto_port\s*=\s*"?-1\b', icmp):
            raise RuntimeError("the ICMP rule no longer covers every type")
        if "aws_security_group_rule" in text or ids["default"] in text:
            raise RuntimeError("wrote an older rule resource or a rule of the default group")

    expected = {
        "aws_security_group": [group],
        "aws_vpc_security_group_ingress_rule": [ids["https"], ids["peer"], ids["icmp"]],
        "aws_vpc_security_group_egress_rule": [ids["all"], ids["list"]],
    }
    result = query_case(key, "sg", "ec2", respond, expected=expected,
                        discovery=["DescribeSecurityGroups", "DescribeSecurityGroupRules"], reads=["DescribeSecurityGroups", "DescribeSecurityGroupRules"])
    result["env"]["SPLIT_SG_RULES"] = "standalone"
    result.update(identity=identity, check_hcl=check_hcl, imports={
        (kind, id): id for kind, ids in expected.items() if kind != "aws_security_group" for id in ids})
    return result
