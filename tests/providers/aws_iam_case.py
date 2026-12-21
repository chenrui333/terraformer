# SPDX-License-Identifier: Apache-2.0

import json
from urllib.parse import quote

from aws_api import ACCOUNT, XML, query_case


def case(key):
    user = "fixture-reader"
    group = "fixture-auditors"
    role = "fixture-worker"
    profile = "fixture-worker-profile"
    policy = "read"
    document = quote(json.dumps({"Version": "2012-10-17", "Statement": [{
        "Effect": "Allow", "Action": "s3:ListBucket", "Resource": "arn:aws:s3:::fixture-bucket",
    }]}))
    alias = "fixture-account"
    trust = quote(json.dumps({"Version": "2012-10-17", "Statement": [{
        "Effect": "Allow", "Principal": {"Service": "ec2.amazonaws.com"}, "Action": "sts:AssumeRole",
    }]}))
    created = "<CreateDate>2024-01-01T00:00:00Z</CreateDate>"
    tag = "<Tags><member><Key>Environment</Key><Value>fixture</Value></member></Tags>"
    user_xml = f"""<Path>/team/</Path><UserName>{user}</UserName><UserId>AIDAFIXTUREEXAMPLE002</UserId>
      <Arn>arn:aws:iam::{ACCOUNT}:user/team/{user}</Arn>{created}"""
    group_xml = f"""<Path>/team/</Path><GroupName>{group}</GroupName><GroupId>AGPAFIXTUREEXAMPLE001</GroupId>
      <Arn>arn:aws:iam::{ACCOUNT}:group/team/{group}</Arn>{created}"""
    role_xml = f"""<Path>/apps/</Path><RoleName>{role}</RoleName><RoleId>AROAFIXTUREEXAMPLE001</RoleId>
      <Arn>arn:aws:iam::{ACCOUNT}:role/apps/{role}</Arn>{created}
      <AssumeRolePolicyDocument>{trust}</AssumeRolePolicyDocument><MaxSessionDuration>3600</MaxSessionDuration>"""
    profile_xml = f"""<Path>/apps/</Path><InstanceProfileName>{profile}</InstanceProfileName>
      <InstanceProfileId>AIPAFIXTUREEXAMPLE001</InstanceProfileId>
      <Arn>arn:aws:iam::{ACCOUNT}:instance-profile/apps/{profile}</Arn>{created}
      <Roles><member>{role_xml}</member></Roles>"""
    inventory = {
        "ListUsers": f"<Users><member>{user_xml}</member></Users>",
        "ListGroups": f"<Groups><member>{group_xml}</member></Groups>",
        "ListRoles": f"<Roles><member>{role_xml}</member></Roles>",
        "ListAccountAliases": f"<AccountAliases><member>{alias}</member></AccountAliases>",
        "ListInstanceProfiles": f"<InstanceProfiles><member>{profile_xml}</member></InstanceProfiles>",
        "ListOpenIDConnectProviders": "<OpenIDConnectProviderList/>",
        "ListSAMLProviders": "<SAMLProviderList/>",
    }
    user_actions = {
        "GetUser": f"<User>{user_xml}{tag}</User>", "ListUserPolicies": "<PolicyNames/>",
        "ListAttachedUserPolicies": "<AttachedPolicies/>", "ListGroupsForUser": "<Groups/>",
        "ListAccessKeys": "<AccessKeyMetadata/>",
    }
    group_actions = {
        "GetGroup": f"<Group>{group_xml}</Group><Users/>", "ListGroupPolicies": "<PolicyNames/>",
        "ListAttachedGroupPolicies": "<AttachedPolicies/>",
    }
    role_actions = {
        "GetRole": f"<Role>{role_xml}{tag}</Role>",
        "ListRolePolicies": "<PolicyNames/><IsTruncated>true</IsTruncated><Marker>next</Marker>",
        "ListAttachedRolePolicies": "<AttachedPolicies/>",
    }

    def respond(action, params):
        if not params:
            if action == "GetAccountPasswordPolicy":
                return 404, ("<ErrorResponse><Error><Type>Sender</Type><Code>NoSuchEntity</Code>"
                             "<Message>No account password policy</Message></Error></ErrorResponse>"), XML
            return inventory.get(action)
        if params == {"Scope": "Local"} and action == "ListPolicies":
            return "<Policies/>"
        if params == {"PathPrefix": "/aws-service-role/"} and action == "ListRoles":
            return "<Roles/>"
        if params == {"UserName": user}:
            return user_actions.get(action)
        if params == {"GroupName": group}:
            return group_actions.get(action)
        if action == "GetInstanceProfile" and params == {"InstanceProfileName": profile}:
            return f"<InstanceProfile>{profile_xml}{tag}</InstanceProfile>"
        if action == "ListRolePolicies" and params == {"RoleName": role, "Marker": "next"}:
            return f"<PolicyNames><member>{policy}</member></PolicyNames><IsTruncated>false</IsTruncated>"
        if action == "GetRolePolicy" and params == {"RoleName": role, "PolicyName": policy}:
            return (f"<RoleName>{role}</RoleName><PolicyName>{policy}</PolicyName>"
                    f"<PolicyDocument>{document}</PolicyDocument>")
        if params == {"RoleName": role}:
            return role_actions.get(action)
        return None

    return query_case(
        key, "iam", "iam", respond,
        expected={"aws_iam_user": [user], "aws_iam_group": [group], "aws_iam_role": [role],
                  "aws_iam_account_alias": [alias], "aws_iam_instance_profile": [profile],
                  "aws_iam_role_policy": [f"{role}:{policy}"]},
        discovery=["ListUsers", "ListGroups", "ListRoles", "ListAccessKeys", "ListInstanceProfiles",
                   "ListRolePolicies"],
        reads=["GetUser", "GetGroup", "GetRole", "ListAccountAliases", "GetInstanceProfile", "GetRolePolicy"],
    )
