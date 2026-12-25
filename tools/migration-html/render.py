"""Build one private, offline migration review from a completed JSON report."""

import argparse
import json
import os
from pathlib import Path


# Only recognized vocabulary may leave this process, even in hidden page data.
TYPES = set('''
aws_acm_certificate aws_autoscaling_group aws_autoscaling_schedule aws_db_instance
aws_db_parameter_group aws_db_proxy aws_db_proxy_target aws_db_subnet_group
aws_dms_replication_config aws_dms_replication_instance aws_dms_replication_subnet_group
aws_dynamodb_table aws_ec2_managed_prefix_list aws_ec2_transit_gateway
aws_ec2_transit_gateway_peering_attachment aws_ec2_transit_gateway_route
aws_ec2_transit_gateway_route_table aws_ec2_transit_gateway_route_table_association
aws_ec2_transit_gateway_route_table_propagation aws_ec2_transit_gateway_vpc_attachment
aws_ecr_lifecycle_policy aws_ecr_repository aws_ecs_cluster aws_ecs_service
aws_ecs_task_definition aws_egress_only_internet_gateway aws_eip aws_eks_access_entry
aws_eks_access_policy_association aws_eks_addon aws_eks_cluster aws_instance
aws_eks_identity_provider_config aws_eks_node_group aws_eks_pod_identity_association
aws_elasticache_replication_group aws_iam_instance_profile aws_iam_openid_connect_provider
aws_iam_policy aws_iam_role aws_internet_gateway aws_kms_alias aws_kms_key
aws_lambda_function aws_launch_template aws_lb aws_lb_listener aws_lb_listener_certificate
aws_lb_listener_rule aws_lb_target_group aws_lb_target_group_attachment aws_nat_gateway
aws_network_acl aws_opensearch_domain aws_ram_principal_association aws_ram_resource_association
aws_ram_resource_share aws_rds_cluster aws_rds_cluster_instance aws_rds_cluster_parameter_group
aws_route53_record aws_route53_zone aws_route_table aws_route_table_association aws_s3_bucket
aws_s3_bucket_ownership_controls aws_s3_bucket_policy aws_s3_bucket_public_access_block
aws_s3_bucket_replication_configuration aws_s3_bucket_server_side_encryption_configuration
aws_s3_bucket_versioning aws_secretsmanager_secret aws_security_group aws_ssm_parameter
aws_subnet aws_vpc aws_vpc_endpoint aws_vpc_endpoint_service
aws_vpc_endpoint_service_allowed_principal aws_vpc_peering_connection
aws_vpc_security_group_egress_rule aws_vpc_security_group_ingress_rule
'''.split())
REASONS = set('''
managed expected_difference shared ready_for_review context_only missing_dependency
insufficient_discovery external unknown_ownership state_not_supplied unsupported
no_observations state_out_of_scope state_only manual_migration duplicate_ownership
review_ownership configuration_not_observed ownership_review unresolved_identity
configuration_drift missing_destination inferred_dependency cycle blocked_dependency
cross_state_conflict unverified_partition unexpected_destination source_review_required
'''.split())
REASONS |= {'destination_' + reason for reason in REASONS}
STATUS = {'complete', 'denied', 'unavailable', 'incomplete', 'not_collected'}


def require(test):
    if not test:
        raise ValueError('Invalid migration review')


def number(value, minimum=1):
    require(type(value) is int and minimum <= value <= 9007199254740991)
    return value


def flag(value):
    require(type(value) is bool)
    return value


def label(value, allowed):
    require(isinstance(value, str))
    return value if value in allowed else 'unrecognized'


def array(value):
    require(isinstance(value, list))
    return value


def reasons(row):
    return [label(reason, REASONS) for reason in array(row['reasons'])]


def side(report):
    nodes, edges, items, ids = [], [], {}, set()
    code = number(report['exit_code'], 0)
    require(code in (0, 2, 3, 5, 6))
    for row in array(report['nodes']):
        node = number(row['number'])
        require(node not in ids)
        ids.add(node)
        item = number(row['source_item']) if 'source_item' in row else None
        if item:
            key = row['type'], item
            require(key not in items)
            items[key] = node
        nodes.append(dict(number=node, item=item,
                          type=label(row['type'], TYPES) if 'type' in row else 'context',
                          ownership=label(row['ownership'], {'account', 'external', 'unknown'}),
                          states=[number(s) for s in array(row['states'])],
                          stage=number(row['stage'], 0), cycle=number(row.get('cycle', 0), 0),
                          blocked=flag(row['blocked']), reasons=reasons(row)))
    for row in array(report['edges']):
        start, end = number(row['from']), number(row['to'])
        require(start in ids and end in ids)
        edges.append(dict(start=start, end=end, inferred=flag(row['inferred']),
                          cross=flag(row['cross_account'])))
    coverage = [dict(type=label(c['type'], TYPES), source=label(c['source'], STATUS),
                     destination=label(c['destination'], STATUS)) for c in array(report['coverage'])]
    changes = [label(c['kind'], {'unknown', 'ambiguous', 'drift', 'expected'})
               for c in array(report['changes'])]
    return dict(code=code, reasons=reasons(report), nodes=nodes, edges=edges,
                coverage=coverage, changes=changes), items


def page(report):
    try:
        version = number(report['version'])
        require(version in (1, 2))
        source, left = side(report)
        sides, pairs = [source], []
        if version == 2:
            target = report['destination']
            require(number(target['version']) == 1 and 'destination' not in target)
            destination, right = side(target)
            sides.append(destination)
            for match in array(report.get('matches', [])):
                kind = match['type']
                pairs.append([left[kind, number(match['source_item'])],
                              right[kind, number(match['destination_item'])]])
        else:
            require('destination' not in report and 'matches' not in report)
    except (KeyError, TypeError) as error:
        raise ValueError('Invalid migration review') from error
    data = json.dumps(dict(sides=sides, pairs=pairs), separators=(',', ':')).replace('<', r'\u003c')
    template = Path(__file__).with_name('review.html').read_text(encoding='utf-8')
    return template.replace('<!--report-->', data)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('report', type=Path)
    parser.add_argument('output', type=Path)
    args = parser.parse_args()
    try:
        html = page(json.loads(args.report.read_text(encoding='utf-8')))
        with open(args.output, 'x', encoding='utf-8',
                  opener=lambda path, flags: os.open(path, flags, 0o600)) as out:
            out.write(html)
    except FileExistsError:
        parser.error('Choose a new output file.')
    except (ValueError, RecursionError):
        parser.error('Expected a completed v1 or bilateral v2 migration review JSON file.')
    except OSError:
        parser.error('Cannot read report or write output. Discard any partial output.')


if __name__ == '__main__':
    main()
