# SPDX-License-Identifier: Apache-2.0
"""Network Firewall inventory, including a policy referencing a customer rule group."""

import aws_cbor
from aws_api import ACCOUNT, REGION, adoptable, api_case


def case(key):
    service = "/service/NetworkFirewall_20201112/operation/"
    prefix = f"arn:aws:network-firewall:{REGION}:{ACCOUNT}:"
    firewall = prefix + "firewall/edge"
    policy = prefix + "firewall-policy/edge-policy"
    group = prefix + "stateful-rulegroup/domains"
    signatures = prefix + "stateful-rulegroup/signatures"
    catchall = prefix + "stateless-rulegroup/catchall"
    literal = 'alert tcp any any -> any any (content:"${marker}%{literal}"; sid:1234567;)'
    tags = [{"Key": "Environment", "Value": "fixture"}]
    enc = {"Type": "AWS_OWNED_KMS_KEY"}
    lists = {
        "ListFirewalls": ({"FirewallType": "FIREWALL"}, "Firewalls", {"FirewallArn": firewall, "FirewallName": "edge"}),
        "ListFirewallPolicies": ({}, "FirewallPolicies", {"Arn": policy, "Name": "edge-policy"}),
        "ListRuleGroups": ({"Scope": "ACCOUNT"}, "RuleGroups", {"Arn": group, "Name": "domains"}),
    }

    def respond(op, request):
        if op in lists:
            params, field, item = lists[op]
            if request == params:
                other = {k: v.replace(ACCOUNT, "210987654321") for k, v in item.items()}
                return {field: [other], "NextToken": "customer"}
            if request == {**params, "NextToken": "customer"}:
                items = [item]
                if op == "ListFirewalls":
                    items.append({"FirewallArn": prefix + "firewall/FMManagedNetworkFirewall-edge", "FirewallName": "FMManagedNetworkFirewall-edge"})
                if op == "ListFirewallPolicies":
                    items.append({"Arn": prefix + "firewall-policy/FMManagedNetworkFirewallPolicy-edge", "Name": "FMManagedNetworkFirewallPolicy-edge"})
                if op == "ListRuleGroups":
                    items.extend([{"Arn": signatures, "Name": "signatures"}, {"Arn": catchall, "Name": "catchall"}])
                return {field: items}
        if op == "DescribeFirewall" and request == {"FirewallArn": firewall}:
            return {"Firewall": {"FirewallArn": firewall, "FirewallName": "edge", "FirewallPolicyArn": policy,
                                 "VpcId": "vpc-0123456789abcdef0", "DeleteProtection": True,
                                 "FirewallPolicyChangeProtection": True, "SubnetChangeProtection": True,
                                 "SubnetMappings": [{"SubnetId": "subnet-0123456789abcdef0", "IPAddressType": "IPV4"}],
                                 "EncryptionConfiguration": enc, "Tags": tags}, "UpdateToken": "firewall-rev",
                    "FirewallStatus": {"Status": "READY", "ConfigurationSyncStateSummary": "IN_SYNC"}}
        if op == "DescribeFirewallPolicy" and request == {"FirewallPolicyArn": policy}:
            return {"FirewallPolicyResponse": {"FirewallPolicyArn": policy, "FirewallPolicyName": "edge-policy",
                                               "FirewallPolicyId": "11111111-2222-3333-4444-555555555555",
                                               "EncryptionConfiguration": enc, "Tags": tags, "FirewallPolicyStatus": "ACTIVE"},
                    "FirewallPolicy": {"StatelessDefaultActions": ["aws:forward_to_sfe"],
                                       "StatelessFragmentDefaultActions": ["aws:drop"],
                                       "StatefulRuleGroupReferences": [{"ResourceArn": group}]}, "UpdateToken": "policy-rev"}
        if op == "DescribeRuleGroup" and request.get("RuleGroupArn") in (group, signatures, catchall):
            arn = request["RuleGroupArn"]
            sources = {
                group: {"RulesSourceList": {"GeneratedRulesType": "DENYLIST", "TargetTypes": ["TLS_SNI"],
                                            "Targets": [".example.org"]}},
                signatures: {"RulesString": literal},
                catchall: {"StatelessRulesAndCustomActions": {"StatelessRules": [
                    {"Priority": 1, "RuleDefinition": {"Actions": ["aws:drop"], "MatchAttributes": {}}}]}},
            }
            index = list(sources).index(arn)
            return {"RuleGroupResponse": {"RuleGroupArn": arn, "RuleGroupName": arn.split("/")[-1],
                                          "Type": "STATELESS" if arn == catchall else "STATEFUL",
                                          "RuleGroupId": f"11111111-2222-3333-4444-66666666666{index}", "Capacity": 100,
                                          "EncryptionConfiguration": enc, "Tags": tags, "RuleGroupStatus": "ACTIVE"},
                    "RuleGroup": {"RulesSource": sources[arn]}, "UpdateToken": "rules-rev"}
        return None

    def handle(method, host, path, query, body):
        if method != "POST" or query or not path.startswith(service):
            return None
        result = respond(path.removeprefix(service), aws_cbor.loads(body) if body else {})
        if result is not None:
            return 200, aws_cbor.dumps(result), {"Content-Type": "application/cbor", "Smithy-Protocol": "rpc-v2-cbor"}
        return None

    def check_hcl(files):
        hcl = "\n".join(files.values())
        for value in ("$${marker}%%{literal}", "match_attributes", ".example.org"):
            if value not in hcl:
                raise RuntimeError(f"missing Network Firewall rule content: {value}")

    reads = ["DescribeFirewall", "DescribeFirewallPolicy", "DescribeRuleGroup"]
    result = api_case(key, "networkfirewall", "network-firewall", handle,
                      expected={"aws_networkfirewall_firewall": [firewall], "aws_networkfirewall_firewall_policy": [policy],
                                "aws_networkfirewall_rule_group": [group, signatures, catchall]},
                      discovery=[*lists, *reads], reads=reads)
    result["check_hcl"] = check_hcl
    result["operation"] = lambda path, body: path.removeprefix(service)

    def scan(method, host, path, query, body):
        # Skip the objects of other accounts, whose details are not readable.
        op = path.removeprefix(service)
        if op in lists:
            _, field, item = lists[op]
            return 200, aws_cbor.dumps({field: [item]}), {"Content-Type": "application/cbor", "Smithy-Protocol": "rpc-v2-cbor"}
        return handle(method, host, path, query, body)

    return adoptable(result, {"aws_networkfirewall_firewall": [firewall], "aws_networkfirewall_firewall_policy": [policy]},
                     scan=api_case(key, "", "network-firewall", scan, expected={}, discovery=[], reads=[]))
