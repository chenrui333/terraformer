# SPDX-License-Identifier: Apache-2.0
"""Write synthetic captures and derive what a review of them must show.

The derivations restate docs/migration-review.md and docs/relationships.md.
They read only the scenario file, never a report.
"""
import json
from pathlib import Path
from urllib.parse import quote_plus


REGION = 'us-east-1'
ACCOUNTS = {'source': '111111111111', 'destination': '222222222222'}
SIDES = tuple(ACCOUNTS)
PERMISSIONS = {
    'aws_backup_plan': 'backup:ListBackupPlans',
    'aws_backup_vault': 'backup:ListBackupVaults',
    'aws_cloudwatch_event_bus': 'events:ListEventBuses',
    'aws_cloudwatch_event_rule': 'events:ListEventBuses',
    'aws_db_cluster_snapshot': 'rds:DescribeDBClusterSnapshots',
    'aws_db_instance': 'rds:DescribeDBInstances',
    'aws_db_proxy_target': 'rds:DescribeDBProxies',
    'aws_db_snapshot': 'rds:DescribeDBSnapshots',
    'aws_dynamodb_table': 'dynamodb:ListTables',
    'aws_ec2_transit_gateway': 'ec2:DescribeTransitGateways',
    'aws_ec2_transit_gateway_route_table': 'ec2:DescribeTransitGatewayRouteTables',
    'aws_ec2_transit_gateway_vpc_attachment': 'ec2:DescribeTransitGatewayAttachments',
    'aws_eks_addon': 'eks:ListAddons',
    'aws_eks_cluster': 'eks:ListClusters',
    'aws_eks_node_group': 'eks:ListNodegroups',
    'aws_iam_policy': 'iam:ListPolicies',
    'aws_iam_role': 'iam:ListRoles',
    'aws_iam_role_policy_attachment': 'iam:ListPolicies',
    'aws_kms_key': 'kms:ListKeys',
    'aws_lambda_function': 'config:SelectResourceConfig',
    'aws_lb_target_group': 'elasticloadbalancing:DescribeTargetGroups',
    'aws_lb_target_group_attachment': 'elasticloadbalancing:DescribeTargetGroups',
    'aws_ram_resource_share': 'ram:GetResourceShares',
    'aws_rds_cluster': 'rds:DescribeDBClusters',
    'aws_rds_cluster_instance': 'rds:DescribeDBInstances',
    'aws_rds_cluster_parameter_group': 'rds:DescribeDBClusterParameterGroups',
    'aws_route53_record': 'route53:ListResourceRecordSets',
    'aws_route53_zone': 'route53:ListHostedZones',
    'aws_s3_bucket': 's3:ListAllMyBuckets',
    'aws_s3_bucket_ownership_controls': 's3:ListAllMyBuckets',
    'aws_s3_bucket_replication_configuration': 's3:ListAllMyBuckets',
    'aws_s3_bucket_versioning': 's3:ListAllMyBuckets',
    'aws_security_group': 'ec2:DescribeSecurityGroups',
    'aws_sns_topic': 'sns:ListTopics',
    'aws_sqs_queue': 'sqs:ListQueues',
    'aws_subnet': 'ec2:DescribeSubnets',
    'aws_vpc': 'ec2:DescribeVpcs',
}
GLOBAL = {'aws_iam_policy', 'aws_iam_role', 'aws_iam_role_policy_attachment', 'aws_route53_record', 'aws_route53_zone'}


def other(side):
    return SIDES[1 - SIDES.index(side)]


def write(path, value):
    path.write_text(json.dumps(value, indent=1) + '\n')
    path.chmod(0o600)


