# SPDX-License-Identifier: Apache-2.0
"""Split-horizon zones share record names. Each zone keeps its own SOA and apex NS records."""
from google_case import PROJECT, SELF, adc_case, pages


def case(key):
    host = 'dns.googleapis.com'
    root = f'/dns/v1/projects/{PROJECT}/managedZones'

    def zone(name, **fields):
        return {'kind': 'dns#managedZone', 'id': str(9000 + len(name)), 'name': name, 'dnsName': 'example.org.',
                'description': 'Managed ${orders}', 'creationTime': '2025-01-01T00:00:00.000Z',
                'nameServers': ['ns-cloud-a1.googledomains.com.'], 'cloudLoggingConfig': {'enableLogging': False}, **fields}

    def record(name, kind, ttl, *data):
        return {'kind': 'dns#resourceRecordSet', 'name': name, 'type': kind, 'ttl': ttl, 'rrdatas': list(data)}

    zones = [zone('public-zone', visibility='public', dnssecConfig={'kind': 'dns#managedZoneDnsSecConfig', 'state': 'off'}),
             zone('private-zone', visibility='private', privateVisibilityConfig={
                 'networks': [{'networkUrl': f'{SELF}/global/networks/fixture-regional'}]})]
    soa = record('example.org.', 'SOA', 21600, 'ns-cloud-a1.googledomains.com. cloud-dns-hostmaster.google.com. 1 21600 3600 259200 300')
    apex = record('example.org.', 'NS', 21600, 'ns-cloud-a1.googledomains.com.', 'ns-cloud-a2.googledomains.com.')
    records = {
        'public-zone': [record('example.org.', 'A', 300, '192.0.2.10', '192.0.2.11'),
                        record('www.example.org.', 'CNAME', 300, 'example.org.'),
                        record('dev.example.org.', 'NS', 3600, 'ns1.example.net.', 'ns2.example.net.'),
                        record('example.org.', 'TXT', 600, '"v=spf1 -all"')],
        'private-zone': [record('example.org.', 'A', 60, '10.32.0.10')],
    }

    # Discovery pages the whole zone; the provider looks up one name and type.
    def rrsets(owned):
        listed = pages('rrsets', [soa, apex, *owned[:1]], owned[1:])

        def route(query):
            if 'name' not in query:
                return listed(query)
            return {'rrsets': [r for r in [soa, apex, *owned] if [r['name']] == query['name'] and [r['type']] == query['type']]}

        return route

    paths = {(host, f'{root}/{name}/rrsets'): rrsets(owned) for name, owned in records.items()}
    fixture = adc_case(
        key, 'dns', discovery={(host, root): pages('managedZones', zones[:1], zones[1:]), **paths},
        reads={**paths, **{(host, f'{root}/{z["name"]}'): z for z in zones}},
        expected={
            'google_dns_managed_zone': ['private-zone|example.org.|private', 'public-zone|example.org.|public'],
            'google_dns_record_set': sorted(f'{name}/{r["name"]}/{r["type"]}|{r["ttl"]}|{",".join(r["rrdatas"])}'
                                            for name, owned in records.items() for r in owned),
        })

    def identity(kind, attrs):
        if kind == 'google_dns_managed_zone':
            return f'{attrs["id"]}|{attrs["dns_name"]}|{attrs["visibility"]}'
        return f'{attrs["id"]}|{attrs["ttl"]}|{",".join(attrs["rrdatas"])}'

    fixture['identity'] = identity
    return fixture
