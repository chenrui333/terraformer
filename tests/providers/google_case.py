# SPDX-License-Identifier: Apache-2.0
"""Shared Google ADC exchange and paginated global VPC discovery."""
import json
from urllib.parse import parse_qs


PROJECT = 'terraformer-fixture'
COMPUTE = 'compute.googleapis.com'
REGION = 'us-central1'
ZONES = (f'{REGION}-a', f'{REGION}-b')
COMPUTE_ROOT = f'/compute/v1/projects/{PROJECT}'
SELF = f'https://www.googleapis.com{COMPUTE_ROOT}'


def pages(field, first, second):
    token = f'{field}-continuation'

    def page(query):
        if 'pageToken' not in query:
            return {field: first, 'nextPageToken': token}
        if query['pageToken'] == [token]:
            return {field: second}
        return None

    return page


def adc_case(key, resources, *, discovery, reads, expected, region='global', lookups=None):
    args = ['google', f'--projects={PROJECT}', f'--regions={region}', f'--resources={resources}']
    if key == 'google-beta':
        args.append('--provider-type=beta')

    adc = {
        'type': 'authorized_user',
        'client_id': 'fixture.apps.googleusercontent.com',
        'client_secret': 'fixture-google-client-secret',
        'refresh_token': 'fixture-google-refresh-token',
    }
    token = 'fixture-google-access-token'
    routes = {**(lookups or {}), **discovery, **reads}
    if region != 'global':
        # Bootstrap is Terraformer-only. Deny inventory, not provider initialization.
        routes[COMPUTE, f'{COMPUTE_ROOT}/regions/{region}'] = {
            'name': region, 'zones': [f'{SELF}/zones/{zone}' for zone in ZONES],
        }

    def route(method, hostname, path, query, headers, body):
        if (method, hostname, path) == ('POST', 'oauth2.googleapis.com', '/token'):
            form = parse_qs(body.decode())
            if form.get('grant_type') != ['refresh_token'] or any(
                form.get(field) != [adc[field]] for field in ('client_id', 'client_secret', 'refresh_token')
            ):
                return None
            return 200, {'access_token': token, 'token_type': 'Bearer', 'expires_in': 3600}

        if headers.get('Authorization') != f'Bearer {token}':
            return None
        if hostname == 'cloudresourcemanager.googleapis.com' and path == f'/v1/projects/{PROJECT}:getIamPolicy':
            if method != 'POST' or json.loads(body) != {'options': {'requestedPolicyVersion': 3}}:
                return None
        elif method != 'GET':
            return None
        data = routes.get((hostname, path))
        if callable(data):
            data = data(query)
        return (200, data) if data is not None else None

    return {
        'args': args,
        'env': {'GOOGLE_APPLICATION_CREDENTIALS': '{work}/adc.json'},
        'files': {'adc.json': json.dumps(adc)},
        'sensitive': [adc['client_secret'], adc['refresh_token'], token],
        'hosts': ['oauth2.googleapis.com', *sorted({host for host, _ in routes})],
        'discovery': [path for _, path in discovery],
        'reads': ['/token', *(path for _, path in reads)],
        'expected': expected,
        'route': route,
    }


def case(key):
    version = {'google': 'v1', 'google-beta': 'beta'}[key]
    discovery = f'{COMPUTE_ROOT}/global/networks'
    refresh = f'/compute/{version}/projects/{PROJECT}/global/networks'
    names = ['fixture-global', 'fixture-regional']

    def network(index, path):
        name = names[index]
        return {
            'kind': 'compute#network',
            'id': str(1234567890123456789 + index),
            'name': name,
            'selfLink': f'https://www.googleapis.com{path}/{name}',
            'description': f'Custom VPC {name}',
            'autoCreateSubnetworks': False,
            'mtu': 1460 if index == 0 else 1500,
            'networkFirewallPolicyEnforcementOrder': 'AFTER_CLASSIC_FIREWALL',
            'routingConfig': {
                'routingMode': 'GLOBAL' if index == 0 else 'REGIONAL',
                'bgpBestPathSelectionMode': 'STANDARD',
                'bgpAlwaysCompareMed': True,
                'bgpInterRegionCost': 'DEFAULT',
            },
        }

    def networks(query):
        page = {'kind': 'compute#networkList', 'selfLink': f'https://www.googleapis.com{discovery}'}
        if 'pageToken' not in query:
            return {**page, 'items': [network(0, discovery)], 'nextPageToken': 'vpc-page-2'}
        if query['pageToken'] == ['vpc-page-2']:
            return {**page, 'items': [network(1, discovery)]}
        return None

    # Read keeps Terraformer's name seed. Only the upstream importer rewrites
    # it to projects/{project}/global/networks/{name}; the API id is numeric.
    return adc_case(key, 'networks', discovery={(COMPUTE, discovery): networks},
                    reads={(COMPUTE, f'{refresh}/{name}'): network(i, refresh) for i, name in enumerate(names)},
                    expected={'google_compute_network': names})
