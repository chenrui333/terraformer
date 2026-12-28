# SPDX-License-Identifier: Apache-2.0
"""A user pool client, whose read returns its secret."""
from aws_api import REGION
from aws_json import json_case


def case(key):
    pool, client_id, secret = f'{REGION}_fixture01', '1h57kf5cpq17m0eml12EXAMPLE', 'synthetic-cognito-client-secret'
    client = {'UserPoolId': pool, 'ClientId': client_id, 'ClientName': 'web', 'ClientSecret': secret, 'RefreshTokenValidity': 30,
              'AccessTokenValidity': 60, 'IdTokenValidity': 60, 'AuthSessionValidity': 3, 'EnableTokenRevocation': True,
              'TokenValidityUnits': {'AccessToken': 'minutes', 'IdToken': 'minutes', 'RefreshToken': 'days'},
              'ExplicitAuthFlows': ['ALLOW_REFRESH_TOKEN_AUTH', 'ALLOW_USER_SRP_AUTH'], 'PreventUserExistenceErrors': 'ENABLED',
              'AllowedOAuthFlowsUserPoolClient': False, 'EnablePropagateAdditionalUserContextData': False,
              'CreationDate': 1735689600, 'LastModifiedDate': 1735689600}

    def respond(action, request):
        if action == 'ListUserPools':
            return {'UserPools': [{'Id': pool, 'Name': 'customers'}]}
        if action == 'ListUserPoolClients' and request.get('UserPoolId') == pool:
            return {'UserPoolClients': [{'ClientId': client_id, 'ClientName': 'web', 'UserPoolId': pool}]}
        if action == 'DescribeUserPoolClient' and request == {'UserPoolId': pool, 'ClientId': client_id}:
            return {'UserPoolClient': client}
        return None

    fixture = json_case(key, 'cognito-idp', 'AWSCognitoIdentityProviderService', respond, resource='cognito',
                        expected={'aws_cognito_user_pool_client': [client_id]}, discovery=['ListUserPools', 'ListUserPoolClients'],
                        reads=['DescribeUserPoolClient'],
                        flags=[f"--filter=Type=cognito_user_pool_client;Name=id;Value='{pool}/{client_id}'"])
    fixture['sensitive'].append(secret)
    return fixture
