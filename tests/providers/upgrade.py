# SPDX-License-Identifier: Apache-2.0
"""Compare the output of older releases with this source, for the same live objects.

Each case imports once with each released version and once with the new build. It
reviews both outputs from files, then with plans made as docs/upgrade-review.md
says. Cases with `later` do it again after an object was deleted and another
one changed. upgrade_expected.json has all findings and gaps.

upgrade.sha256 pins the released binaries. A version of VERSIONS takes part as
soon as this file has its checksums. RELEASE.md has the command to add them.
`--report LOG` turns the output of a run into a short page for a maintainer.
"""
import argparse
from collections import Counter
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import time

from aws_api import ACCOUNT, REGION, query_case
from aws_json import json_case
from aws_xml import items, xml
import functional

BIN = functional.BIN
EXPECTED = Path(__file__).with_name('upgrade_expected.json')
CHECKSUMS = Path(__file__).with_name('upgrade.sha256')
PINNED = {line.split()[1].split('/')[0] for line in CHECKSUMS.read_text().splitlines()}
VERSIONS = ['v0.21.0', 'v0.22.0', 'v0.23.0', 'v0.24.0']
RELEASES = [version for version in VERSIONS if version in PINNED]  # A case can name others that wrote something special.


def later(case, answer):
    """answer sees each request of the changed world first. None keeps the old response."""
    route, case['changed'] = case['route'], False

    def routed(*request):
        response = answer(*request) if case['changed'] else None
        return route(*request) if response is None else response

    case.update(route=routed, later=True)
    return case


def aws_network():
    """Connected folders: a subnet reads the ID of its VPC from the state next to it."""
    vpc, subnet = functional.fixture('aws_vpc'), functional.fixture('aws_network_subnet')
    first, second = vpc['route'], subnet['route']
    case = {**vpc, 'args': ['--resources=vpc,subnet' if arg == '--resources=vpc' else arg for arg in vpc['args']],
            'programs': SPLIT, 'route': lambda *request: first(*request) or second(*request)}
    gone = b'subnet-0123456789abcdef1'

    def answer(method, host, path, query, headers, body):
        if b'Action=DescribeSubnets' in body and gone in body:
            return 400, ('<Response><Errors><Error><Code>InvalidSubnetID.NotFound</Code><Message>not found</Message></Error></Errors>'
                         '<RequestID>fixture</RequestID></Response>'), {'Content-Type': 'text/xml'}
        if b'Action=DescribeSubnets' in body and b'subnets-2' in body:
            return 200, '<DescribeSubnetsResponse xmlns="http://ec2.amazonaws.com/doc/2016-11-15/"><subnetSet/></DescribeSubnetsResponse>', \
                {'Content-Type': 'application/xml'}
        if b'Action=DescribeVpcs' in body and (response := first(method, host, path, query, headers, body)):
            status, text, *rest = response
            return status, text.replace('<value>fixture</value>', '<value>renamed</value>'), *rest
        return None

    return later(case, answer)


def aws_databases():
    """RDS, DocumentDB and Neptune answer from one list. 0.21.0 did not tell them apart."""
    kms = f'arn:aws:kms:{REGION}:{ACCOUNT}:key/11111111-2222-3333-4444-555555555555'
    engines = {'fixture-aurora-a': ('aurora-mysql', '8.0.mysql_aurora.3.10.0', 3306), 'fixture-aurora-b': ('aurora-postgresql', '16.4', 5432),
               'fixture-documents': ('docdb', '5.0.0', 27017), 'fixture-graph': ('neptune', '1.3.2.1', 8182)}
    changed = False

    def cluster(name):
        engine, version, port = engines[name]
        return {
            'DBClusterIdentifier': name, 'DBClusterArn': f'arn:aws:rds:{REGION}:{ACCOUNT}:cluster:{name}', 'Engine': engine,
            'EngineVersion': version, 'Port': port, 'Status': 'available', 'EngineMode': 'provisioned',
            'DbClusterResourceId': f'cluster-{name.upper()}', 'AllocatedStorage': 1, 'StorageEncrypted': True, 'KmsKeyId': kms,
            'AvailabilityZones': items('AvailabilityZone', *(REGION + zone for zone in 'abc')), 'MasterUsername': 'fixture_admin',
            'BackupRetentionPeriod': 14 if changed and name == 'fixture-aurora-a' else 7, 'DBSubnetGroup': 'fixture-private',
            'DBClusterParameterGroup': 'fixture-' + engine, 'DeletionProtection': True, 'NetworkType': 'IPV4', 'DatabaseInsightsMode': 'standard',
            'HostedZoneId': 'Z1FIXTURE', 'Endpoint': f'{name}.cluster.example.test', 'ReaderEndpoint': f'{name}.cluster-ro.example.test',
            'PreferredBackupWindow': '03:00-03:30', 'PreferredMaintenanceWindow': 'sun:04:00-sun:04:30',
            'VpcSecurityGroups': items('VpcSecurityGroupMembership', {'VpcSecurityGroupId': 'sg-0123456789abcdef0', 'Status': 'active'}),
            'TagList': items('Tag', {'Key': 'Environment', 'Value': 'fixture'}),
        }

    def respond(action, params):
        nonlocal changed
        changed = case['changed']
        live = [name for name in engines if not (changed and name == 'fixture-aurora-b')]
        if action == 'DescribeDBClusters':
            if name := params.get('DBClusterIdentifier'):
                live = [name] if name in live else []
                if not live:
                    return 404, ('<ErrorResponse><Error><Type>Sender</Type><Code>DBClusterNotFoundFault</Code><Message>not found</Message></Error>'
                                 '<RequestId>fixture</RequestId></ErrorResponse>'), {'Content-Type': 'text/xml'}
            elif params.get('Filters.Filter.1.Name') == 'engine':
                live = [name for name in live if engines[name][0] in params.values()]
            return xml(DBClusters=items('DBCluster', *map(cluster, live)))
        if action == 'ListTagsForResource':
            return xml(TagList=items('Tag', {'Key': 'Environment', 'Value': 'fixture'}))
        return ''  # no other object exists

    case = query_case('aws', 'rds,docdb,neptune', 'rds', respond, expected={}, discovery=[], reads=[])
    case.update(programs=SPLIT, apply=True)
    return later(case, lambda *request: None)


