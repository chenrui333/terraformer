# SPDX-License-Identifier: Apache-2.0
"""Regional repositories, excluding the image store that Cloud Functions owns."""
from google_case import PROJECT, REGION, adc_case, pages


def case(key):
    host = 'artifactregistry.googleapis.com'
    parent = f'projects/{PROJECT}/locations/{REGION}/repositories'

    def repository(name, kind, **fields):
        return {'name': f'{parent}/{name}', 'format': kind, 'mode': 'STANDARD_REPOSITORY',
                'createTime': '2025-01-01T00:00:00.000000Z', 'updateTime': '2025-01-01T00:00:00.000000Z',
                'registryUri': f'{REGION}-docker.pkg.dev/{PROJECT}/{name}', 'satisfiesPzi': True, **fields}

    repositories = [
        repository('images', 'DOCKER', description='Service ${images}', labels={'team': 'platform'},
                   dockerConfig={'immutableTags': True}, cleanupPolicyDryRun=True, cleanupPolicies={
                       'recent': {'id': 'recent', 'action': 'KEEP', 'mostRecentVersions': {'keepCount': 10}},
                       'stale': {'id': 'stale', 'action': 'DELETE', 'condition': {'tagState': 'UNTAGGED', 'olderThan': '2592000s'}}}),
        repository('hub', 'DOCKER', mode='REMOTE_REPOSITORY', remoteRepositoryConfig={
            'description': 'Docker Hub', 'dockerRepository': {'publicRepository': 'DOCKER_HUB'}}),
        repository('packages', 'NPM'),
    ]
    managed = repository('gcf-artifacts', 'DOCKER', labels={'goog-managed-by': 'cloudfunctions'})
    fixture = adc_case(
        key, 'artifactRegistry', region=REGION,
        discovery={(host, f'/v1/{parent}'): pages('repositories', [managed, repositories[0]], repositories[1:])},
        reads={(host, '/v1/' + r['name']): r for r in repositories},
        expected={'google_artifact_registry_repository': [
            f'{parent}/hub|DOCKER|REMOTE_REPOSITORY||', f'{parent}/images|DOCKER|STANDARD_REPOSITORY|recent,stale|platform',
            f'{parent}/packages|NPM|STANDARD_REPOSITORY||']})

    def identity(kind, attrs):
        return '|'.join([attrs['id'], attrs['format'], attrs['mode'],
                         ','.join(sorted(p['id'] for p in attrs['cleanup_policies'])), (attrs['labels'] or {}).get('team', '')])

    fixture['identity'] = identity
    return fixture
