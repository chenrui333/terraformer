# SPDX-License-Identifier: Apache-2.0
"""Health checks, reusable delegation sets and query logging around one public zone."""
from aws_api import ACCOUNT, XML, api_case
from aws_xml import items, xml


def case(key):
    api = "/2013-04-01"
    zone_id = "Z0123456789EXAMPLE"
    zone = f"{api}/hostedzone/{zone_id}"
    domain = "fixture.example.test."
    delegation, spare = "N0123456789FIXTURE", "N0123456789SPARE"
    servers = [f"ns-{i}.example.test" for i in range(1, 5)]
    log = "11111111-aaaa-4bbb-8ccc-222222222222"
    log_group = f"arn:aws:logs:us-east-1:{ACCOUNT}:log-group:/aws/route53/{domain}"
    # Terraform syntax in the remote values is data.
    search, spf = 'state=${ready} <ok>', '"v=spf1 exists:%{i}._spf.example.test -all"'
    endpoint, alarm, calculated = (f"{n}{n}{n}{n}{n}{n}{n}{n}-aaaa-4bbb-8ccc-{'0' * 12}" for n in (1, 2, 3))
    common = {"Inverted": False, "MeasureLatency": False, "Disabled": False}
    checks = {
        endpoint: {"Type": "HTTPS_STR_MATCH", "FullyQualifiedDomainName": "api.example.test", "Port": 443,
                   "ResourcePath": "/healthz?full=1", "SearchString": search, "RequestInterval": 10, "FailureThreshold": 2,
                   **common, "MeasureLatency": True, "EnableSNI": True,
                   "Regions": items("Region", "eu-west-1", "us-east-1", "us-west-2")},
        alarm: {"Type": "CLOUDWATCH_METRIC", **common, "InsufficientDataHealthStatus": "LastKnownStatus",
                "AlarmIdentifier": {"Region": "us-east-1", "Name": "fixture-errors"}},
        calculated: {"Type": "CALCULATED", **common, "Inverted": True, "HealthThreshold": 1,
                     "ChildHealthChecks": items("ChildHealthCheck", endpoint, alarm)},
    }

    def health_check(identifier):
        return {"Id": identifier, "CallerReference": "fixture", "HealthCheckConfig": checks[identifier], "HealthCheckVersion": 1}

    def delegation_set(identifier):
        return {"Id": f"/delegationset/{identifier}", "CallerReference": "fixture", "NameServers": items("NameServer", *servers)}

    def query_log():
        return {"Id": log, "HostedZoneId": zone_id, "CloudWatchLogsLogGroupArn": log_group}

    hosted = {"Id": f"/hostedzone/{zone_id}", "Name": domain, "CallerReference": "fixture",
              "Config": {"Comment": "Fixture zone", "PrivateZone": False}, "ResourceRecordSetCount": 3}
    records = [(kind, {"Name": domain, "Type": kind, "TTL": 300, "ResourceRecords": items("ResourceRecord", *({"Value": v} for v in values))})
               for kind, values in (("NS", [server + "." for server in servers]),
                                    ("SOA", [f"{servers[0]}. hostmaster.example.test. 1 7200 900 1209600 86400"]), ("TXT", [spf]))]

    def respond(path, query):
        if path == f"{zone}/rrset":
            start = 0
            if "type" in query:
                kinds = [kind for kind, _ in records]
                if query.get("name") != [domain] or query["type"][0] not in kinds:
                    return None
                start = kinds.index(query["type"][0])
            return "ListResourceRecordSets", {
                "ResourceRecordSets": items("ResourceRecordSet", *(row for _, row in records[start:])), "IsTruncated": False, "MaxItems": 300}
        # Two collections continue on a second page.
        if path == f"{api}/healthcheck" and query in ({}, {"marker": ["more"]}):
            rows = [endpoint] if not query else [alarm, calculated]
            return "ListHealthChecks", {"HealthChecks": items("HealthCheck", *map(health_check, rows)), "MaxItems": 100,
                                        "IsTruncated": not query, "NextMarker": None if query else "more"}
        if path == f"{api}/delegationset" and query in ({}, {"marker": ["more"]}):
            return "ListReusableDelegationSets", {
                "DelegationSets": items("DelegationSet", delegation_set(spare if query else delegation)), "MaxItems": 100,
                "IsTruncated": not query, "NextMarker": None if query else "more"}
        if query:
            return None
        for identifier in checks:
            if path == f"{api}/healthcheck/{identifier}":
                return "GetHealthCheck", {"HealthCheck": health_check(identifier)}
            if path == f"{api}/tags/healthcheck/{identifier}":
                return "ListTagsForResource", {"ResourceTagSet": {"ResourceType": "healthcheck", "ResourceId": identifier,
                                                                  "Tags": items("Tag", {"Key": "Environment", "Value": "fixture"})}}
        for identifier in (delegation, spare):
            if path == f"{api}/delegationset/{identifier}":
                return "GetReusableDelegationSet", {"DelegationSet": delegation_set(identifier)}
        return {
            f"{api}/hostedzone": ("ListHostedZones", {"HostedZones": items("HostedZone", hosted), "IsTruncated": False, "MaxItems": 100}),
            zone: ("GetHostedZone", {"HostedZone": hosted, "DelegationSet": delegation_set(delegation)}),
            f"{zone}/dnssec": ("GetDNSSEC", {"Status": {"ServeSignature": "NOT_SIGNING"}, "KeySigningKeys": []}),
            f"{api}/tags/hostedzone/{zone_id}": ("ListTagsForResource", {"ResourceTagSet": {
                "ResourceType": "hostedzone", "ResourceId": zone_id, "Tags": []}}),
            f"{api}/queryloggingconfig": ("ListQueryLoggingConfigs", {"QueryLoggingConfigs": items("QueryLoggingConfig", query_log())}),
            f"{api}/queryloggingconfig/{log}": ("GetQueryLoggingConfig", {"QueryLoggingConfig": query_log()}),
        }.get(path)

    def handle(method, host, path, query, body):
        result = respond(path, query) if method == "GET" and not body else None
        if result is None:
            return None
        operation, fields = result
        return 200, f'<{operation}Response xmlns="https://route53.amazonaws.com{api}/">{xml(**fields)}</{operation}Response>', XML

    def identity(kind, attrs):
        if kind == "aws_route53_health_check":
            if attrs["tags"] != {"Environment": "fixture"} or attrs["type"] != checks[attrs["id"]]["Type"]:
                raise RuntimeError("health check lost its type or tags")
            if attrs["id"] == endpoint:
                if ((attrs["fqdn"], attrs["port"], attrs["resource_path"], attrs["search_string"], attrs["request_interval"],
                     attrs["failure_threshold"]) != ("api.example.test", 443, "/healthz?full=1", search, 10, 2)
                        or sorted(attrs["regions"]) != ["eu-west-1", "us-east-1", "us-west-2"] or not attrs["measure_latency"]):
                    raise RuntimeError("endpoint health check lost its target or regions")
            elif attrs["id"] == alarm:
                if ((attrs["cloudwatch_alarm_name"], attrs["cloudwatch_alarm_region"], attrs["insufficient_data_health_status"])
                        != ("fixture-errors", "us-east-1", "LastKnownStatus")):
                    raise RuntimeError("alarm health check lost its alarm")
            elif sorted(attrs["child_healthchecks"]) != [endpoint, alarm] or attrs["child_health_threshold"] != 1 or not attrs["invert_healthcheck"]:
                raise RuntimeError("calculated health check lost its children")
        elif kind == "aws_route53_delegation_set" and sorted(attrs["name_servers"]) != servers:
            raise RuntimeError("delegation set lost its name servers")
        elif kind == "aws_route53_query_log" and (attrs["zone_id"], attrs["cloudwatch_log_group_arn"]) != (zone_id, log_group):
            raise RuntimeError("query log lost its zone or log group")
        elif kind == "aws_route53_zone" and attrs["delegation_set_id"] != delegation:
            raise RuntimeError("zone lost its reusable delegation set")
        elif kind == "aws_route53_record" and attrs["type"] == "TXT" and attrs["records"] != [spf.strip('"')]:
            raise RuntimeError("SPF macro changed")
        return attrs["id"]

    expected = {
        "aws_route53_health_check": [endpoint, alarm, calculated], "aws_route53_delegation_set": [delegation, spare],
        "aws_route53_query_log": [log], "aws_route53_zone": [zone_id],
        "aws_route53_record": [f"{zone_id}_{domain}_{kind}_" for kind, _ in records]}
    reads = [*(f"{api}/healthcheck/{identifier}" for identifier in checks), *(f"{api}/tags/healthcheck/{i}" for i in checks),
             f"{api}/delegationset/{delegation}", f"{api}/delegationset/{spare}", f"{api}/queryloggingconfig/{log}"]
    result = api_case(
        key, "route53", "route53", handle, expected=expected,
        discovery=[f"{api}/healthcheck", f"{api}/delegationset", f"{api}/queryloggingconfig"], reads=reads)
    result["identity"] = identity
    result["imports"] = {(kind, identifier): identifier
                         for kind in ("aws_route53_health_check", "aws_route53_delegation_set", "aws_route53_query_log")
                         for identifier in expected[kind]}
    return result