class Capture:
    """One observation of both sides. Inputs persist until a later one replaces them."""

    def __init__(self, scenario, number, step, previous):
        self.scenario, self.step, self.name = scenario, step, step['name']
        self.objects = scenario['objects']
        self.region = scenario.get('region', REGION)
        # Both sides can be the same account, for example to merge workspaces.
        self.accounts = scenario.get('accounts', ACCOUNTS)
        self.sides = {}
        for side in SIDES:
            self.sides[side] = {**(previous.sides[side] if previous else {}), 'day': number,
                                **step.get(side, {})}
            # Once collected, a global inventory stays listed even if it is empty.
            view = self.sides[side]
            view['global'] = view.get('global', set()) | {self.objects[n]['type'] for n in view['observed']
                                                           if 'scan' not in self.objects[n]} & GLOBAL
            view['scans'] = {scope: set(kinds) for scope, kinds in view.get('scans', {}).items()}
            for name in view['observed']:
                if 'scan' in self.objects[name]:
                    view['scans'].setdefault(self.scope(side, name), set()).add(self.objects[name]['type'])
        types = {o['type'] for o in self.objects.values() if 'scan' not in o}
        # Global rows support a regional review as context, never as items.
        self.types = sorted(t for t in types if (t in GLOBAL) == (self.region == 'global'))
        self.blocked = {name: set(reasons.split()) for name, reasons in step.get('blocked', {}).items()}

    def id(self, side, name):
        return self.objects[name][side]

    def scope(self, side, name):
        """The account and region of an object. Another scan than the main one is a context."""
        o = self.objects[name]
        scan = o.get('scan', {})
        return (scan.get('account', o.get('owner', self.accounts[side])),
                'global' if o['type'] in GLOBAL else scan.get('region', REGION))

    def key(self, side, name):
        o = self.objects[name]
        return '/'.join(quote_plus(p) for p in ('aws', *self.scope(side, name), o['type'], o[side]))

    def rows(self, side):
        """Primary rows only: the objects a review can classify or decide on."""
        return [n for n in self.sides[side]['observed']
                if self.objects[n]['type'] in self.types and 'scan' not in self.objects[n]]

    def status(self, side, kind):
        return self.sides[side].get('status', {}).get(kind, 'complete')

    def links(self, side, name):
        """Yield relation, target side, target name, inferred and reciprocal."""
        view = self.sides[side]
        relations = view.get('links', {}).get(name, self.objects[name].get('links', []))
        for text in relations:
            relation, target = text.split(':')
            reciprocal, inferred = target.startswith('<'), target.startswith('~')
            target = target.lstrip('<~')
            at = side
            if target.startswith('@'):
                at, target = target[1:].split('.')
            yield relation, at, target, inferred, reciprocal

    def inventory(self, side, kinds, region, account=None):
        view = self.sides[side]
        # Objects of another scan come only with the context that has their scope.
        scan = account and {'account': account, 'region': region}
        account = account or self.accounts[side]
        collections = []
        for kind in kinds:
            resources = []
            for name in view['observed']:
                o = self.objects[name]
                if o['type'] != kind or (dict(zip(('account', 'region'), self.scope(side, name))) if 'scan' in o else None) != scan:
                    continue
                ownership = o.get('ownership', 'account')
                config = {**o.get('config', {}), **view.get('config', {}).get(name, {})}
                row = {'id': o[side], 'ownership': ownership,
                       'evidence': ['caller-account' if ownership == 'account' else 'owner-unverified'],
                       # A null in the scenario is a field that an older reader never recorded.
                       'config': {field: value for field, value in config.items() if value is not None}, 'links': []}
                if 'owner' in o:
                    row.update(ownership='external', owner_account=o['owner'], evidence=['foreign-account'])
                for relation, at, target, inferred, _ in self.links(side, name):
                    link = {'relation': relation, 'type': self.objects[target]['type'], 'id': self.id(at, target)}
                    if inferred:
                        link['inferred'] = True
                    elif at != side or link['type'] in GLOBAL and self.region != 'global' or self.scope(at, target)[0] != account:
                        link['account'] = self.scope(at, target)[0]
                    if self.scope(at, target)[1] != region:
                        link['region'] = self.scope(at, target)[1]
                    row['links'].append(link)
                if kind == 'aws_iam_role':
                    # Every role trusts somebody. Exact role ARNs are typed links as well.
                    row['dependencies'] = sorted(['ec2.amazonaws.com', *(f'arn:aws:iam::{self.scope(at, target)[0]}:role/{self.id(at, target)}'
                                                                         for relation, at, target, _, _ in self.links(side, name))])
                if name in view.get('references', {}):
                    row['dependencies'] = [view['references'][name]]
                resources.append(row)
            collections.append({'type': kind, 'status': self.status(side, kind),
                                'permission': PERMISSIONS[kind], 'resources': resources})
        day = f'2026-04-{view["day"]:02d}T10:0'
        return {'version': 2, 'provider': 'aws', 'account': account, 'region': region,
                'provenance': {'partition': 'aws', 'endpoint_region': REGION if region == 'global' else region, 'terraformer_version': '0.19.0',
                               'started_at': day + '0:00Z', 'completed_at': day + '5:00Z', 'selected_types': kinds,
                               'read_permissions': {kind: PERMISSIONS[kind] for kind in kinds}},
                'collections': collections}

    def lineage(self, side, workspace, generation):
        if generation == 0:
            return ''
        number = list(self.sides[side]['states']).index(workspace) + 1
        return f'c01dcafe-0000-4000-8{generation}0{number}-{ACCOUNTS[side]}'

    def state(self, side, workspace, claims):
        registry = 'terraform.io' if side == 'source' else 'opentofu.org'
        resources = []
        for claim in claims:
            unresolved, claim = claim.startswith('!'), claim.lstrip('!')
            at, name = claim[1:].split('.') if claim.startswith('@') else (side, claim)
            o = self.objects[name]
            attributes = {'id': o[at]}
            if o['type'] == 'aws_route53_record':
                zone, fqdn, kind = o[at].split('/')
                attributes = {'id': f'{zone}_{fqdn}_{kind}', 'zone_id': zone, 'fqdn': fqdn, 'name': fqdn, 'type': kind}
            elif o['type'] == 'aws_sqs_queue':
                # State records a URL. Its host gives the region and its path the owner and name.
                queue = o[at].split(':')[-1]
                url = f'https://sqs.{REGION}.amazonaws.com/{self.accounts[at]}/{queue}'
                if unresolved:
                    # docs/adoption.md: an interface endpoint does not prove whose queue this
                    # is, even with an ARN, so the claim matches nothing.
                    url = url.replace('sqs.', 'vpce-0123456789abcdef0-demo.sqs.').replace('.amazonaws', '.vpce.amazonaws')
                attributes = {'id': url, 'url': url, 'arn': o[at], 'name': queue}
            elif o['type'] == 'aws_lb_target_group_attachment':
                # Observed IDs add the zone that AWS detected. A claim without a port
                # could mean the group's default, so it matches no registration.
                group, target, port, _ = o[at].split(',')
                attributes = {'id': f'{group},{target}', 'target_group_arn': group, 'target_id': target}
                if not unresolved:
                    attributes.update(id=f'{group},{target},{port}', port=int(port))
            elif o['type'] == 'aws_cloudwatch_event_rule':
                bus, rule = o[at].split('/')
                attributes = {'id': o[at], 'name': rule, 'event_bus_name': bus,
                              'arn': f'arn:aws:events:{REGION}:{self.accounts[at]}:rule/{o[at]}'}
            alias = '.opposite' if at != side else ''
            resources.append({'mode': 'managed', 'type': o['type'], 'name': f'private_address_{name}{alias[1:]}',
                              'provider': f'provider["registry.{registry}/hashicorp/aws"]{alias}',
                              'instances': [{'attributes': attributes}]})
        generation = self.sides[side].get('lineage', {}).get(workspace, 1)
        return {'version': 4, 'serial': self.sides[side]['day'], 'resources': resources,
                'lineage': self.lineage(side, workspace, generation)}

    def workspaces(self, side):
        view = self.sides[side]
        registry = 'terraform.io' if side == 'source' else 'opentofu.org'
        provider = f'provider["registry.{registry}/hashicorp/aws"]'
        rows = []
        for number, (workspace, claims) in enumerate(view['states'].items(), 1):
            providers = [{'provider': provider, 'account': self.accounts[side], 'region': self.region}]
            if any(c.lstrip('!').startswith('@') for c in claims):
                providers.append({'provider': provider + '.opposite', 'account': self.accounts[other(side)], 'region': self.region})
            generation = view.get('reviewed_lineage', view.get('lineage', {})).get(workspace, 1)
            rows.append({'state': number, 'workspace': f'private_{workspace}', 'providers': providers,
                         'lineage': self.lineage(side, workspace, generation)})
        return {'version': 1, 'workspaces': rows}

    def pairs(self):
        """Source and destination object names an operator declared equivalent."""
        moved = self.step.get('remap', {})
        dropped = self.step.get('unmapped', [])
        return [(name, moved.get(name, name)) for name, o in self.objects.items()
                if o['type'] in self.types and 'scan' not in o and all(side in o for side in SIDES) and name not in dropped]

    def mapping(self):
        rules = {**self.scenario.get('expected_differences', {}), **self.step.get('expected_differences', {})}
        scopes = {position: {'account': self.accounts[side], 'region': self.region}
                  for position, side in zip(('left', 'right'), SIDES)}
        return {**scopes, 'pairs': [
            {'logical_id': name, 'type': self.objects[name]['type'],
             'left': self.id('source', name), 'right': self.id('destination', target),
             'expected': [{'field': field, 'left': left, 'right': right}
                          for field, (left, right) in rules.get(name, {}).items()]}
            for name, target in self.pairs()] + [
            {'logical_id': f'principal-{number}', 'type': 'principal', 'left': left, 'right': right}
            for number, (left, right) in enumerate(self.scenario.get('principals', []), 1)]}

    def write(self, folder):
        """Return review arguments relative to the folder that receives the files."""
        folder.mkdir(mode=0o700)
        args = ['--mapping', 'mapping.json']
        write(folder / 'mapping.json', self.mapping())
        for side in SIDES:
            view = self.sides[side]
            prefix = '--destination-' if side == 'destination' else '--'
            write(folder / f'{side}.json', self.inventory(side, self.types, self.region))
            args += [f'--{side}', f'{side}.json']
            for number, (workspace, claims) in enumerate(view['states'].items(), 1):
                path = f'{side}-state-{number}.json'
                write(folder / path, self.state(side, workspace, claims))
                args += [prefix + 'state', path]
                if view.get('bind'):
                    args += [prefix + 'bind', f'{number}:aws:{self.accounts[side]}:{self.region}']
            if not view.get('bind'):
                write(folder / f'{side}-workspaces.json', self.workspaces(side))
                args += [prefix + 'workspaces', f'{side}-workspaces.json']
            contexts = []
            if view['global'] - set(self.types):
                contexts.append(self.inventory(side, sorted(view['global'] - set(self.types)), 'global'))
            if view.get('opposite_context'):
                contexts.append(self.inventory(other(side), self.types, self.region))
            # Once collected, a scan of another account or region stays listed too.
            for (account, region), kinds in sorted(view['scans'].items()):
                contexts.append(self.inventory(side, sorted(kinds), region, account))
            for number, snapshot in enumerate(contexts, 1):
                path = f'{side}-context-{number}.json'
                write(folder / path, snapshot)
                args += [prefix + 'context', path]
        if 'policy' in self.step:
            declarations = []
            for d in self.step['policy']:
                side, name = d['on'].split('.')
                declarations.append({'side': side, 'partition': 'aws', 'key': self.key(side, name),
                                     'classification': d['as'], 'owner': 'private_owner', 'reason': 'private_reason',
                                     'reference': 'private_ticket', 'expires': d.get('expires', '9999-12-31')})
            write(folder / 'policy.json', {'version': 1, 'declarations': declarations})
            args += ['--policy', 'policy.json']
        write(folder / 'assess.json', self.manifest(args))
        return args

    @staticmethod
    def manifest(args):
        """Restate review arguments as an assess manifest for the same folder."""
        manifest = {'version': 1, 'source': {}, 'destination': {}}
        for flag, value in zip(args[::2], args[1::2]):
            name = flag.lstrip('-')
            if name in ('mapping', 'policy'):
                manifest[name] = value
            elif name in SIDES:
                manifest[name]['inventory'] = value
            else:
                side = manifest['destination' if name.startswith('destination-') else 'source']
                key = {'state': 'states', 'bind': 'bindings'}.get(name.removeprefix('destination-'), name.removeprefix('destination-'))
                if key == 'workspaces':
                    side[key] = value
                else:
                    side.setdefault(key, []).append(value)
        return manifest

    def graph(self, side):
        """Return node keys in report order, dependency edges and primary rows by key."""
        observed = {self.key(side, n): (side, n) for n in self.sides[side]['observed']}
        if self.sides[side].get('opposite_context'):
            for name in self.rows(other(side)):
                observed.setdefault(self.key(other(side), name), (other(side), name))
        edges = set()
        for start, (at, name) in observed.items():
            for relation, target_side, target, inferred, reciprocal in self.links(at, name):
                end = self.key(target_side, target)
                # A finished snapshot stays when what it was made from is deleted.
                if relation in ('snapshot-of', 'copy-source') and self.objects[name]['config']['status'] == 'available':
                    continue
                # Members already depend on an observed parent. Keep that edge only.
                if not (reciprocal and end in observed):
                    edges.add((start, end, inferred, start.split('/')[1] != end.split('/')[1]))
            if name in self.sides[at].get('references', {}):
                # An untyped reference is a guess in the observing scope.
                scope = '/'.join(('aws', self.accounts[at], self.region, '', ''))
                edges.add((start, scope + quote_plus(self.sides[at]['references'][name]), True, False))
        keys = sorted({*observed, *(e[0] for e in edges), *(e[1] for e in edges)})
        return keys, edges, {self.key(side, n): n for n in self.rows(side)}

    def owners(self, side, name):
        """Return state numbers on this side, then claims made by the opposite side."""
        if 'owner' in self.objects[name]:
            return [], []
        own, opposite = self.sides[side]['states'], self.sides[other(side)]['states']
        return ([i for i, claims in enumerate(own.values(), 1) if name in claims],
                [i for i, claims in enumerate(opposite.values(), 1) if f'@{side}.{name}' in claims])

    def incomplete(self, side):
        return any(self.status(side, kind) != 'complete' for kind in self.types)

    def secrets(self):
        """Every identifier, address and label that a default report must omit."""
        words = {'private_', 'c01dcafe', 'demo-', '"key":', '"observation":', '"lineages":', '"fingerprint":',
                 *self.accounts.values(), *(o['scan']['account'] for o in self.objects.values() if 'account' in o.get('scan', {}))}
        words.update(o[side] for o in self.objects.values() for side in SIDES if side in o)
        return words


def load(path):
    """Replay a scenario file into captures with explicit expectations."""
    scenario = json.loads(Path(path).read_text())
    captures, previous = [], None
    for number, step in enumerate(scenario['captures'], 1):
        capture = Capture(scenario, number, step, previous)
        captures.append(capture)
        if 'error' not in step:
            previous = capture
    return captures
