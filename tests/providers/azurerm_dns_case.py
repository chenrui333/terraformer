# SPDX-License-Identifier: Apache-2.0
"""Public zones with equal record names. ARM lists them under "dnszones", which AzureRM cannot parse."""
from azurerm_case import BASE, GROUPS, arm_case


def case(key):
    version = '2018-05-01'
    zones, discovery, reads, expected = [], {}, [], {}

    def add(kind, value):
        expected.setdefault('azurerm_' + kind, []).append(value)

    for group, name in (('apps', 'example.org'), ('shared', 'example.net')):
        zone_id = f'{BASE}/resourceGroups/{group}/providers/Microsoft.Network/dnsZones/{name}'
        zone = {'id': zone_id, 'name': name, 'type': 'Microsoft.Network/dnszones', 'location': 'global',
                'tags': {'environment': 'qualification'},
                'properties': {'numberOfRecordSets': 6, 'maxNumberOfRecordSets': 10000, 'zoneType': 'Public',
                               'nameServers': ['ns1-01.azure-dns.com.', 'ns2-01.azure-dns.net.']}}

        def record(kind, label, ttl, **data):
            return {'id': f'{zone_id}/{kind}/{label}', 'name': label, 'type': 'Microsoft.Network/dnszones/' + kind,
                    'properties': {'TTL': ttl, 'fqdn': f'{label}.{name}.', 'provisioningState': 'Succeeded', **data}}

        soa = record('SOA', '@', 3600, SOARecord={
            'email': 'azuredns-hostmaster.microsoft.com', 'expireTime': 2419200, 'host': 'ns1-01.azure-dns.com.',
            'minimumTTL': 300, 'refreshTime': 3600, 'retryTime': 300, 'serialNumber': 1})
        apex = record('NS', '@', 172800, NSRecords=[{'nsdname': 'ns1-01.azure-dns.com.'}])
        owned = [record('A', 'www', 300, ARecords=[{'ipv4Address': '192.0.2.10'}, {'ipv4Address': '192.0.2.11'}]),
                 record('CNAME', 'shop', 600, CNAMERecord={'cname': 'www.' + name}),
                 record('TXT', '@', 900, TXTRecords=[{'value': ['v=spf1 -all']}], metadata={'owner': 'mail'}),
                 record('NS', 'dev', 3600, NSRecords=[{'nsdname': 'ns1.example.com.'}, {'nsdname': 'ns2.example.com.'}])]
        listed = [{**r, 'id': r['id'].replace('/resourceGroups/', '/resourcegroups/').replace('/dnsZones/', '/dnszones/')}
                  for r in [soa, apex, *owned]]
        zones.append({**zone, 'id': zone_id.replace('/dnsZones/', '/dnszones/')})
        discovery[zone_id + '/all'] = (version, listed[:3], listed[3:])
        reads += [zone, soa, *owned]
        add('dns_zone', f'{zone_id}|azuredns-hostmaster.microsoft.com')
        add('dns_a_record', f'{zone_id}/A/www|{name}|300|192.0.2.10,192.0.2.11')
        add('dns_cname_record', f'{zone_id}/CNAME/shop|{name}|600|www.{name}')
        add('dns_txt_record', f'{zone_id}/TXT/@|{name}|900|v=spf1 -all')
        add('dns_ns_record', f'{zone_id}/NS/dev|{name}|3600|ns1.example.com.,ns2.example.com.')
    node = {**zones[0], 'id': GROUPS[1]['id'] + '/providers/Microsoft.Network/dnszones/example.org'}
    discovery[f'{BASE}/providers/Microsoft.Network/dnszones'] = (version, zones[:1], [*zones[1:], node])
    owned = [{**GROUPS[0], 'id': f'{BASE}/resourceGroups/{name}', 'name': name} for name in ('apps', 'shared')]
    discovery[BASE + '/resourcegroups'] = ('2025-04-01', [GROUPS[1]], owned)
    fixture = arm_case(['--resources=dns'], discovery, version, reads, expected)

    def identity(kind, attrs):
        if kind == 'azurerm_dns_zone':
            return f'{attrs["id"]}|{attrs["soa_record"][0]["email"]}'
        values = [attrs['record']] if kind == 'azurerm_dns_cname_record' else attrs.get('records', attrs.get('record'))
        if kind == 'azurerm_dns_txt_record':
            values = [r['value'] for r in values]
        return f'{attrs["id"]}|{attrs["zone_name"]}|{attrs["ttl"]}|{",".join(sorted(values))}'

    fixture['identity'] = identity
    return fixture
