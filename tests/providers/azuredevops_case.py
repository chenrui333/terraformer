# SPDX-License-Identifier: Apache-2.0

from base64 import b64encode


def case(key):
    server = 'devops.fixture.test'
    organization = '/collection'
    api = organization + '/_apis'
    collection = api + '/projects'
    pat = 'synthetic-azuredevops-qualification-pat'
    # The discovery SDK uses a blank username; the provider's v7 SDK uses '_'.
    basic = [b64encode(f'{user}:{pat}'.encode()).decode() for user in ('', '_')]
    process = {'id': 'adcc42ab-9882-485e-a3ed-7678f01f66bc', 'name': 'Agile'}
    process_path = f"{api}/process/processes/{process['id']}"
    projects = [
        {'id': f'63000000-0000-4000-8000-00000000000{i}', 'name': name, 'description': f'{name} project',
         'state': 'wellFormed', 'visibility': 'private'}
        for i, name in enumerate(('Catalog', 'Checkout'), 1)
    ]
    capabilities = {'versioncontrol': {'sourceControlType': 'Git'},
                    'processTemplate': {'templateTypeId': process['id']}}
    details = {f"{collection}/{p['id']}": {**p, 'capabilities': capabilities} for p in projects}
    # Both SDKs look up these resource locations via OPTIONS before issuing GETs.
    locations = [
        {'id': uid, 'area': area, 'resourceName': resource, 'routeTemplate': template,
         'minVersion': '1.0', 'maxVersion': '7.1', 'releasedVersion': '7.1', 'resourceVersion': 4}
        for uid, area, resource, template in (
            ('e81700f7-3be2-46de-8624-2eb35882fcaa', 'location', 'resourceAreas', '_apis/{resource}'),
            ('603fe2ac-9723-48b9-88ad-09305aa6c6e1', 'core', 'projects', '_apis/{resource}/{projectId}'),
            ('93878975-88c5-4e6a-8abb-7ddd77a8a7d8', 'process', 'processes', '_apis/{area}/{resource}/{processId}'),
        )
    ]

    def route(method, host, path, query, headers, body):
        if host != server or headers.get('Authorization') not in (f'Basic {b}' for b in basic):
            return None
        if method == 'OPTIONS' and path == api:
            return 200, {'count': len(locations), 'value': locations}
        if method != 'GET':
            return None
        if path == api + '/resourceAreas':
            # Azure DevOps Server serves all areas through the collection URL.
            return 200, {'count': 0, 'value': []}
        if path == collection:
            if 'continuationToken' not in query:
                return 200, {'count': 1, 'value': projects[:1]}, {'X-MS-ContinuationToken': '1'}
            if query['continuationToken'] == ['1']:
                return 200, {'count': 1, 'value': projects[1:]}
        if path in details and query.get('includeCapabilities') == ['true']:
            return 200, details[path]
        if path == process_path:
            return 200, process
        return None

    return {
        'args': [key, '--resources=project'], 'hosts': [server],
        'env': {'AZDO_ORG_SERVICE_URL': f'https://{server}{organization}', 'AZDO_PERSONAL_ACCESS_TOKEN': pat},
        'sensitive': [pat, *basic], 'discovery': [collection], 'reads': [*details, process_path],
        'expected': {'azuredevops_project': sorted(p['id'] for p in projects)}, 'route': route,
    }
