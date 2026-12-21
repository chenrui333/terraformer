# SPDX-License-Identifier: Apache-2.0
"""A member-only selection needs no IAM admin calls; preserve each IAM v3 grant."""
from google_case import PROJECT, adc_case


def case(key):
    role = 'roles/pubsub.subscriber'
    worker = f'serviceAccount:orders-worker@{PROJECT}.iam.gserviceaccount.com'
    expression = 'request.time < timestamp("2030-01-01T00:00:00Z")'
    policy = {'version': 3, 'etag': 'BwYAAAAAAAE=', 'bindings': [
        {'role': role, 'members': [worker, 'deleted:user:former@example.org?uid=1234']},
        {'role': role, 'members': ['group:reviewers@example.org'],
         'condition': {'title': 'temporary', 'description': 'Check ${orders}', 'expression': expression}},
        {'role': 'roles/viewer', 'members': ['group:ignored@example.org']},
    ]}
    route = {('cloudresourcemanager.googleapis.com', f'/v1/projects/{PROJECT}:getIamPolicy'): policy}
    fixture = adc_case(key, 'iam', discovery=route, reads=route, expected={'google_project_iam_member': [
        f'{PROJECT}/{role}/group:reviewers@example.org/temporary/Check ${{orders}}/{expression}',
        f'{PROJECT}/{role}/{worker}',
    ]})
    fixture['args'].append(f'--filter=Type=google_project_iam_member;Name=role;Value={role}')
    return fixture
