# SPDX-License-Identifier: Apache-2.0
"""Two signed hosted zones: one has an active and an inactive key, the other replaces a key that is being deleted."""

from aws_api import ACCOUNT, XML, api_case


def case(key):
    api = "/2013-04-01"
    nameservers = [f"ns-{i}.example.test" for i in range(1, 5)]
    # Route 53 allows two keys per zone, and each needs its own KMS key.
    zones = {
        "Z0123456789ROTATE": ("rotated.example.test.", {"fixture_new": "ACTIVE", "fixture_old": "DELETING"}),
        "Z0123456789SIGNED": ("signed.example.test.", {"fixture_current": "ACTIVE", "fixture_next": "INACTIVE"}),
    }
    keys = {}
    for zone_id, (_, statuses) in zones.items():
        for name, status in statuses.items():
            keys[f"{zone_id},{name}"] = (f"arn:aws:kms:us-east-1:{ACCOUNT}:key/11111111-2222-4333-8444-{len(keys):012}", status)

    def signing_key(key_id):
        number, (kms, status) = list(keys).index(key_id), keys[key_id]
        return f"""<member><Name>{key_id.split(",")[1]}</Name><KmsArn>{kms}</KmsArn><Flag>257</Flag><SigningAlgorithmMnemonic>ECDSAP256SHA256</SigningAlgorithmMnemonic>
          <SigningAlgorithmType>13</SigningAlgorithmType><DigestAlgorithmMnemonic>SHA-256</DigestAlgorithmMnemonic><DigestAlgorithmType>2</DigestAlgorithmType>
          <KeyTag>{12000 + number}</KeyTag><DigestValue>0A1B{number}</DigestValue><PublicKey>Zml4dHVyZQ=={number}</PublicKey>
          <DSRecord>{12000 + number} 13 2 0A1B{number}</DSRecord><DNSKEYRecord>257 3 13 Zml4dHVyZQ=={number}</DNSKEYRecord>
          <Status>{status}</Status><CreatedDate>2026-01-01T00:00:00Z</CreatedDate><LastModifiedDate>2026-01-01T00:00:00Z</LastModifiedDate></member>"""

    def zone_xml(zone_id):
        return f"""<HostedZone><Id>/hostedzone/{zone_id}</Id><Name>{zones[zone_id][0]}</Name><CallerReference>fixture-{zone_id}</CallerReference>
          <Config><Comment>Signed zone</Comment><PrivateZone>false</PrivateZone></Config><ResourceRecordSetCount>1</ResourceRecordSetCount></HostedZone>"""

    servers = "".join(f"<NameServer>{ns}</NameServer>" for ns in nameservers)
    records = "".join(f"<ResourceRecord><Value>{ns}.</Value></ResourceRecord>" for ns in nameservers)
    responses = {
        f"{api}/hostedzone": ("ListHostedZones", f"<HostedZones>{''.join(map(zone_xml, zones))}</HostedZones><IsTruncated>false</IsTruncated><MaxItems>100</MaxItems>"),
        f"{api}/healthcheck": ("ListHealthChecks", "<HealthChecks/><IsTruncated>false</IsTruncated>"),
        f"{api}/queryloggingconfig": ("ListQueryLoggingConfigs", "<QueryLoggingConfigs/>"),
        f"{api}/delegationset": ("ListReusableDelegationSets", "<DelegationSets/><IsTruncated>false</IsTruncated>"),
    }
    record_sets = {}
    for zone_id, (domain, statuses) in zones.items():
        zone = f"{api}/hostedzone/{zone_id}"
        signing = "".join(signing_key(f"{zone_id},{name}") for name in statuses)
        responses[zone] = "GetHostedZone", f"{zone_xml(zone_id)}<DelegationSet><NameServers>{servers}</NameServers></DelegationSet>"
        responses[f"{zone}/dnssec"] = "GetDNSSEC", f"<Status><ServeSignature>SIGNING</ServeSignature></Status><KeySigningKeys>{signing}</KeySigningKeys>"
        responses[f"{api}/tags/hostedzone/{zone_id}"] = (
            "ListTagsForResource", f"<ResourceTagSet><ResourceType>hostedzone</ResourceType><ResourceId>{zone_id}</ResourceId><Tags/></ResourceTagSet>")
        record_sets[f"{zone}/rrset"] = f"""<ResourceRecordSets><ResourceRecordSet><Name>{domain}</Name><Type>NS</Type><TTL>172800</TTL>
          <ResourceRecords>{records}</ResourceRecords></ResourceRecordSet></ResourceRecordSets><IsTruncated>false</IsTruncated><MaxItems>100</MaxItems>"""

    def handle(method, host, path, query, body):
        if method != "GET" or body:
            return None
        if path in record_sets:
            operation, result = "ListResourceRecordSets", record_sets[path]
        elif not query and path in responses:
            operation, result = responses[path]
        else:
            return None
        return 200, f'<{operation}Response xmlns="https://route53.amazonaws.com/doc/2013-04-01/">{result}</{operation}Response>', XML

    def identity(kind, attrs):
        if kind == "aws_route53_hosted_zone_dnssec" and (attrs["hosted_zone_id"], attrs["signing_status"]) != (attrs["id"], "SIGNING"):
            raise RuntimeError("signing lost its zone or status")
        if kind == "aws_route53_key_signing_key":
            zone_id, name = attrs["id"].split(",")
            if (attrs["hosted_zone_id"], attrs["name"], attrs["key_management_service_arn"], attrs["status"]) != (zone_id, name, *keys[attrs["id"]]):
                raise RuntimeError("signing key lost its zone, KMS key or status")
        return attrs["id"]

    signing_keys = [key_id for key_id, (_, status) in keys.items() if status != "DELETING"]
    result = api_case(
        key, "route53", "route53", handle,
        expected={"aws_route53_zone": list(zones), "aws_route53_record": [f"{zone_id}_{domain}_NS_" for zone_id, (domain, _) in zones.items()],
                  "aws_route53_hosted_zone_dnssec": list(zones), "aws_route53_key_signing_key": signing_keys},
        discovery=[f"{api}/hostedzone", *record_sets, *(f"{api}/hostedzone/{zone_id}/dnssec" for zone_id in zones),
                   f"{api}/healthcheck", f"{api}/queryloggingconfig", f"{api}/delegationset"],
        reads=[read for zone_id in zones for read in (f"{api}/hostedzone/{zone_id}", f"{api}/hostedzone/{zone_id}/dnssec")])
    result.update(identity=identity, imports={**{("aws_route53_hosted_zone_dnssec", zone_id): zone_id for zone_id in zones},
                                              **{("aws_route53_key_signing_key", key_id): key_id for key_id in signing_keys}})
    return result
