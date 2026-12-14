# SPDX-License-Identifier: Apache-2.0

from aws_api import XML, api_case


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
    rrsets = [
        (domain, "NS", 172800, [ns + "." for ns in nameservers]),
        (domain, "SOA", 900, [f"{nameservers[0]}. hostmaster.example.test. 1 7200 900 1209600 86400"]),
        ("api." + domain, "A", 300, ["192.0.2.10", "192.0.2.11"]),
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
        # Discovery follows NextRecordName/Type. Provider refresh seeks one exact RRset.
        start = 0
        if "name" in query or "type" in query:
            for start, (name, kind, _, _) in enumerate(rrsets):
                if query.get("name") == [name] and query.get("type") == [kind]:
                    break
            else:
                return None
        limit = 1 if query.get("maxitems") == ["1"] else 2
        end = start + limit
        page = []
        for name, kind, ttl, values in rrsets[start:end]:
            items = "".join(f"<ResourceRecord><Value>{value}</Value></ResourceRecord>" for value in values)
            page.append(f"""<ResourceRecordSet><Name>{name}</Name><Type>{kind}</Type><TTL>{ttl}</TTL>
              <ResourceRecords>{items}</ResourceRecords></ResourceRecordSet>""")
        cursor = "<IsTruncated>false</IsTruncated>"
        if end < len(rrsets):
            name, kind, _, _ = rrsets[end]
            cursor = (f"<IsTruncated>true</IsTruncated><NextRecordName>{name}</NextRecordName>"
                      f"<NextRecordType>{kind}</NextRecordType>")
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

    # The seeded read ID keeps the DNS trailing dot and the empty set identifier.
    return api_case(
        key, "route53", "route53", handle,
        expected={"aws_route53_zone": [zone_id],
                  "aws_route53_record": sorted(f"{zone_id}_{name}_{kind}_" for name, kind, _, _ in rrsets)},
        discovery=[zones, records], reads=[zone, records, tags],
    )
