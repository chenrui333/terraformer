# SPDX-License-Identifier: Apache-2.0
"""A global pass covers global and multi-region key rings. Regional and Autokey rings are not its inventory."""
from google_case import PROJECT, adc_case, pages


def case(key):
    host = 'cloudkms.googleapis.com'
    root = f'projects/{PROJECT}/locations'

    def location(name):
        return {'name': f'{root}/{name}', 'locationId': name}

    def ring(place, name):
        return {'name': f'{root}/{place}/keyRings/{name}', 'createTime': '2025-01-01T00:00:00Z'}

    def crypto(parent, name, **fields):
        path = f'{parent["name"]}/cryptoKeys/{name}'
        return {'name': path, 'purpose': 'ENCRYPT_DECRYPT', 'createTime': '2025-01-01T00:00:00Z',
                'destroyScheduledDuration': '2592000s',
                'versionTemplate': {'algorithm': 'GOOGLE_SYMMETRIC_ENCRYPTION', 'protectionLevel': 'SOFTWARE'},
                'primary': {'name': f'{path}/cryptoKeyVersions/1', 'state': 'ENABLED'}, **fields}

    apps, payments = ring('global', 'apps'), ring('us', 'payments')
    # The same key name under two rings must keep separate addresses.
    keys = {apps['name']: [crypto(apps, 'data', labels={'team': 'platform'},
                                  rotationPeriod='7776000s', nextRotationTime='2030-01-01T00:00:00Z'),
                           crypto(apps, 'config')],
            payments['name']: [crypto(payments, 'data', versionTemplate={
                'algorithm': 'GOOGLE_SYMMETRIC_ENCRYPTION', 'protectionLevel': 'HSM'})]}
    discovery = {
        (host, f'/v1/{root}'): pages('locations', [location('global'), location('us-central1')], [location('us')]),
        (host, f'/v1/{root}/global/keyRings'): pages('keyRings', [ring('global', 'autokey')], [apps]),
        (host, f'/v1/{root}/us/keyRings'): {'keyRings': [payments]},
        **{(host, f'/v1/{name}/cryptoKeys'): pages('cryptoKeys', items[:1], items[1:]) for name, items in keys.items()},
    }
    fixture = adc_case(
        key, 'kms', discovery=discovery,
        reads={(host, '/v1/' + obj['name']): obj for obj in [apps, payments, *sum(keys.values(), [])]},
        expected={
            'google_kms_key_ring': [f'{apps["name"]}|global', f'{payments["name"]}|us'],
            'google_kms_crypto_key': sorted([f'{apps["name"]}/cryptoKeys/config|{apps["name"]}|config||SOFTWARE',
                                             f'{apps["name"]}/cryptoKeys/data|{apps["name"]}|data|7776000s|SOFTWARE',
                                             f'{payments["name"]}/cryptoKeys/data|{payments["name"]}|data||HSM']),
        })

    def identity(kind, attrs):
        if kind == 'google_kms_key_ring':
            return f'{attrs["id"]}|{attrs["location"]}'
        return '|'.join([attrs['id'], attrs['key_ring'], attrs['name'], attrs['rotation_period'] or '',
                         attrs['version_template'][0]['protection_level']])

    fixture['identity'] = identity
    return fixture