def aws_sqs():
    case = functional.fixture('aws_sqs')
    inner = case['route']

    def answer(method, host, path, query, headers, body):
        generated = 'fixture-20240102030405000000000001'
        operation = headers.get('X-Amz-Target', '').partition('.')[2]
        if operation == 'ListQueues' and b'page-2' in body:
            status, data, *rest = inner(method, host, path, query, headers, body)
            return status, {'QueueUrls': [url for url in data['QueueUrls'] if not url.endswith(generated)]}, *rest
        if operation and generated.encode() in body:
            return (400, {'__type': 'com.amazonaws.sqs#QueueDoesNotExist', 'message': 'The specified queue does not exist.'},
                    {'X-Amzn-Query-Error': 'AWS.SimpleQueueService.NonExistentQueue;Sender'})
        if operation == 'GetQueueAttributes' and b'fixture-orders"' in body and (response := inner(method, host, path, query, headers, body)):
            status, data, *rest = response
            if 'DelaySeconds' in data['Attributes']:
                data = {'Attributes': {**data['Attributes'], 'DelaySeconds': '60'}}
            return status, data, *rest
        return None

    return later(case, answer)


def opal():
    """Two channels share a name, so 0.21.0 and newer releases give them different addresses.

    The provider fails if a channel is gone, so none is deleted.
    """
    case = functional.fixture('opal')
    collection, token = case['discovery'][0], case['sensitive'][0]

    def respond(changed):
        def answer(method, host, path, query, headers, body):
            if method != 'GET' or headers.get('Authorization') != f'Bearer {token}':
                return None
            names = {1: 'access-reviews', 2: 'access-reviews', 3: 'incidents'}
            channels = {f'{collection}/5beb0517-567d-4b36-ab97-00000000000{number}': {
                'message_channel_id': f'5beb0517-567d-4b36-ab97-00000000000{number}', 'third_party_provider': 'SLACK',
                'remote_id': f'C000000000{number}', 'name': name, 'is_private': changed and number == 3} for number, name in names.items()}
            if path == collection:
                return 200, {'channels': list(channels.values())}
            return (200, channels[path]) if path in channels else (404, {'message': 'not found'})
        return answer

    def advice(old, new):
        """Follow the report: moved blocks for new names and an import block for a new object."""
        folder = Path('opal/message_channel')
        path, config = old / folder / 'terraform.tfstate', old / folder / 'message_channel.tf'
        before, after = (json.loads((side / folder / 'terraform.tfstate').read_text())['resources'] for side in (old, new))
        ids = {resource['instances'][0]['attributes']['id'][-1]: resource['name'] for resource in after}
        blocks = f"""
import {{
  to = opal_message_channel.{ids['3']}
  id = "5beb0517-567d-4b36-ab97-000000000003"
}}
"""
        kept = []
        for resource in before:
            number = resource['instances'][0]['attributes']['id'][-1]
            if number == '3':
                text = config.read_text()
                start = text.index(f'resource "opal_message_channel" "{resource["name"]}"')
                config.write_text(text[:start] + text[text.index('\n}\n', start) + 3:])
                continue
            if number == '2':
                resource['instances'][0]['status'] = 'tainted'
            kept.append(resource)
            blocks += f"""
moved {{
  from = opal_message_channel.{resource['name']}
  to   = opal_message_channel.{ids[number]}
}}
"""
        path.write_text(json.dumps({**json.loads(path.read_text()), 'resources': kept}))
        (new / folder / 'upgrade.tf').write_text(blocks)

    case.update(route=respond(False), advice=advice)
    return later(case, respond(True))


