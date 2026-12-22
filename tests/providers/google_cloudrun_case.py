# SPDX-License-Identifier: Apache-2.0
"""Regional v2 services: safe secret references, no literal credentials or managed functions."""
from google_case import PROJECT, REGION, adc_case, pages


def case(key):
    host = 'run.googleapis.com'
    parent = f'projects/{PROJECT}/locations/{REGION}/services'
    path = f'/v2/{parent}'
    image = f'{REGION}-docker.pkg.dev/{PROJECT}/apps/orders:1.0'
    container = {
        'image': image, 'ports': [{'name': 'http1', 'containerPort': 8080}],
        'resources': {'limits': {'cpu': '1', 'memory': '512Mi'}, 'cpuIdle': True, 'startupCpuBoost': True},
        'env': [{'name': 'DATABASE_PASSWORD', 'valueSource': {'secretKeyRef': {'secret': 'orders-password', 'version': '5'}}}],
    }
    template = {
        'containers': [container], 'serviceAccount': f'orders-worker@{PROJECT}.iam.gserviceaccount.com',
        'timeout': '300s', 'maxInstanceRequestConcurrency': 80, 'scaling': {'maxInstanceCount': 20},
        'executionEnvironment': 'EXECUTION_ENVIRONMENT_GEN2',
    }
    service = {
        'name': f'{parent}/orders', 'generation': '2', 'observedGeneration': '2', 'template': template,
        'terminalCondition': {'type': 'Ready', 'state': 'CONDITION_SUCCEEDED'},
        'traffic': [{'type': 'TRAFFIC_TARGET_ALLOCATION_TYPE_LATEST', 'percent': 100}],
        'ingress': 'INGRESS_TRAFFIC_INTERNAL_ONLY', 'launchStage': 'GA',
        'uri': 'https://orders-fixture-uc.a.run.app', 'labels': {'team': 'orders'},
    }
    secret = 'fixture-cloud-run-plaintext'
    unsafe = {**service, 'name': f'{parent}/inline', 'template': {
        **template, 'containers': [{**container, 'env': [{'name': 'PASSWORD', 'value': secret}]}],
    }}
    managed = {**service, 'name': f'{parent}/function', 'labels': {'goog-managed-by': 'cloudfunctions'}}
    failed = {**service, 'name': f'{parent}/failed', 'terminalCondition': {'type': 'Ready', 'state': 'CONDITION_FAILED'}}
    fixture = adc_case(key, 'cloudRun', region=REGION,
                       discovery={(host, path): pages('services', [unsafe, managed], [failed, service])},
                       reads={(host, f'{path}/orders'): service},
                       expected={'google_cloud_run_v2_service': [f'{parent}/orders']})
    fixture['sensitive'].append(secret)

    def verify(kind, attrs):
        if attrs['labels'] != service['labels']:
            raise RuntimeError('Cloud Run labels are missing from the configuration')
        return attrs['id']

    fixture['identity'] = verify
    return fixture
