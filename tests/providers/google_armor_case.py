# SPDX-License-Identifier: Apache-2.0
"""Adaptive protection with only one threshold set."""
from google_case import COMPUTE, COMPUTE_ROOT, SELF, adc_case, pages


def case(key):
    def policy(name, **fields):
        return {'kind': 'compute#securityPolicy', 'id': str(6567890123456789000 + len(name)), 'name': name, 'type': 'CLOUD_ARMOR',
                'creationTimestamp': '2025-01-01T00:00:00.000-08:00', 'selfLink': f'{SELF}/global/securityPolicies/{name}',
                'fingerprint': 'MDEyMzQ1Njc=', 'labelFingerprint': '42WmSpB8rSM=', 'description': '',
                'rules': [{'kind': 'compute#securityPolicyRule', 'description': 'default rule', 'priority': 2147483647,
                           'match': {'versionedExpr': 'SRC_IPS_V1', 'config': {'srcIpRanges': ['*']}}, 'action': 'allow',
                           'preview': False}], **fields}

    adaptive = policy('shop-adaptive', adaptiveProtectionConfig={'layer7DdosDefenseConfig': {
        'enable': True, 'ruleVisibility': 'STANDARD', 'thresholdConfigs': [{'name': 'peak', 'detectionLoadThreshold': 0.7}]}})
    plain = policy('shop')
    path = f'{COMPUTE_ROOT}/global/securityPolicies'
    fixture = adc_case(key, 'securityPolicies', discovery={(COMPUTE, path): pages('items', [adaptive], [plain])},
                       reads={(COMPUTE, f'{path}/{p["name"]}'): p for p in (adaptive, plain)},
                       expected={'google_compute_security_policy': ['shop', 'shop-adaptive']})
    fixture['identity'] = lambda kind, attrs: attrs['name']
    return fixture