def cloudflare():
    case = functional.fixture('cloudflare')
    inner, issuer = case['route'], 'd' * 32

    def answer(method, host, path, query, headers, body):
        if path.endswith(issuer):
            return 404, {'success': False, 'errors': [{'code': 81044, 'message': 'Record does not exist.'}], 'messages': [], 'result': None}
        if '/dns_records' not in path or (response := inner(method, host, path, query, headers, body)) is None:
            return None
        status, data = response
        listed = isinstance(data['result'], list)
        records = [{**record, 'ttl': 600} for record in (data['result'] if listed else [data['result']]) if record['id'] != issuer]
        data = {**data, 'result': records if listed else records[0]}
        if listed:
            data['result_info'] = {**data['result_info'], 'count': 1, 'total_count': 1}
        return status, data

    return later(case, answer)


def cloudflare_firewall():
    """0.20.0 imported filters. Cloudflare has ended their API since.

    It also listed firewall rules and rate limits, but it stopped with an error at each of them."""
    from cloudflare_case import ZONE, ZONES, cloudflare_case

    zone, retired = f"{ZONES}/{ZONE['id']}", False
    filters = {'id': '1' * 32, 'expression': 'ip.src eq 192.0.2.1', 'paused': False, 'description': 'Office'}
    access = {'id': '4' * 32, 'mode': 'block', 'notes': 'Office', 'allowed_modes': ['block', 'challenge'], 'configuration': {'target': 'ip', 'value': '192.0.2.1'},
              'scope': {'id': ZONE['id'], 'type': 'zone', 'name': 'example.test'}, 'created_on': '2025-01-01T00:00:00Z', 'modified_on': '2025-01-01T00:00:00Z'}
    lists = {ZONES: [ZONE], f'{zone}/firewall/rules': [], f'{zone}/rate_limits': [], f'{zone}/firewall/access_rules/rules': [access], f'{zone}/firewall/lockdowns': [],
             f"/client/v4/accounts/{ZONE['account']['id']}/firewall/access_rules/rules": []}

    def get(path, query):
        rows = {**lists, **({} if retired else {f'{zone}/filters': [filters]})}
        if path in rows:
            return {'result': rows[path], 'result_info': {'page': 1, 'per_page': 50, 'count': len(rows[path]), 'total_count': len(rows[path]), 'total_pages': 1}}
        return next(({'result': row} for name, items in rows.items() for row in items if path == f"{name}/{row['id']}"), None)

    def between():  # From here on, this service answers 404 for a filter.
        nonlocal retired
        retired = True

    case = cloudflare_case('cloudflare', 'firewall', {}, [], [], get, account=True)
    case.update(versions=['v0.20.0'], between=between)
    return case


