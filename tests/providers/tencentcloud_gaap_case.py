# SPDX-License-Identifier: Apache-2.0
"""A GAAP real server, and a certificate whose content the provider cannot read."""
import json

from tencentcloud_case import case as network_case


def case(key):
    base = network_case(key)
    secret_id, _ = base['sensitive']
    region = 'ap-guangzhou'
    gaap, tags = 'gaap.tencentcloudapi.com', 'tag.tencentcloudapi.com'
    server = dict(RealServerId='rs-abcdefgh', RealServerIP='203.0.113.10', RealServerName='origin', ProjectId=0, TagSet=[])
    certificate = dict(CertificateId='cert-abcdefgh', CertificateAlias='shop', CertificateName='shop', CertificateType=2, CreateTime=1735689600)
    answers = {'DescribeProxies': dict(ProxySet=[], InstanceSet=[], TotalCount=0),
               'DescribeRealServers': dict(RealServerSet=[server], TotalCount=1),
               'DescribeCertificates': dict(CertificateSet=[certificate], TotalCount=1)}

    def route(method, host, path, query, headers, body):
        if method != 'POST' or path != '/' or 'Credential=' + secret_id + '/' not in headers.get('Authorization', ''):
            return None
        action = headers.get('X-TC-Action')
        if host == gaap:
            result = answers.get(action)
        elif host == tags and action == 'DescribeResourceTagsByResourceIds' and json.loads(body).get('ResourceIds') == [server['RealServerId']]:
            result = dict(Tags=[], TotalCount=0)
        else:
            result = None
        return None if result is None else (200, {'Response': dict(result, RequestId='12345678-1234-1234-1234-123456789012')})

    def check_hcl(files):
        if any(name in text for text in files.values() for name in ('tencentcloud_gaap_certificate', 'content')):
            raise RuntimeError('an import wrote a certificate')

    return dict(base, args=[key, '--regions=' + region, '--resources=gaap'], hosts=[gaap, tags], route=route, check_hcl=check_hcl,
                discovery=list(answers), reads=['DescribeRealServers', 'DescribeResourceTagsByResourceIds'],
                expected={'tencentcloud_gaap_realserver': [server['RealServerId']]},
                outcome={('unsupported', 'tencentcloud_gaap_certificate'): 1})
