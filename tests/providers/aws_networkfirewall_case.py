# SPDX-License-Identifier: Apache-2.0
"""Network Firewall inventory, including a policy referencing a customer rule group."""

import aws_cbor
from aws_api import ACCOUNT, REGION, api_case


def case(key):
    service = "/service/NetworkFirewall_20201112/operation/"
    prefix = f"arn:aws:network-firewall:{REGION}:{ACCOUNT}:"
    firewall = prefix + "firewall/edge"
    policy = prefix + "firewall-policy/edge-policy"
    group = prefix + "stateful-rulegroup/domains"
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
                return {field: [item]}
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
        if op == "DescribeRuleGroup" and request == {"RuleGroupArn": group}:
            return {"RuleGroupResponse": {"RuleGroupArn": group, "RuleGroupName": "domains", "Type": "STATEFUL",
                                          "RuleGroupId": "11111111-2222-3333-4444-666666666666", "Capacity": 100,
                                          "EncryptionConfiguration": enc, "Tags": tags, "RuleGroupStatus": "ACTIVE"},
                    "RuleGroup": {"RulesSource": {"RulesSourceList": {"GeneratedRulesType": "DENYLIST",
                                                                   "TargetTypes": ["TLS_SNI"], "Targets": [".example.org"]}}},
                    "UpdateToken": "rules-rev"}
        return None

    def handle(method, host, path, query, body):
        if method != "POST" or query or not path.startswith(service):
            return None
        result = respond(path.removeprefix(service), aws_cbor.loads(body) if body else {})
        if result is not None:
            return 200, aws_cbor.dumps(result), {"Content-Type": "application/cbor", "Smithy-Protocol": "rpc-v2-cbor"}
        return None

    reads = ["DescribeFirewall", "DescribeFirewallPolicy", "DescribeRuleGroup"]
    result = api_case(key, "networkfirewall", "network-firewall", handle,
                      expected={"aws_networkfirewall_firewall": [firewall], "aws_networkfirewall_firewall_policy": [policy],
                                "aws_networkfirewall_rule_group": [group]}, discovery=[*lists, *reads], reads=reads)
    result["operation"] = lambda path, body: path.removeprefix(service)
    return result