def aws_organizations():
    """0.20.0 wrote the organization once for each account, with the ID of that account."""
    organization, root, unit, member = 'o-fixture1234', 'r-fix1', 'ou-fix1-11111111', '210987654321'
    prefix = f'arn:aws:organizations::{ACCOUNT}'
    policies = [{'Type': 'SERVICE_CONTROL_POLICY', 'Status': 'ENABLED'}]
    accounts = {number: {'Id': number, 'Arn': f'{prefix}:account/{organization}/{number}', 'Name': name, 'Email': f'{name}@example.test',
                         'Status': 'ACTIVE', 'State': 'ACTIVE', 'JoinedMethod': 'CREATED', 'JoinedTimestamp': 1700000000}
                for number, name in {ACCOUNT: 'management', member: 'workloads'}.items()}
    parents = {ACCOUNT: (root, 'ROOT'), unit: (root, 'ROOT'), member: (unit, 'ORGANIZATIONAL_UNIT')}
    units = {unit: {'Id': unit, 'Arn': f'{prefix}:ou/{organization}/{unit}', 'Name': 'Workloads'}}
    policy = {'Id': 'p-fixture1', 'Arn': f'{prefix}:policy/{organization}/service_control_policy/p-fixture1', 'Name': 'deny-leave',
              'Description': 'Keep accounts', 'Type': 'SERVICE_CONTROL_POLICY', 'AwsManaged': False}

    def content():
        actions = ['organizations:LeaveOrganization'] + ['account:CloseAccount'] * case['changed']
        return json.dumps({'Version': '2012-10-17', 'Statement': [{'Effect': 'Deny', 'Action': actions, 'Resource': '*'}]})

    def respond(operation, request):
        children = [child for child, (parent, _) in parents.items() if parent == request.get('ParentId')]
        answers = {
            'DescribeOrganization': {'Organization': {'Id': organization, 'Arn': f'{prefix}:organization/{organization}', 'FeatureSet': 'ALL',
                                                      'MasterAccountId': ACCOUNT, 'MasterAccountArn': accounts[ACCOUNT]['Arn'],
                                                      'MasterAccountEmail': accounts[ACCOUNT]['Email'], 'AvailablePolicyTypes': policies}},
            'ListRoots': {'Roots': [{'Id': root, 'Arn': f'{prefix}:root/{organization}/{root}', 'Name': 'Root', 'PolicyTypes': policies}]},
            'ListAccounts': {'Accounts': list(accounts.values())}, 'ListAWSServiceAccessForOrganization': {'EnabledServicePrincipals': []},
            'ListAccountsForParent': {'Accounts': [accounts[child] for child in children if child in accounts]},
            'ListOrganizationalUnitsForParent': {'OrganizationalUnits': [units[child] for child in children if child in units]},
            'ListPolicies': {'Policies': [policy]}, 'DescribePolicy': {'Policy': {'PolicySummary': policy, 'Content': content()}},
            'ListTargetsForPolicy': {'Targets': [{'TargetId': unit, 'Arn': units[unit]['Arn'], 'Name': 'Workloads', 'Type': 'ORGANIZATIONAL_UNIT'}]},
            'ListTagsForResource': {'Tags': [{'Key': 'Environment', 'Value': 'fixture'}]},
        }
        if operation == 'DescribeAccount' and request.get('AccountId') in accounts:
            return {'Account': accounts[request['AccountId']]}
        if operation == 'DescribeOrganizationalUnit' and request.get('OrganizationalUnitId') in units:
            return {'OrganizationalUnit': units[request['OrganizationalUnitId']]}
        if operation == 'ListParents' and request.get('ChildId') in parents:
            parent, kind = parents[request['ChildId']]
            return {'Parents': [{'Id': parent, 'Type': kind}]}
        return answers.get(operation)

    case = json_case('aws', 'organizations', 'AWSOrganizationsV20161128', respond, expected={}, discovery=[], reads=[], resource='organization', region='us-east-1')
    case.update(versions=['v0.20.0', *RELEASES], programs=SPLIT, apply=True)
    return later(case, lambda *request: None)


def aws_glue():
    """0.21.0 and 0.22.0 wrote the partition indexes of a table twice. Later, a database has another description."""
    case = functional.fixture('aws_glue')
    inner = case['route']

    def answer(method, host, path, query, headers, body):
        if headers.get('X-Amz-Target', '').partition('.')[2] not in ('GetDatabase', 'GetDatabases'):
            return None
        if (response := inner(method, host, path, query, headers, body)) is None:
            return None
        status, data, *rest = response
        return status, json.loads(json.dumps(data).replace('Sales ${year}', 'All sales')), *rest

    case['programs'] = SPLIT
    return later(case, answer)


