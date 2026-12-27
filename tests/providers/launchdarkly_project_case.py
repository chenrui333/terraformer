# SPDX-License-Identifier: Apache-2.0
"""A project and its environment, which both return the SDK keys."""


def case(key):
    token = 'fixture-launchdarkly-token-only'
    api = 'app.launchdarkly.com'
    sdk, mobile = 'synthetic-sdk-key', 'synthetic-mobile-key'
    environment = dict(_id='65aa00000000000000000002', key='production', name='Production', color='417505', apiKey=sdk, mobileKey=mobile,
                       defaultTtl=0, secureMode=False, defaultTrackEvents=False, requireComments=False, confirmChanges=False, critical=True,
                       tags=['fixture'], _links={}, _pubnub={'channel': 'fixture', 'cipherKey': 'fixture'})
    base = '/api/v2/projects'
    detail = f'{base}/fixture'
    environments = f'{detail}/environments'
    project = dict(_id='65aa00000000000000000003', key='fixture', name='Fixture', tags=['fixture'], includeInSnippetByDefault=False,
                   defaultClientSideAvailability={'usingMobileKey': False, 'usingEnvironmentId': False}, _links={},
                   requireViewAssociationForNewFlags=False, requireViewAssociationForNewSegments=False)

    # An account without this beta feature. The provider then imports the environment, which skips this read.
    approvals = '/api/v2/approval-requests/projects/fixture/settings'

    def route(method, host, path, query, headers, body):
        if method != 'GET' or host != api:
            return None
        if headers.get('Authorization') != token:
            return 401, {'code': 'unauthorized', 'message': 'unauthorized'}
        if path == base:
            return 200, dict(items=[project], totalCount=1, _links={})
        if path == environments:
            return 200, dict(items=[environment], totalCount=1, _links={})
        if path == approvals:
            return 404, {'code': 'not_found', 'message': 'not found'}
        return {detail: (200, project), f'{environments}/production': (200, environment)}.get(path)

    return dict(args=[key, '--resources=project,environment'], hosts=[api], env={'LAUNCHDARKLY_ACCESS_TOKEN': token},
                sensitive=[token, sdk, mobile], route=route, discovery=[base, environments], reads=[detail, f'{environments}/production'],
                expected={'launchdarkly_project': ['fixture'], 'launchdarkly_environment': ['fixture/production']})
