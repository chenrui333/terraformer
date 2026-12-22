# SPDX-License-Identifier: Apache-2.0
"""Customer web ACLs and rule components for either WAFv2 scope."""

import base64

from aws_api import ACCOUNT, REGION
from aws_json import json_case


def waf_case(key, scope):
    regional = scope == "REGIONAL"
    region = REGION if regional else "us-east-1"
    prefix = f"arn:aws:wafv2:{region}:{ACCOUNT}:{'regional' if regional else 'global'}/"
    marker = "page-2"

    def entity(kind, name, digit, **fields):
        identity = f"0f3c1a5{digit}-5d1e-4a63-8c43-0b8ed1a4c3d2"
        return {"Id": identity, "Name": name, "ARN": f"{prefix}{kind}/{name}/{identity}", **fields}

    def visible(name):
        return {"SampledRequestsEnabled": True, "CloudWatchMetricsEnabled": False, "MetricName": name}

    def rule(priority, name, statement, **fields):
        return {"Name": name, "Priority": priority, "Statement": statement, "VisibilityConfig": visible(name), **fields}

    lookup = "${jndi:"  # A Terraform template marker that is ordinary in WAF rules.
    jndi = {"ByteMatchStatement": {
        "SearchString": base64.b64encode(lookup.encode()).decode(), "PositionalConstraint": "CONTAINS",
        "FieldToMatch": {"UriPath": {}}, "TextTransformations": [{"Priority": 0, "Type": "URL_DECODE"}]}}
    offices = entity("ipset", "fixture-offices", 0, Description="Office egress", IPAddressVersion="IPV4",
                     Addresses=["192.0.2.0/24", "198.51.100.7/32"])
    # A generated name also yields name_prefix, which conflicts with name.
    empty = entity("ipset", "fixture-20240102030405060700000001", 1, IPAddressVersion="IPV6", Addresses=[])
    patterns = entity("regexpatternset", "fixture-agents", 2, Description="Rejected agents",
                      RegularExpressionList=[{"RegexString": "^curl/"}, {"RegexString": "%{2,}"}])
    group = entity("rulegroup", "fixture-baseline", 3, Capacity=50, VisibilityConfig=visible("fixture-baseline"), Rules=[
        rule(0, "log4j", jndi, Action={"Block": {}}, RuleLabels=[{"Name": "fixture:log4j"}]),
        rule(1, "agents", {"RegexPatternSetReferenceStatement": {
            "ARN": patterns["ARN"], "FieldToMatch": {"SingleHeader": {"Name": "user-agent"}},
            "TextTransformations": [{"Priority": 0, "Type": "NONE"}]}}, Action={"Count": {}}),
    ])
    shield = f"ShieldMitigationRuleGroup_{ACCOUNT}_0f3c1a59-5d1e-4a63-8c43-0b8ed1a4c3d2_abc"
    acl = entity("webacl", "fixture-edge", 4, Description="Fixture edge", Capacity=750, DefaultAction={"Allow": {}},
                 VisibilityConfig=visible("fixture-edge"), ManagedByFirewallManager=False, TokenDomains=["example.test"],
                 CustomResponseBodies={"throttled": {"ContentType": "TEXT_PLAIN", "Content": "Slow down"}}, Rules=[
        rule(0, "offices", {"IPSetReferenceStatement": {"ARN": offices["ARN"]}}, Action={"Allow": {}}),
        rule(1, "common", {"ManagedRuleGroupStatement": {
            "VendorName": "AWS", "Name": "AWSManagedRulesCommonRuleSet",
            "RuleActionOverrides": [{"Name": "SizeRestrictions_BODY", "ActionToUse": {"Count": {}}}]}},
            OverrideAction={"None": {}}),
        rule(2, "throttle", {"RateBasedStatement": {
            "Limit": 2000, "AggregateKeyType": "IP", "EvaluationWindowSec": 300, "ScopeDownStatement": {
                "NotStatement": {"Statement": {"GeoMatchStatement": {"CountryCodes": ["US", "CA"]}}}}}},
            Action={"Block": {"CustomResponse": {"ResponseCode": 429, "CustomResponseBodyKey": "throttled"}}}),
        rule(3, "baseline", {"RuleGroupReferenceStatement": {"ARN": group["ARN"]}}, OverrideAction={"None": {}}),
        # Shield Advanced adds and removes this rule itself.
        rule(10000000, shield, {"RuleGroupReferenceStatement": {
            "ARN": f"arn:aws:wafv2:{region}:153427709519:regional/rulegroup/{shield}/0f3c1a59-5d1e-4a63-8c43-0b8ed1a4c3d2"}},
            OverrideAction={"None": {}}),
    ])
    central = entity("webacl", "FMManagedWebACLV2-central-1700000000000", 5, DefaultAction={"Allow": {}}, Capacity=1,
                     VisibilityConfig=visible("central"), ManagedByFirewallManager=True, Rules=[])
    destination = f"arn:aws:firehose:{region}:{ACCOUNT}:deliverystream/aws-waf-logs-fixture"
    logging = {"ResourceArn": acl["ARN"], "LogDestinationConfigs": [destination], "ManagedByFirewallManager": False,
               "RedactedFields": [{"SingleHeader": {"Name": "authorization"}}, {"Method": {}}]}
    managed_logging = {"ResourceArn": central["ARN"], "LogDestinationConfigs": [destination], "ManagedByFirewallManager": True}
    protected = [f"arn:aws:elasticloadbalancing:{region}:{ACCOUNT}:loadbalancer/app/fixture/0123456789abcdef",
                 f"arn:aws:apigateway:{region}::/restapis/a1b2c3d4e5/stages/prod"]
    associations = {"APPLICATION_LOAD_BALANCER": protected[:1], "API_GATEWAY": protected[1:]}
    inventory = {"ListWebACLs": ("WebACLs", [central, acl]), "ListIPSets": ("IPSets", [empty, offices]),
                 "ListRegexPatternSets": ("RegexPatternSets", [patterns]), "ListRuleGroups": ("RuleGroups", [group]),
                 "ListLoggingConfigurations": ("LoggingConfigurations", [managed_logging, logging])}
    getters = {"GetWebACL": ("WebACL", [central, acl]), "GetIPSet": ("IPSet", [empty, offices]),
               "GetRegexPatternSet": ("RegexPatternSet", [patterns]), "GetRuleGroup": ("RuleGroup", [group])}

    def respond(action, request):
        if action in inventory:
            field, items = inventory[action]
            if request.get("Scope") != scope or set(request) - {"Scope", "NextMarker", "Limit"}:
                return None
            if request.get("NextMarker") not in (None, marker):
                return None
            # The wanted entry is always on the last page.
            page = items[-1:] if "NextMarker" in request else items[:-1]
            if field != "LoggingConfigurations":
                page = [{name: item[name] for name in ("Id", "Name", "ARN")} for item in page]
            return {field: page, **({} if "NextMarker" in request else {"NextMarker": marker})}
        if action in getters:
            field, items = getters[action]
            for item in items:
                if request == {"Id": item["Id"], "Name": item["Name"], "Scope": scope}:
                    return {field: item, "LockToken": "fixture-lock"}
        if action == "ListTagsForResource" and request.get("ResourceARN", "").startswith(prefix):
            return {"TagInfoForResource": {"ResourceARN": request["ResourceARN"],
                                           "TagList": [{"Key": "Environment", "Value": "fixture"}]}}
        if action == "GetLoggingConfiguration" and request == {"ResourceArn": acl["ARN"]}:
            return {"LoggingConfiguration": logging}
        if regional and action == "ListResourcesForWebACL" and request.get("WebACLArn") == acl["ARN"]:
            kind = request.get("ResourceType")
            # Amplify applications accept only global web ACLs.
            return None if not kind or kind.startswith("AMPLIFY") else {"ResourceArns": associations.get(kind, [])}
        if regional and action == "GetWebACLForResource" and request.get("ResourceArn") in protected:
            return {"WebACL": acl}
        return None

    def identity(kind, attrs):
        if kind == "aws_wafv2_web_acl_association":
            if attrs["web_acl_arn"] != acl["ARN"] or attrs["resource_arn"] not in protected:
                raise RuntimeError("association endpoints lost")
            return attrs["id"]
        if kind == "aws_wafv2_web_acl_logging_configuration":
            if attrs["log_destination_configs"] != [destination] or len(attrs["redacted_fields"]) != 2:
                raise RuntimeError("logging destination or redaction lost")
            return attrs["id"]
        if attrs["scope"] != scope or attrs["tags"] != {"Environment": "fixture"}:
            raise RuntimeError(f"{kind} lost scope or tags")
        if kind == "aws_wafv2_web_acl":
            rules = {r["name"]: r for r in attrs["rule"]}
            if set(rules) != {"offices", "common", "throttle", "baseline"} or len(attrs["default_action"][0]["allow"]) != 1:
                raise RuntimeError("web ACL rules or default action lost")
            if len(rules["common"]["override_action"][0]["none"]) != 1 or rules["offices"]["priority"] != 0:
                raise RuntimeError("web ACL override or first priority lost")
        elif kind == "aws_wafv2_rule_group":
            match = next(r for r in attrs["rule"] if r["name"] == "log4j")["statement"][0]["byte_match_statement"][0]
            if match["search_string"] != lookup or len(match["field_to_match"][0]["uri_path"]) != 1:
                raise RuntimeError("byte match lost its search string or field")
        elif kind == "aws_wafv2_ip_set":
            want = next(s for s in (offices, empty) if s["Id"] == attrs["id"])
            if sorted(attrs["addresses"]) != sorted(want["Addresses"]):
                raise RuntimeError("IP set addresses lost")
        elif {r["regex_string"] for r in attrs["regular_expression"]} != {"^curl/", "%{2,}"}:
            raise RuntimeError("regex patterns lost")
        return attrs["id"]

    expected = {"aws_wafv2_web_acl": [acl["Id"]], "aws_wafv2_rule_group": [group["Id"]],
                "aws_wafv2_ip_set": sorted([offices["Id"], empty["Id"]]), "aws_wafv2_regex_pattern_set": [patterns["Id"]],
                "aws_wafv2_web_acl_logging_configuration": [acl["ARN"]]}
    discovery = [*inventory, "GetWebACL"]
    reads = [*getters, "GetLoggingConfiguration", "ListTagsForResource"]
    if regional:
        expected["aws_wafv2_web_acl_association"] = sorted(f"{acl['ARN']},{arn}" for arn in protected)
        discovery.append("ListResourcesForWebACL")
        reads.append("GetWebACLForResource")
    result = json_case(key, "wafv2", "AWSWAF_20190729", respond, resource=f"wafv2_{scope.lower()}", region=region,
                       expected=expected, discovery=discovery, reads=reads)
    # Global web ACLs live in us-east-1 whatever region was requested.
    result["args"] = [arg.replace(f"--regions={region}", f"--regions={REGION}") for arg in result["args"]]
    result["identity"] = identity

    def check_hcl(files):
        text = "\n".join(files.values())
        # Empty blocks and literal markers do not show up in refreshed state.
        for fragment in ("allow {", "none {", "uri_path {", '"$${jndi:"', '"%%{2,}"'):
            if fragment not in text:
                raise RuntimeError(f"generated configuration lost {fragment}")
        if "name_prefix" in text or shield in text:
            raise RuntimeError("generated configuration owns provider or Shield data")

    result["check_hcl"] = check_hcl
    return result