def kubernetes_manifests():
    """A custom resource changes and another one is deleted. State has no ID for either."""
    group = 'example.test'
    root = f'/apis/{group}/v1'

    def widget(name, size):
        return {'apiVersion': group + '/v1', 'kind': 'Widget', 'spec': {'size': size, 'enabled': False, 'zones': ['zone-a', 'zone-b']},
                'metadata': {'namespace': 'sample', 'name': name, 'resourceVersion': '153', 'uid': name + '-1', 'labels': {'team': 'platform'}}}

    text = {'type': 'string'}
    schema = {'type': 'object', 'properties': {'spec': {'type': 'object', 'properties': {
        'size': {'type': 'integer'}, 'enabled': {'type': 'boolean'}, 'zones': {'type': 'array', 'items': text}}}}}
    definition = {'apiVersion': 'apiextensions.k8s.io/v1', 'kind': 'CustomResourceDefinition', 'metadata': {'name': 'widgets.' + group},
                  'spec': {'group': group, 'names': {'kind': 'Widget', 'plural': 'widgets'}, 'scope': 'Namespaced',
                           'versions': [{'name': 'v1', 'served': True, 'storage': True, 'schema': {'openAPIV3Schema': schema}}]}}
    labels = {'type': 'object', 'additionalProperties': text}
    meta = {'type': 'object', 'properties': {**dict.fromkeys(('name', 'namespace', 'uid', 'resourceVersion'), text), 'labels': labels, 'annotations': labels,
                                             'finalizers': {'type': 'array', 'items': text}}}
    versions = {name: {'groupVersion': name + '/v1', 'version': 'v1'} for name in ('apiextensions.k8s.io', group)}
    fixed = {
        '/apis': {'kind': 'APIGroupList', 'apiVersion': 'v1', 'groups': [
            {'name': name, 'versions': [version], 'preferredVersion': version} for name, version in versions.items()]},
        root: {'kind': 'APIResourceList', 'apiVersion': 'v1', 'groupVersion': group + '/v1', 'resources': [
            {'name': 'widgets', 'kind': 'Widget', 'namespaced': True, 'verbs': ['create', 'delete', 'get', 'list', 'patch', 'update', 'watch']}]},
        '/apis/apiextensions.k8s.io/v1': {'kind': 'APIResourceList', 'apiVersion': 'v1', 'groupVersion': 'apiextensions.k8s.io/v1', 'resources': [
            {'kind': 'CustomResourceDefinition', 'name': 'customresourcedefinitions', 'namespaced': False, 'verbs': ['get', 'list']}]},
        '/apis/apiextensions.k8s.io/v1/customresourcedefinitions': {
            'apiVersion': 'apiextensions.k8s.io/v1', 'kind': 'CustomResourceDefinitionList', 'metadata': {}, 'items': [definition]},
        '/openapi/v2': {'swagger': '2.0', 'info': {'title': 'fixture', 'version': '1'}, 'paths': {},
                        'definitions': {'io.k8s.apimachinery.pkg.apis.meta.v1.ObjectMeta': meta}},
    }

    def paths():
        rows = [widget('demo', 5)] if case['changed'] else [widget('demo', 3), widget('gone', 1)]
        objects = {f"{root}/namespaces/sample/widgets/{row['metadata']['name']}": row for row in rows}
        return {**fixed, f'{root}/namespaces/sample/widgets/gone': None, **objects,
                root + '/widgets': {'kind': 'WidgetList', 'apiVersion': group + '/v1', 'metadata': {}, 'items': rows}}

    case = kubernetes(f'{group}/v1/widgets', [], paths)
    return later(case, lambda *request: None)


def kubernetes(service, core, paths):
    """A cluster that answers only the given paths. None is an object that is gone."""
    host, token = 'kubernetes.fixture.test', 'synthetic-kubernetes-token'
    shared = {
        '/version': {'major': '1', 'minor': '36', 'gitVersion': 'v1.36.0'},
        '/api': {'kind': 'APIVersions', 'apiVersion': 'v1', 'versions': ['v1']},
        '/apis': {'kind': 'APIGroupList', 'apiVersion': 'v1', 'groups': []},
        '/api/v1': {'kind': 'APIResourceList', 'apiVersion': 'v1', 'groupVersion': 'v1', 'resources': core},
        '/api/v1/namespaces/kube-system': {'kind': 'Namespace', 'apiVersion': 'v1', 'metadata': {'name': 'kube-system', 'uid': 'fixture-uid'}},
    }

    def route(method, server, path, query, headers, body):
        known = {**shared, **paths()}
        if method != 'GET' or headers.get('Authorization') != 'Bearer ' + token or path not in known:
            return None
        if known[path] is None:
            return 404, {'kind': 'Status', 'apiVersion': 'v1', 'status': 'Failure', 'reason': 'NotFound', 'code': 404}
        return 200, known[path]

    config = {'apiVersion': 'v1', 'kind': 'Config', 'current-context': 'local',
              'clusters': [{'name': 'local', 'cluster': {'server': f'https://{host}', 'certificate-authority': str(BIN / 'cert.pem')}}],
              'users': [{'name': 'reader', 'user': {'token': token}}],
              'contexts': [{'name': 'local', 'context': {'cluster': 'local', 'user': 'reader'}}]}
    return {'args': ['kubernetes', '--resources=' + service], 'hosts': [host], 'route': route, 'discovery': [], 'sensitive': [token],
            'files': {'kubeconfig': json.dumps(config)}, 'env': {'KUBECONFIG': '{work}/kubeconfig', 'KUBE_CONFIG_PATH': '{work}/kubeconfig'}}


def kubernetes_secrets():
    """0.21.0 wrote Secrets with their data. Newer releases leave them out, which this user expects."""
    secrets = {name: {'apiVersion': 'v1', 'kind': 'Secret', 'type': 'Opaque',
                      'metadata': {'namespace': 'sample', 'name': name, 'resourceVersion': '131', 'uid': name + '-1'}, **data}
               for name, data in {'empty': {}, 'app': {'data': {'password': 'c3ludGhldGlj'}}}.items()}
    root = '/api/v1/namespaces/sample/secrets/'
    kinds = [{'kind': 'Secret', 'name': 'secrets', 'namespaced': True, 'verbs': ['get', 'list']}]
    paths = {
        '/api/v1/secrets': {'kind': 'SecretList', 'apiVersion': 'v1', 'metadata': {}, 'items': list(secrets.values())},
        **{root + name: secret for name, secret in secrets.items()},
    }

    return {**kubernetes('secrets', kinds, lambda: paths), 'accept': ['credential']}


