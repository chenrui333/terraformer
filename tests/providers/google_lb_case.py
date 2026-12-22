# SPDX-License-Identifier: Apache-2.0
"""An external HTTPS load balancer. A self-managed certificate has an unreadable private key and is not a managed one."""
from google_case import COMPUTE, COMPUTE_ROOT, SELF, ZONES, adc_case, pages


def case(key):
    def item(kind, collection, name, **fields):
        return {'kind': f'compute#{kind}', 'id': str(5567890123456789000 + len(name)), 'name': name,
                'creationTimestamp': '2025-01-01T00:00:00.000-08:00', 'selfLink': f'{SELF}/global/{collection}/{name}', **fields}

    health = item('healthCheck', 'healthChecks', 'web-health', type='HTTPS', checkIntervalSec=10, timeoutSec=5,
                  healthyThreshold=2, unhealthyThreshold=3, logConfig={'enable': True},
                  httpsHealthCheck={'port': 8443, 'portSpecification': 'USE_FIXED_PORT', 'requestPath': '/ready', 'proxyHeader': 'NONE'})
    backend = item('backendService', 'backendServices', 'web-backend', protocol='HTTPS', portName='https', timeoutSec=30,
                   loadBalancingScheme='EXTERNAL_MANAGED', healthChecks=[health['selfLink']], enableCDN=False,
                   sessionAffinity='NONE', localityLbPolicy='ROUND_ROBIN', connectionDraining={'drainingTimeoutSec': 60},
                   logConfig={'enable': True, 'sampleRate': 0.5, 'optionalMode': 'EXCLUDE_ALL_OPTIONAL'}, fingerprint='MDEyMzQ1Njc=',
                   backends=[{'group': f'{SELF}/zones/{ZONES[0]}/instanceGroups/web', 'balancingMode': 'UTILIZATION',
                              'maxUtilization': 0.8, 'capacityScaler': 1}])
    urls = item('urlMap', 'urlMaps', 'web-routes', defaultService=backend['selfLink'], fingerprint='MDEyMzQ1Njc=',
                hostRules=[{'hosts': ['shop.example.org'], 'pathMatcher': 'shop'}],
                pathMatchers=[{'name': 'shop', 'defaultService': backend['selfLink'],
                               'pathRules': [{'paths': ['/api/*'], 'service': backend['selfLink']}]}])
    redirect = item('urlMap', 'urlMaps', 'redirect-https', fingerprint='MDEyMzQ1Njc=', defaultUrlRedirect={
        'httpsRedirect': True, 'redirectResponseCode': 'MOVED_PERMANENTLY_DEFAULT', 'stripQuery': False})
    certificate = item('sslCertificate', 'sslCertificates', 'shop-managed', type='MANAGED', expireTime='2030-01-01T00:00:00.000-08:00',
                       managed={'domains': ['shop.example.org'], 'status': 'ACTIVE', 'domainStatus': {'shop.example.org': 'ACTIVE'}},
                       subjectAlternativeNames=['shop.example.org'])
    uploaded = item('sslCertificate', 'sslCertificates', 'shop-uploaded', type='SELF_MANAGED',
                    certificate='fixture-uploaded-certificate', selfManaged={'certificate': 'fixture-uploaded-certificate'})
    https = item('targetHttpsProxy', 'targetHttpsProxies', 'web-https', urlMap=urls['selfLink'],
                 sslCertificates=[certificate['selfLink']], quicOverride='NONE', fingerprint='MDEyMzQ1Njc=')
    http = item('targetHttpProxy', 'targetHttpProxies', 'web-http', urlMap=redirect['selfLink'], fingerprint='MDEyMzQ1Njc=')

    def rule(name, target, port):
        return item('forwardingRule', 'forwardingRules', name, IPAddress='192.0.2.80', IPProtocol='TCP', portRange=f'{port}-{port}',
                    target=target['selfLink'], loadBalancingScheme='EXTERNAL_MANAGED', networkTier='PREMIUM', labelFingerprint='42WmSpB8rSM=')

    collections = {'healthChecks': [health], 'backendServices': [backend], 'urlMaps': [urls, redirect],
                   'sslCertificates': [certificate], 'targetHttpsProxies': [https], 'targetHttpProxies': [http],
                   'forwardingRules': [rule('web-https', https, 443), rule('web-http', http, 80)]}
    discovery = {(COMPUTE, f'{COMPUTE_ROOT}/global/{c}'): pages('items', items[:1], items[1:]) for c, items in collections.items()}
    discovery[COMPUTE, f'{COMPUTE_ROOT}/global/sslCertificates'] = pages('items', [uploaded], [certificate])
    fixture = adc_case(
        key, 'healthChecks,backendServices,urlMaps,sslCertificates,targetHttpsProxies,targetHttpProxies,globalForwardingRules',
        discovery=discovery,
        reads={(COMPUTE, f'{COMPUTE_ROOT}/global/{c}/{item["name"]}'): item for c, items in collections.items() for item in items},
        expected={
            'google_compute_health_check': ['web-health|HTTPS|10'],
            'google_compute_backend_service': ['web-backend|HTTPS|EXTERNAL_MANAGED|60'],
            'google_compute_url_map': ['redirect-https|', f'web-routes|{backend["selfLink"]}'],
            'google_compute_managed_ssl_certificate': ['shop-managed|MANAGED'],
            'google_compute_target_https_proxy': [f'web-https|{urls["selfLink"]}'],
            'google_compute_target_http_proxy': [f'web-http|{redirect["selfLink"]}'],
            'google_compute_global_forwarding_rule': [f'web-http|{http["selfLink"]}|80-80', f'web-https|{https["selfLink"]}|443-443'],
        })
    fixture['sensitive'].append('fixture-uploaded-certificate')

    def identity(kind, attrs):
        fields = {'google_compute_health_check': ('type', 'check_interval_sec'),
                  'google_compute_backend_service': ('protocol', 'load_balancing_scheme', 'connection_draining_timeout_sec'),
                  'google_compute_url_map': ('default_service',), 'google_compute_managed_ssl_certificate': ('type',),
                  'google_compute_target_https_proxy': ('url_map',), 'google_compute_target_http_proxy': ('url_map',),
                  'google_compute_global_forwarding_rule': ('target', 'port_range')}[kind]
        return '|'.join([attrs['name'], *(str(attrs[field] or '') for field in fields)])

    fixture['identity'] = identity
    return fixture
