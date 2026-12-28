# SPDX-License-Identifier: Apache-2.0
"""Compare the output of older releases with this source, for the same live objects.

Each case imports once with each released version and once with the new build. It
reviews both outputs from files, then with plans made as docs/upgrade-review.md
says. Cases with `later` do it again after an object was deleted and another
one changed. upgrade_expected.json has all findings and gaps.
"""
import argparse
import json
import os
from pathlib import Path
import shutil
import subprocess
import tempfile
import time

from aws_api import ACCOUNT, REGION, query_case
from aws_xml import items, xml
import functional

BIN = functional.BIN
EXPECTED = Path(__file__).with_name('upgrade_expected.json')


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


def kubernetes_secrets():
    """0.21.0 wrote Secrets with their data. Newer releases leave them out, which this user expects."""
    host, token = 'kubernetes.fixture.test', 'synthetic-kubernetes-token'
    secrets = {name: {'apiVersion': 'v1', 'kind': 'Secret', 'type': 'Opaque',
                      'metadata': {'namespace': 'sample', 'name': name, 'resourceVersion': '131', 'uid': name + '-1'}, **data}
               for name, data in {'empty': {}, 'app': {'data': {'password': 'c3ludGhldGlj'}}}.items()}
    root = '/api/v1/namespaces/sample/secrets/'
    paths = {
        '/version': {'major': '1', 'minor': '36', 'gitVersion': 'v1.36.0'},
        '/api': {'kind': 'APIVersions', 'apiVersion': 'v1', 'versions': ['v1']},
        '/apis': {'kind': 'APIGroupList', 'apiVersion': 'v1', 'groups': []},
        '/api/v1': {'kind': 'APIResourceList', 'apiVersion': 'v1', 'groupVersion': 'v1',
                    'resources': [{'kind': 'Secret', 'name': 'secrets', 'namespaced': True, 'verbs': ['get', 'list']}]},
        '/api/v1/namespaces/kube-system': {'kind': 'Namespace', 'apiVersion': 'v1', 'metadata': {'name': 'kube-system', 'uid': 'fixture-uid'}},
        '/api/v1/secrets': {'kind': 'SecretList', 'apiVersion': 'v1', 'metadata': {}, 'items': list(secrets.values())},
        **{root + name: secret for name, secret in secrets.items()},
    }

    def route(method, server, path, query, headers, body):
        if method != 'GET' or headers.get('Authorization') != 'Bearer ' + token or path not in paths:
            return None
        return 200, paths[path]

    config = {'apiVersion': 'v1', 'kind': 'Config', 'current-context': 'local',
              'clusters': [{'name': 'local', 'cluster': {'server': f'https://{host}', 'certificate-authority': str(BIN / 'cert.pem')}}],
              'users': [{'name': 'reader', 'user': {'token': token}}],
              'contexts': [{'name': 'local', 'context': {'cluster': 'local', 'user': 'reader'}}]}
    return {'args': ['kubernetes', '--resources=secrets'], 'hosts': [host], 'route': route, 'discovery': [], 'sensitive': [token],
            'accept': ['credential'], 'files': {'kubeconfig': json.dumps(config)}, 'env': {'KUBECONFIG': '{work}/kubeconfig', 'KUBE_CONFIG_PATH': '{work}/kubeconfig'}}


# These plans take the longest. Each program makes half of them.
SPLIT = {'same': ['terraform'], 'later': ['tofu']}
CASES = {
    'aws_network': aws_network,
    'aws_databases': aws_databases,
    'aws_sqs': aws_sqs,
    'aws_instances': lambda: {**functional.fixture('aws_ec2_instance'), 'apply': True},
    'aws_rds': lambda: functional.fixture('aws_rds_instances'),
    'aws_dms': lambda: functional.fixture('aws_dms'),
    'aws_emr': lambda: functional.fixture('aws_emr'),
    'aws_redshift': lambda: {**functional.fixture('aws_redshift'), 'apply': True},
    'cloudflare': cloudflare,
    'heroku_app': lambda: functional.fixture('heroku_app'),
    'kubernetes_secrets': kubernetes_secrets,
    'opal': opal,
    'vultr': lambda: functional.fixture('vultr'),
}


# One case for each kind of finding. The others need several minutes more.
QUICK = ['aws_network', 'aws_databases', 'cloudflare', 'heroku_app', 'kubernetes_secrets', 'opal', 'vultr']


def summary(report):
    """One line for each finding and gap, without counting what plans repeat."""
    rows = []
    for section in ('planned', 'inferred'):
        for finding in (report[section] or {'findings': []})['findings']:
            words = [section, finding['code'], finding['effect'], finding.get('type', '-'),
                     *(finding[name] for name in ('new_type', 'argument', 'rule', 'possible_reason') if name in finding)]
            rows.append(' '.join(map(str, words)) + f" x{finding['resources']}")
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
                    written = [name for name in server.requests if not name.startswith(('Describe', 'List', 'Get'))]
                    if written or not server.requests:
                        raise RuntimeError(f"an update of {change['type']} sent {written or 'nothing'}")
                    print('APPLIED', change['type'], flush=True)
            shutil.rmtree(copy)

    got = {}
    run(root, str(BIN / version / f"terraformer-{key.split('_')[0]}-linux-amd64"), 'import', *case['args'], '--path-output=old')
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


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument('cases', nargs='+')
    parser.add_argument('--hosts', action='store_true')
    parser.add_argument('--select', action='store_true')
    args = parser.parse_args()
    if args.select:
        print(*{'all': CASES, 'quick': QUICK}.get(args.cases[0], args.cases), sep='\n')
        return
    if args.hosts:
        print(*sorted({host for key in args.cases for host in CASES[key]()['hosts']}), sep='\n')
        return
    if set(os.listdir('/sys/class/net')) != {'lo'}:
        raise SystemExit('Run in a network-isolated container; refusing external interfaces')
    failed, expected = [], json.loads(EXPECTED.read_text())
    for key, version in [(key, folder.name) for key in args.cases for folder in sorted(BIN.glob('v0.*'))]:
        started, case = time.monotonic(), CASES[key]()
        with tempfile.TemporaryDirectory() as work, functional.serve(case) as server:
            try:
                got = compare(key, version, case, Path(work), server)
                if got != expected[version].get(key):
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