# These plans take the longest. Each program makes half of them.
SPLIT = {'same': ['terraform'], 'later': ['tofu']}
CASES = {
    'aws_network': aws_network,
    'aws_organizations': aws_organizations,
    'aws_glue': aws_glue,
    'aws_databases': aws_databases,
    'aws_sqs': aws_sqs,
    'aws_instances': lambda: {**functional.fixture('aws_ec2_instance'), 'apply': True},
    'aws_rds': lambda: functional.fixture('aws_rds_instances'),
    'aws_dms': lambda: functional.fixture('aws_dms'),
    'aws_emr': lambda: functional.fixture('aws_emr'),
    'aws_redshift': lambda: {**functional.fixture('aws_redshift'), 'apply': True},
    'cloudflare': cloudflare,
    'cloudflare_firewall': cloudflare_firewall,
    'heroku_app': lambda: functional.fixture('heroku_app'),
    'kubernetes_manifests': kubernetes_manifests,
    'kubernetes_secrets': kubernetes_secrets,
    'newrelic_monitors': lambda: {**functional.fixture('newrelic_synthetics'), 'accept': ['credential', 'unsupported']},
    'opal': opal,
    'vultr': lambda: functional.fixture('vultr'),
}


# What a maintainer looks for before a release. Each case belongs to one of them.
SCENARIOS = {
    'AWS Organizations': ['aws_organizations'],
    'DocumentDB, Neptune and RDS': ['aws_databases', 'aws_rds'],
    'AWS Glue': ['aws_glue'],
    'Other AWS services': ['aws_network', 'aws_sqs', 'aws_instances', 'aws_dms', 'aws_emr', 'aws_redshift'],
    'Heroku config vars': ['heroku_app'],
    'Cloudflare API retirement': ['cloudflare', 'cloudflare_firewall'],
    'Kubernetes manifests': ['kubernetes_manifests', 'kubernetes_secrets'],
    'New Relic scripted monitors': ['newrelic_monitors'],
    'Shared names': ['opal'],
    'No change': ['vultr'],
}


# One case for each kind of finding. The others need several minutes more.
QUICK = ['aws_network', 'aws_databases', 'cloudflare', 'heroku_app', 'kubernetes_secrets', 'opal', 'vultr']


def argument(row):
    return [row[name] for name in ('path', 'argument') if name in row][:1]


def summary(report):
    """One line for each finding and gap, without counting what plans repeat."""
    rows = []
    for section in ('planned', 'inferred'):
        for finding in (report[section] or {'findings': []})['findings']:
            words = [section, finding['code'], finding['effect'], finding.get('type', '-'), *([finding['new_type']] if 'new_type' in finding else []),
                     *argument(finding), *(finding[name] for name in ('rule', 'possible_reason') if name in finding)]
            rows.append(' '.join(map(str, words)) + f" x{finding['resources']}")
    rows += [' '.join(['unsupported', row['code'], row.get('type', '-'), *argument(row)]) + f" x{row['resources']}" for row in report['unsupported']]
    rows += [f"gap {gap['side']} {gap['code']} x{gap['count']}" for gap in report['incomplete_evidence']]
    return rows


