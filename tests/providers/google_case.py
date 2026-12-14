# SPDX-License-Identifier: Apache-2.0
"""Global VPC discovery via Compute v1, refreshed by the selected Google provider."""
import json
from urllib.parse import parse_qs


def case(key):
    version = {'google': 'v1', 'google-beta': 'beta'}[key]
    project = 'terraformer-fixture'
    args = ['google', f'--projects={project}', '--regions=global', '--resources=networks']
    if key == 'google-beta':
        args.append('--provider-type=beta')

    adc = {
        'type': 'authorized_user',
        'client_id': 'fixture.apps.googleusercontent.com',
        'client_secret': 'fixture-google-client-secret',
        'refresh_token': 'fixture-google-refresh-token',
    }
    token = 'fixture-google-access-token'
    host = 'compute.googleapis.com'
    collection = f'projects/{project}/global/networks'
    discovery = f'/compute/v1/{collection}'
    refresh = f'/compute/{version}/{collection}'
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

    reads = {f'{refresh}/{name}': network(i, refresh) for i, name in enumerate(names)}

    def route(method, hostname, path, query, headers, body):
        if (method, hostname, path) == ('POST', 'oauth2.googleapis.com', '/token'):
            form = parse_qs(body.decode())
            if form.get('grant_type') != ['refresh_token'] or any(
                form.get(field) != [adc[field]] for field in ('client_id', 'client_secret', 'refresh_token')
            ):
                return None
            return 200, {'access_token': token, 'token_type': 'Bearer', 'expires_in': 3600}

        if method != 'GET' or hostname != host or headers.get('Authorization') != f'Bearer {token}':
            return None
        if path == discovery:
            page = {'kind': 'compute#networkList', 'selfLink': f'https://www.googleapis.com{discovery}'}
            if 'pageToken' not in query:
                return 200, {**page, 'items': [network(0, discovery)], 'nextPageToken': 'vpc-page-2'}
            if query['pageToken'] == ['vpc-page-2']:
                return 200, {**page, 'items': [network(1, discovery)]}
        elif path in reads:
            return 200, reads[path]
        return None

    return {
        'args': args,
        'env': {'GOOGLE_APPLICATION_CREDENTIALS': '{work}/adc.json'},
        'files': {'adc.json': json.dumps(adc)},
        'sensitive': [adc['client_secret'], adc['refresh_token'], token],
        'hosts': ['oauth2.googleapis.com', host],
        'discovery': [discovery],
        'reads': ['/token', *reads],
        # Read keeps Terraformer's name seed. Only the upstream importer rewrites
        # it to projects/{project}/global/networks/{name}; the API id is numeric.
        'expected': {'google_compute_network': names},
        'route': route,
    }
