# SPDX-License-Identifier: Apache-2.0

from aws_api import XML, adoptable, api_case


def case(key):
    api = "/2013-04-01"
    zones = f"{api}/hostedzone"
    zone_id = "Z0123456789EXAMPLE"
    zone = f"{zones}/{zone_id}"
    tags = f"{api}/tags/hostedzone/{zone_id}"
    records = f"{zone}/rrset"
    domain = "fixture.example.test."
    nameservers = [f"ns-{i}.example.test" for i in range(1, 5)]
    ns_xml = "".join(f"<NameServer>{ns}</NameServer>" for ns in nameservers)

    def values(ttl, *items):
        records_xml = "".join(f"<ResourceRecord><Value>{v}</Value></ResourceRecord>" for v in items)
        return f"<TTL>{ttl}</TTL><ResourceRecords>{records_xml}</ResourceRecords>"

    edge = "d123example.cloudfront.net"
    rrsets = [
        (domain, "NS", "", values(172800, *(ns + "." for ns in nameservers))),
        (domain, "SOA", "", values(900, f"{nameservers[0]}. hostmaster.example.test. 1 7200 900 1209600 86400")),
        ("api." + domain, "A", "", values(300, "192.0.2.10", "192.0.2.11")),
        ("app." + domain, "A", "blue", "<Weight>100</Weight>" + values(60, "192.0.2.20")),
        ("app." + domain, "A", "green", "<Weight>0</Weight>" + values(60, "192.0.2.21")),
        ("assets." + domain, "A", "", f"""<AliasTarget><HostedZoneId>Z2FDTNDATAQYW2</HostedZoneId>
          <DNSName>{edge}.</DNSName><EvaluateTargetHealth>false</EvaluateTargetHealth></AliasTarget>"""),
        ("geo." + domain, "A", "default", "<GeoLocation><CountryCode>*</CountryCode></GeoLocation>" + values(60, "192.0.2.30")),
        ("regional." + domain, "A", "west", "<Region>us-west-2</Region>" + values(60, "192.0.2.40")),
    ]
    zone_xml = f"""<HostedZone><Id>/hostedzone/{zone_id}</Id><Name>{domain}</Name>
      <CallerReference>fixture-zone</CallerReference><Config><Comment>Fixture zone</Comment><PrivateZone>false</PrivateZone></Config>
      <ResourceRecordSetCount>{len(rrsets)}</ResourceRecordSetCount></HostedZone>"""
    responses = {
        zones: ("ListHostedZones", f"<HostedZones>{zone_xml}</HostedZones><IsTruncated>false</IsTruncated><MaxItems>100</MaxItems>"),
        zone: ("GetHostedZone", f"{zone_xml}<DelegationSet><NameServers>{ns_xml}</NameServers></DelegationSet>"),
        tags: ("ListTagsForResource", f"""<ResourceTagSet><ResourceType>hostedzone</ResourceType><ResourceId>{zone_id}</ResourceId>
          <Tags><Tag><Key>Environment</Key><Value>fixture</Value></Tag></Tags></ResourceTagSet>"""),
        f"{zone}/dnssec": ("GetDNSSEC", "<Status><ServeSignature>NOT_SIGNING</ServeSignature></Status><KeySigningKeys/>"),
        f"{api}/healthcheck": ("ListHealthChecks", "<HealthChecks/><IsTruncated>false</IsTruncated>"),
        f"{api}/queryloggingconfig": ("ListQueryLoggingConfigs", "<QueryLoggingConfigs/>"),
        f"{api}/delegationset": ("ListReusableDelegationSets", "<DelegationSets/><IsTruncated>false</IsTruncated>"),
    }

    def record_page(query):
        # Discovery splits the weighted pair across pages. The provider starts
        # at the first record of the requested name/type and matches the set ID.
        start = 0
        if "name" in query or "type" in query:
            for start, (name, kind, identifier, _) in enumerate(rrsets):
                if (query.get("name") == [name] and query.get("type") == [kind]
                        and query.get("identifier", [identifier]) == [identifier]):
                    break
            else:
                return None
        limit = int(query.get("maxitems", ["2"])[0])
        end = start + limit
        page = []
        for name, kind, identifier, data in rrsets[start:end]:
            item_id = f"<SetIdentifier>{identifier}</SetIdentifier>" if identifier else ""
            page.append(f"<ResourceRecordSet><Name>{name}</Name><Type>{kind}</Type>{item_id}{data}</ResourceRecordSet>")
        cursor = "<IsTruncated>false</IsTruncated>"
        if end < len(rrsets):
            name, kind, identifier, _ = rrsets[end]
            cursor = (f"<IsTruncated>true</IsTruncated><NextRecordName>{name}</NextRecordName>"
                      f"<NextRecordType>{kind}</NextRecordType>")
            if identifier:
                cursor += f"<NextRecordIdentifier>{identifier}</NextRecordIdentifier>"
        return f"<ResourceRecordSets>{''.join(page)}</ResourceRecordSets>{cursor}<MaxItems>{limit}</MaxItems>"

    def handle(method, host, path, query, body):
        if method != "GET" or body:
            return None
        if path == records:
            operation = "ListResourceRecordSets"
            result = record_page(query)
            if result is None:
                return None
        elif not query and path in responses:
            operation, result = responses[path]
        else:
            return None
        return 200, (f'<{operation}Response xmlns="https://route53.amazonaws.com{api}/">'
                     f'{result}</{operation}Response>'), XML

    def identity(kind, attrs):
        if kind == "aws_route53_zone":
            if (attrs["zone_id"] != zone_id or attrs["name"].rstrip(".") != domain.rstrip(".")
                    or sorted(attrs["name_servers"]) != nameservers or attrs.get("vpc")):
                raise RuntimeError("wrong public hosted zone identity or delegation")
        if kind == "aws_route53_record":
            identifier = attrs.get("set_identifier")
            if identifier in ("blue", "green"):
                weight = attrs["weighted_routing_policy"][0]["weight"]
                if weight != {"blue": 100, "green": 0}[identifier]:
                    raise RuntimeError("Route 53 mixed up weighted siblings")
            if attrs["name"] == "assets." + domain.rstrip("."):
                if attrs["alias"][0]["name"] != edge or attrs["alias"][0]["evaluate_target_health"]:
                    raise RuntimeError("lost CloudFront alias settings")
            if identifier == "west" and attrs["latency_routing_policy"][0]["region"] != "us-west-2":
                raise RuntimeError("lost latency region")
            if identifier == "default" and attrs["geolocation_routing_policy"][0]["country"] != "*":
                raise RuntimeError("lost geolocation fallback")
        return attrs["id"]

    # The seeded read ID keeps the DNS trailing dot and the set identifier.
    result = api_case(
        key, "route53", "route53", handle,
        expected={"aws_route53_zone": [zone_id],
                  "aws_route53_record": sorted(f"{zone_id}_{name}_{kind}_{identifier}" for name, kind, identifier, _ in rrsets)},
        discovery=[zones, records, f"{zone}/dnssec", f"{api}/healthcheck", f"{api}/queryloggingconfig", f"{api}/delegationset"],
        reads=[zone, records, tags],
    )
    result["identity"] = identity
    result["imports"] = {("aws_route53_zone", zone_id): zone_id}
    return adoptable(result, {"aws_route53_zone": [zone_id]})