def compare(key, version, case, root, server):
    env = functional.prepare(key.split('_')[0], case, root)

    def run(directory, *args):
        proc = subprocess.run(args, cwd=directory, env=env, stdout=subprocess.PIPE, stderr=subprocess.PIPE, timeout=180)
        if proc.returncode:
            print((proc.stdout + proc.stderr).decode(errors='replace')[-3000:], flush=True)
            raise RuntimeError(f'{Path(args[0]).name} {args[1]} exited {proc.returncode}')
        return proc.stdout

    def review(old, new, plans=()):
        flags = [flag for plan in plans for flag in ('--plan', str(plan))]
        report = run(root, 'terraformer', 'upgrade-review', '--old', old, '--new', new, '--outcome', f'{new}.json', *flags).decode()
        for private in case['sensitive'] + ['fixture', 'tfer--', str(root)]:
            if private in report:
                raise RuntimeError(f'the report has {private!r}')
        return summary(json.loads(report))

    def plans(cli, old, new):
        """docs/upgrade-review.md, "Make the right plan". Without old, the plan is wrong: it uses the new state."""
        folders = sorted(p.parent.relative_to(root / new) for p in (root / new).rglob('terraform.tfstate'))
        for index, folder in enumerate(folders):
            copy = root / 'plan'
            shutil.copytree(root / new, copy)
            if old:
                (copy / folder / 'terraform.tfstate').unlink()
                if (root / old / folder / 'terraform.tfstate').exists():
                    shutil.copy(root / old / folder / 'terraform.tfstate', copy / folder)
            run(copy / folder, cli, 'init', '-input=false', '-no-color')
            run(copy / folder, cli, 'plan', '-input=false', '-no-color', '-out=plan.bin')
            file = root / f'plan-{index}.json'
            file.write_bytes(run(copy / folder, cli, 'show', '-json', 'plan.bin'))
            shutil.rmtree(copy)
            yield file

    def both(name, old, new):
        got[name] = review(old, new)
        for cli in case.get('programs', {}).get(name, ('terraform', 'tofu')):
            rows = review(old, new, plans(cli, old, new))
            if missing := set(got[name]).difference(rows):
                raise RuntimeError(f'{name}: {cli} plans remove {sorted(missing)}')
            # Only what the plans add. It is the same for both programs.
            rows = [row for row in rows if row not in got[name]]
            if got.setdefault(f'{name}, plans', rows) != rows:
                raise RuntimeError(f"{name}: {cli} plans differ: {rows} and {got[f'{name}, plans']}")

    def apply_updates(new):
        """The report calls these updates state-only. Prove that nothing but reads reaches the service."""
        for file in sorted((root / 'old').rglob('terraform.tfstate')):
            folder, copy = file.parent.relative_to(root / 'old'), root / 'apply'
            shutil.copytree(root / new, copy)
            shutil.copy(file, copy / folder)
            run(copy / folder, 'terraform', 'init', '-input=false', '-no-color')
            run(copy / folder, 'terraform', 'plan', '-input=false', '-no-color', '-out=plan.bin')
            for change in json.loads(run(copy / folder, 'terraform', 'show', '-json', 'plan.bin'))['resource_changes']:
                if change['change']['actions'] == ['update']:
                    server.requests.clear()
                    run(copy / folder, 'terraform', 'apply', '-auto-approve', '-input=false', '-no-color', f"-target={change['address']}")
                    written = [name for name in server.requests if not name.rpartition('.')[2].startswith(('Describe', 'List', 'Get'))]
                    if written or not server.requests:
                        raise RuntimeError(f"an update of {change['type']} sent {written or 'nothing'}")
                    print('APPLIED', change['type'], flush=True)
            shutil.rmtree(copy)

    got = {}
    run(root, str(BIN / version / f"terraformer-{key.split('_')[0]}-linux-amd64"), 'import', *case['args'], '--path-output=old')
    case.get('between', lambda: None)()
    for world in ('same', *(['later'] if case.get('later') else [])):
        case['changed'] = world == 'later'
        run(root, 'terraformer', 'import', *case['args'], f'--path-output={world}', f'--report={world}.json', '--report-format=outcome',
            *(['--strict', '--strict-accept=' + ','.join(case['accept'])] if 'accept' in case else []))
        both(world, 'old', world)
    if case.get('apply') and version == 'v0.21.0':  # newer state has a value for each setting
        case['changed'] = False
        apply_updates('same')
    if 'advice' in case and version == 'v0.21.0':  # newer releases use the same names
        case['changed'] = False
        for source, copy in (('old', 'old-advice'), ('same', 'advice')):
            shutil.copytree(root / source, root / copy)
        shutil.copy(root / 'same.json', root / 'advice.json')
        case['advice'](root / 'old-advice', root / 'advice')
        both('advice', 'old-advice', 'advice')
        got['plans of the new state'] = [row for row in review('old-advice', 'advice', plans('terraform', None, 'advice')) if row.startswith('gap')]
    return got


def pairs(cases):
    return [(key, version) for key in cases for version in CASES[key]().get('versions', RELEASES)]


def binary(key, version):
    return f"{version}/terraformer-{key.split('_')[0]}-linux-amd64"


def pins(version, manifest, cases):
    """The lines of upgrade.sha256 for a release, from its checksum file."""
    known = {name.lstrip('*'): checksum for checksum, name in (line.split() for line in manifest.splitlines() if line.strip())}
    files = sorted({binary(key, version) for key in cases if 'versions' not in CASES[key]() or RELEASES[-1] in CASES[key]()['versions']})
    if missing := [file for file in files if file.split('/')[1] not in known]:
        raise SystemExit(f"the release has no checksum for {', '.join(missing)}")
    return [f"{known[file.split('/')[1]]}  {file}" for file in files]


