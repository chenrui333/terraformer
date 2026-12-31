# SPDX-License-Identifier: Apache-2.0
"""Resolver endpoints, rules, query logs and DNS Firewall next to objects that others manage."""

from aws_api import ACCOUNT, REGION, adoptable
from aws_json import json_case


def case(key):
    arn = f"arn:aws:route53resolver:{REGION}:{ACCOUNT}:"
    vpc, plain = "vpc-0123456789abcdef0", "vpc-0123456789abcdef1"
    other = "210987654321"
    outbound = "rslvr-out-0123456789abcdef0"
    forward, system = "rslvr-rr-0123456789abcdef0", "rslvr-rr-0123456789abcdef1"
    shared, internet = "rslvr-rr-0123456789abcdef2", "rslvr-autodefined-rr-internet-resolver"
    attached, automatic = "rslvr-rrassoc-0123456789abcdef0", f"rslvr-autodefined-assoc-{vpc}-internet-resolver"
    log, log_link = "rqlc-0123456789abcdef", "rqlca-0123456789abcdef"
    domains, managed = "rslvr-fdl-0123456789abcdef", "rslvr-fdl-aaaaaaaaaaaaaaaa"
    group, foreign_group = "rslvr-frg-0123456789abcdef", "rslvr-frg-aaaaaaaaaaaaaaaa"
    guard, fleet = "rslvr-frgassoc-0123456789abcdef", "rslvr-frgassoc-aaaaaaaaaaaaaaaa"
    threat = "rslvr-ftp-0123456789abcdef"
    configs = {"config": "rslvr-rc-0123456789abcdef", "dnssec": "rdsc-0123456789abcdef", "firewall": "rslvr-fc-0123456789abcdef"}
    destination = f"arn:aws:logs:{REGION}:{ACCOUNT}:log-group:/fixture/dns:*"

    def described(id, kind, **fields):
        return {"Id": id, "Arn": f"{arn}{kind}/{id}", "CreatorRequestId": "fixture", "CreationTime": "2026-01-01T00:00:00Z",
                "ModificationTime": "2026-01-01T00:00:00Z", "StatusMessage": "Fixture", **fields}

    def rule(id, owner=ACCOUNT, share="NOT_SHARED", **fields):
        return described(id, "resolver-rule", OwnerId=owner, ShareStatus=share, Status="COMPLETE", **fields)

    # Each operation reads one kind of object by the named request field.
    objects = {
        "GetResolverEndpoint": ("ResolverEndpointId", "ResolverEndpoint", {outbound: described(
            outbound, "resolver-endpoint", Name="fixture-outbound", Direction="OUTBOUND", Status="OPERATIONAL", IpAddressCount=2, HostVPCId=vpc,
            SecurityGroupIds=["sg-0123456789abcdef0"], ResolverEndpointType="IPV4", Protocols=["Do53"],
            RniEnhancedMetricsEnabled=False, TargetNameServerMetricsEnabled=False)}),
        "GetResolverRule": ("ResolverRuleId", "ResolverRule", {
            forward: rule(forward, Name="fixture-corp", RuleType="FORWARD", DomainName="corp.example.", ResolverEndpointId=outbound,
                          TargetIps=[{"Ip": "192.0.2.10", "Port": 53, "Protocol": "Do53"}, {"Ip": "192.0.2.11", "Port": 5353, "Protocol": "Do53"}]),
            system: rule(system, Name="fixture-system", RuleType="SYSTEM", DomainName="internal.corp.example."),
            shared: rule(shared, owner=other, share="SHARED_WITH_ME", Name="shared", RuleType="FORWARD", DomainName="shared.example.")}),
        "GetResolverRuleAssociation": ("ResolverRuleAssociationId", "ResolverRuleAssociation", {attached: {
            "Id": attached, "Name": "fixture-corp", "ResolverRuleId": forward, "VPCId": vpc, "Status": "COMPLETE"}}),
        "GetResolverQueryLogConfig": ("ResolverQueryLogConfigId", "ResolverQueryLogConfig", {log: {
            "Id": log, "Arn": f"{arn}resolver-query-log-config/{log}", "Name": "fixture-queries", "OwnerId": ACCOUNT, "Status": "CREATED",
            "ShareStatus": "NOT_SHARED", "AssociationCount": 1, "DestinationArn": destination}}),
        "GetResolverQueryLogConfigAssociation": ("ResolverQueryLogConfigAssociationId", "ResolverQueryLogConfigAssociation", {log_link: {
            "Id": log_link, "ResolverQueryLogConfigId": log, "ResourceId": vpc, "Status": "ACTIVE", "Error": "NONE"}}),
        "GetFirewallDomainList": ("FirewallDomainListId", "FirewallDomainList", {domains: described(
            domains, "firewall-domain-list", Name="fixture-blocked", DomainCount=2, Status="COMPLETE")}),
        "GetFirewallRuleGroup": ("FirewallRuleGroupId", "FirewallRuleGroup", {group: described(
            group, "firewall-rule-group", Name="fixture-dns", RuleCount=2, Status="COMPLETE", OwnerId=ACCOUNT, ShareStatus="NOT_SHARED")}),
        "GetFirewallRuleGroupAssociation": ("FirewallRuleGroupAssociationId", "FirewallRuleGroupAssociation", {guard: described(
            guard, "firewall-rule-group-association", Name="fixture-dns", FirewallRuleGroupId=group, VpcId=vpc, Priority=101,
            MutationProtection="ENABLED", Status="COMPLETE")}),
    }

    def rows(operation):
        return list(objects[operation][2].values())

    def setting(id, resource, **fields):
        return {"Id": id, "OwnerId": ACCOUNT, "ResourceId": resource, **fields}

    # Defaults, shared objects and those of AWS or Firewall Manager come first.
    lists = {
        "ListResolverConfigs": ("ResolverConfigs", [setting("rslvr-rc-default", plain, AutodefinedReverse="ENABLED"),
                                                    setting(configs["config"], vpc, AutodefinedReverse="DISABLED")]),
        "ListResolverDnssecConfigs": ("ResolverDnssecConfigs", [setting("rdsc-default", plain, ValidationStatus="DISABLED"),
                                                                setting(configs["dnssec"], vpc, ValidationStatus="ENABLED")]),
        "ListFirewallConfigs": ("FirewallConfigs", [setting("rslvr-fc-default", plain, FirewallFailOpen="DISABLED"),
                                                    setting(configs["firewall"], vpc, FirewallFailOpen="ENABLED")]),
        "ListResolverEndpoints": ("ResolverEndpoints", rows("GetResolverEndpoint")),
        "ListResolverRules": ("ResolverRules", [rule(internet, owner="Route 53 Resolver", Name="Internet Resolver", RuleType="RECURSIVE", DomainName="."),
                                                *rows("GetResolverRule")]),
        "ListResolverRuleAssociations": ("ResolverRuleAssociations", [
            {"Id": automatic, "Name": "System Rule Association", "ResolverRuleId": internet, "VPCId": vpc, "Status": "COMPLETE"},
            *rows("GetResolverRuleAssociation")]),
        "ListResolverQueryLogConfigs": ("ResolverQueryLogConfigs", rows("GetResolverQueryLogConfig")),
        "ListResolverQueryLogConfigAssociations": ("ResolverQueryLogConfigAssociations", rows("GetResolverQueryLogConfigAssociation")),
        "ListFirewallDomainLists": ("FirewallDomainLists", [
            {"Id": managed, "Arn": f"{arn}firewall-domain-list/{managed}", "Name": "AWSManagedDomainsBotnet", "ManagedOwnerName": "Route 53 Resolver DNS Firewall"},
            *rows("GetFirewallDomainList")]),
        "ListFirewallRuleGroups": ("FirewallRuleGroups", [
            {"Id": foreign_group, "Arn": f"{arn}firewall-rule-group/{foreign_group}", "Name": "shared", "OwnerId": other, "ShareStatus": "SHARED_WITH_ME"},
            *rows("GetFirewallRuleGroup")]),
        "ListFirewallRuleGroupAssociations": ("FirewallRuleGroupAssociations", [
            {"Id": fleet, "Name": "managed", "FirewallRuleGroupId": group, "VpcId": plain, "Priority": 99, "ManagedOwnerName": "Firewall Manager", "Status": "COMPLETE"},
            *rows("GetFirewallRuleGroupAssociation")]),
    }

    def firewall_rule(name, priority, **fields):
        return {"FirewallRuleGroupId": group, "Name": name, "Priority": priority, "FirewallDomainRedirectionAction": "INSPECT_REDIRECTION_DOMAIN", **fields}

    children = {
        ("ListResolverEndpointIpAddresses", "ResolverEndpointId", outbound): ("IpAddresses", [
            {"IpId": f"rni-{n}", "SubnetId": f"subnet-0123456789abcdef{n}", "Ip": f"10.0.{n}.10", "Status": "ATTACHED", "StatusMessage": "Fixture"} for n in range(2)]),
        ("ListFirewallDomains", "FirewallDomainListId", domains): ("Domains", ["*.blocked.example.", "malware.example."]),
        ("ListFirewallRules", "FirewallRuleGroupId", group): ("FirewallRules", [
            firewall_rule("fixture-block", 100, FirewallDomainListId=domains, Action="BLOCK", BlockResponse="OVERRIDE", BlockOverrideDnsType="CNAME",
                          BlockOverrideDomain="sinkhole.example.", BlockOverrideTtl=60, Qtype="A"),
            firewall_rule("fixture-tunnel", 200, FirewallThreatProtectionId=threat, Action="ALERT", DnsThreatProtection="DNS_TUNNELING", ConfidenceThreshold="HIGH")]),
    }
    tagged = {row["Arn"] for _, _, items in objects.values() for row in items.values() if "Arn" in row}

    def page(name, items, request):
        # Two pages whenever there is something to split.
        if len(items) < 2:
            return {name: items} if not request else None
        if not request:
            return {name: items[:1], "NextToken": "page-2"}
        return {name: items[1:]} if request == {"NextToken": "page-2"} else None

    def respond(operation, request):
        request.pop("MaxResults", None)
        if operation in lists:
            return page(*lists[operation], request)
        for (child, field, parent), (name, items) in children.items():
            if operation == child and request.pop(field, None) == parent:
                return page(name, items, request)
        if operation == "ListTagsForResource" and set(request) == {"ResourceArn"} and request["ResourceArn"] in tagged:
            return {"Tags": [{"Key": "Environment", "Value": "fixture"}]}
        if operation == "GetFirewallRuleGroup" and request == {"FirewallRuleGroupId": foreign_group}:
            # An inventory reads every listed group. RAM allows it for a shared one.
            return {"FirewallRuleGroup": described(foreign_group, "firewall-rule-group", Name="shared", RuleCount=1, Status="COMPLETE",
                                                   OwnerId=other, ShareStatus="SHARED_WITH_ME")}
        if operation in objects:
            field, name, items = objects[operation]
            if set(request) == {field} and request[field] in items:
                return {name: items[request[field]]}
        return None

    def identity(kind, attrs):
        want = {
            "aws_route53_resolver_config": {"resource_id": vpc, "autodefined_reverse_flag": "DISABLE"},
            "aws_route53_resolver_dnssec_config": {"resource_id": vpc, "validation_status": "ENABLED"},
            "aws_route53_resolver_firewall_config": {"resource_id": vpc, "firewall_fail_open": "ENABLED"},
            "aws_route53_resolver_endpoint": {"direction": "OUTBOUND", "name": "fixture-outbound", "security_group_ids": ["sg-0123456789abcdef0"]},
            "aws_route53_resolver_rule_association": {"resolver_rule_id": forward, "vpc_id": vpc},
            "aws_route53_resolver_query_log_config": {"destination_arn": destination, "name": "fixture-queries"},
            "aws_route53_resolver_query_log_config_association": {"resolver_query_log_config_id": log, "resource_id": vpc},
            "aws_route53_resolver_firewall_rule_group_association": {"firewall_rule_group_id": group, "vpc_id": vpc, "priority": 101, "mutation_protection": "ENABLED"},
        }.get(kind, {})
        if wrong := {name: attrs[name] for name, value in want.items() if attrs[name] != value}:
            raise RuntimeError(f"wrong {kind} settings: {wrong}")
        if kind == "aws_route53_resolver_endpoint" and {(ip["subnet_id"], ip["ip"]) for ip in attrs["ip_address"]} != {
                (f"subnet-0123456789abcdef{n}", f"10.0.{n}.10") for n in range(2)}:
            raise RuntimeError("lost endpoint addresses")
        if kind == "aws_route53_resolver_rule" and attrs["id"] == forward and (
                attrs["domain_name"] != "corp.example" or attrs["resolver_endpoint_id"] != outbound
                or {(ip["ip"], ip["port"]) for ip in attrs["target_ip"]} != {("192.0.2.10", 53), ("192.0.2.11", 5353)}):
            raise RuntimeError("lost forwarding targets")
        if kind == "aws_route53_resolver_firewall_domain_list" and set(attrs["domains"]) != {"*.blocked.example.", "malware.example."}:
            raise RuntimeError("lost firewall domains")
        if kind == "aws_route53_resolver_firewall_rule" and (attrs["priority"], attrs["action"]) != (
                (100, "BLOCK") if attrs["id"].endswith(domains) else (200, "ALERT")):
            raise RuntimeError("wrong firewall rule")
        return attrs["id"]

    expected = {
        "aws_route53_resolver_config": [configs["config"]],
        "aws_route53_resolver_dnssec_config": [configs["dnssec"]],
        "aws_route53_resolver_endpoint": [outbound],
        "aws_route53_resolver_firewall_config": [configs["firewall"]],
        "aws_route53_resolver_firewall_domain_list": [domains],
        "aws_route53_resolver_firewall_rule": [f"{group}:{domains}", f"{group}:{threat}"],
        "aws_route53_resolver_firewall_rule_group": [group],
        "aws_route53_resolver_firewall_rule_group_association": [guard],
        "aws_route53_resolver_query_log_config": [log],
        "aws_route53_resolver_query_log_config_association": [log_link],
        "aws_route53_resolver_rule": [forward, system],
        "aws_route53_resolver_rule_association": [attached],
    }
    single = [child for child, _, _ in children]
    result = json_case(
        key, "route53resolver", "Route53Resolver", respond, resource="route53_resolver", expected=expected,
        discovery=[*lists, *objects, *single],
        reads=[*objects, *single, "ListResolverConfigs", "ListResolverDnssecConfigs", "ListFirewallConfigs", "ListTagsForResource"],
    )
    result.update(identity=identity, imports={(kind, id): id for kind, ids in expected.items() for id in ids})
    return adoptable(result, {f"aws_route53_resolver_{kind}": expected[f"aws_route53_resolver_{kind}"]
                              for kind in ("firewall_domain_list", "firewall_rule_group", "query_log_config")})