def short_report(text, wanted):
    """One page for a maintainer. A case that did not run is not a pass."""
    results = {}
    for line in text.splitlines():
        if line.startswith('REPORT '):
            row = json.loads(line.removeprefix('REPORT '))
            results[row['case'], row['version']] = row
    lines, worst, missing, changed = [], [], [], []
    scenario_of = {key: name for name, keys in SCENARIOS.items() for key in keys}
    for key, version in sorted(wanted, key=lambda pair: (list(scenario_of).index(pair[0]), pair[1])):
        row = results.get((key, version))
        if row is None:
            missing.append(f'{key} from {version}')
            lines.append(f'| {scenario_of[key]} | {key} | {version} | did not finish | | | |')
            continue
        if not row['expected']:
            changed.append(f'{key} from {version}')
        for world, static in row['reports'].items():
            planned = row['reports'].get(f'{world}, plans')  # only what the plans add
            if planned is None:
                continue
            count, effects = Counter(entry.split()[0] for entry in static + planned), Counter()
            for entry in planned:
                kind, _, effect, *_, number = entry.split()
                if kind == 'planned':
                    effects[effect] += int(number.removeprefix('x'))
                    if effect in ('destroy', 'replace'):
                        worst.append(f'{key} from {version}, {world}: ' + entry.removeprefix('planned '))
            actions = ', '.join(f'{effect} {effects[effect]}' for effect in ('destroy', 'replace', 'update', 'create', 'none') if effects[effect])
            lines.append(f"| {scenario_of[key]} | {key}, {world} | {version} | {actions or 'nothing'} | {count['inferred']} | {count['gap']} | {count['unsupported']} |")
    passed = bool(lines) and not missing and not changed
    out = ['# Upgrade report', '', '**Every case ran and gave the recorded report.**' if passed else '**Do not release before you understand this.**', '',
           'The old output comes from released binaries and the new output from this commit. Both import the same synthetic services.', '']
    waiting = [version for version in VERSIONS if version not in PINNED]
    for title, rows in (('Releases that this suite does not use yet', waiting), ('Cases without a result', missing), ('Cases with another report than recorded', changed),
                        ('Plans that delete or replace an object', worst)):
        if rows:
            out += [f'## {title}', '', *(f'* {row}' for row in rows), '']
    out += ['## All cases', '', '| Scenario | Case | From | Planned actions | Risks from files | Missing evidence | Not comparable |', '|---|---|---|---|---|---|---|', *lines, '',
            '`later` means that objects changed or disappeared before the new import. A risk is a guess from files.']
    return '\n'.join(out), passed


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument('cases', nargs='+')
    parser.add_argument('--pin', metavar='VERSION', help='print the lines for upgrade.sha256 from the checksums of a release on stdin')
    parser.add_argument('--hosts', action='store_true')
    parser.add_argument('--select', action='store_true')
    parser.add_argument('--binaries', action='store_true', help='list the released files that the cases need')
    parser.add_argument('--report', type=Path, metavar='LOG', help='print the short report of a run')
    args = parser.parse_args()
    selected = list({'all': CASES, 'quick': QUICK}.get(args.cases[0], args.cases))
    # A quick run uses the oldest version of each case, which differs most.
    wanted = [pair for key in selected for pair in (pairs([key])[:1] if args.cases == ['quick'] else pairs([key]))]
    if args.pin:
        print(*pins(args.pin, sys.stdin.read(), selected), sep='\n')
        return
    if args.select:
        print(*selected, sep='\n')
        return
    if args.binaries:
        print(*sorted({binary(*pair) for pair in wanted}), sep='\n')
        return
    if args.report:
        text, passed = short_report(args.report.read_text(), wanted)
        print(text)
        if not passed:
            raise SystemExit('the upgrade suite is not complete or has other findings')
        return
    if args.hosts:
        print(*sorted({host for key in args.cases for host in CASES[key]()['hosts']}), sep='\n')
        return
    if set(os.listdir('/sys/class/net')) != {'lo'}:
        raise SystemExit('Run in a network-isolated container; refusing external interfaces')
    failed, expected = [], json.loads(EXPECTED.read_text())
    # functional.sh downloads only some versions for a quick run.
    for key, version in [pair for pair in pairs(args.cases) if (BIN / binary(*pair)).exists()]:
        started, case = time.monotonic(), CASES[key]()
        with tempfile.TemporaryDirectory() as work, functional.serve(case) as server:
            try:
                got = compare(key, version, case, Path(work), server)
                recorded = expected.get(version, {}).get(key)
                print('REPORT', json.dumps({'case': key, 'version': version, 'expected': got == recorded, 'reports': got}), flush=True)
                if got != recorded:
                    print('GOT', json.dumps({version: {key: got}}, indent=1), flush=True)
                    raise RuntimeError('the reports are not as in upgrade_expected.json')
                print('PASS', key, version, flush=True)
            except (RuntimeError, KeyError, OSError, subprocess.TimeoutExpired) as exc:
                print('FAIL', key, version, exc, 'unhandled:', sorted(set(server.unhandled)), flush=True)
                failed.append(f'{key} {version}')
        print('SECONDS', key, version, f'{time.monotonic() - started:.1f}', flush=True)
    if failed:
        raise SystemExit('Failed: ' + ', '.join(failed))


if __name__ == '__main__':
    main()
