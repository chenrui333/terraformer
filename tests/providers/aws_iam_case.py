# SPDX-License-Identifier: Apache-2.0

import json
from urllib.parse import quote

from aws_api import ACCOUNT, XML, query_case


def case(key):
    user = "fixture-reader"
    group = "fixture-auditors"
    role = "fixture-worker"
    profile = "fixture-worker-profile"
    alias = "fixture-account"
    policy = "ReadOnlyAccess"
    local = f"arn:aws:iam::{ACCOUNT}:policy/team/{policy}"
    managed = f"arn:aws:iam::aws:policy/{policy}"
    inline = "fixture-home"
    document = quote(json.dumps({"Version": "2012-10-17", "Statement": [{
        "Effect": "Allow", "Action": "s3:GetObject", "Resource": "arn:aws:s3:::fixture-home/${aws:username}/*",
    }]}))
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
    policy_xml = f"""<Path>/team/</Path><PolicyName>{policy}</PolicyName><PolicyId>ANPAFIXTUREEXAMPLE001</PolicyId>
      <Arn>{local}</Arn><DefaultVersionId>v3</DefaultVersionId><AttachmentCount>3</AttachmentCount>
      <IsAttachable>true</IsAttachable>{created}<UpdateDate>2024-02-01T00:00:00Z</UpdateDate>"""

    def attached(arn):
        return (f"<AttachedPolicies><member><PolicyArn>{arn}</PolicyArn>"
                f"<PolicyName>{policy}</PolicyName></member></AttachedPolicies>")

    profile_xml = f"""<Path>/apps/</Path><InstanceProfileName>{profile}</InstanceProfileName>
      <InstanceProfileId>AIPAFIXTUREEXAMPLE001</InstanceProfileId>
      <Arn>arn:aws:iam::{ACCOUNT}:instance-profile/apps/{profile}</Arn>{created}
      <Roles><member>{role_xml}</member></Roles>"""
    inline_names = f"<PolicyNames><member>{inline}</member></PolicyNames>"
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
        "GetUser": f"<User>{user_xml}{tag}</User>", "ListUserPolicies": inline_names,
        "ListAttachedUserPolicies": attached(local), "ListGroupsForUser": "<Groups/>",
        "ListAccessKeys": "<AccessKeyMetadata/>",
    }
    group_actions = {
        "GetGroup": f"<Group>{group_xml}</Group><Users/>", "ListGroupPolicies": inline_names,
        # Same display name, different owners. Reads must follow the marker too.
        "ListAttachedGroupPolicies": attached(managed) + "<IsTruncated>true</IsTruncated><Marker>local</Marker>",
    }
    role_actions = {
        "GetRole": f"<Role>{role_xml}{tag}</Role>",
        "ListRolePolicies": "<PolicyNames/><IsTruncated>true</IsTruncated><Marker>next</Marker>",
        "ListAttachedRolePolicies": attached(local),
    }

    def respond(action, params):
        if not params:
            if action == "GetAccountPasswordPolicy":
                return 404, ("<ErrorResponse><Error><Type>Sender</Type><Code>NoSuchEntity</Code>"
                             "<Message>No account password policy</Message></Error></ErrorResponse>"), XML
            return inventory.get(action)
        if params == {"Scope": "Local"} and action == "ListPolicies":
            return f"<Policies><member>{policy_xml}</member></Policies>"
        if action == "GetInstanceProfile" and params == {"InstanceProfileName": profile}:
            return f"<InstanceProfile>{profile_xml}{tag}</InstanceProfile>"
        if action == "ListRolePolicies" and params == {"RoleName": role, "Marker": "next"}:
            return inline_names + "<IsTruncated>false</IsTruncated>"
        if action == "GetPolicy" and params == {"PolicyArn": local}:
            return f"<Policy>{policy_xml}{tag}</Policy>"
        if action == "GetPolicyVersion" and params == {"PolicyArn": local, "VersionId": "v3"}:
            return (f"<PolicyVersion><Document>{document}</Document><VersionId>v3</VersionId>"
                    "<IsDefaultVersion>true</IsDefaultVersion></PolicyVersion>")
        if action == "ListAttachedGroupPolicies" and params == {"GroupName": group, "Marker": "local"}:
            return attached(local) + "<IsTruncated>false</IsTruncated>"
        for kind, name in (("Role", role), ("User", user), ("Group", group)):
            if action == f"Get{kind}Policy" and params == {f"{kind}Name": name, "PolicyName": inline}:
                return (f"<{kind}Name>{name}</{kind}Name><PolicyName>{inline}</PolicyName>"
                        f"<PolicyDocument>{document}</PolicyDocument>")
        if params == {"PathPrefix": "/aws-service-role/"} and action == "ListRoles":
            return "<Roles/>"
        if params == {"UserName": user}:
            return user_actions.get(action)
        if params == {"GroupName": group}:
            return group_actions.get(action)
        if params == {"RoleName": role}:
            return role_actions.get(action)
        return None

    return query_case(
        key, "iam", "iam", respond,
        expected={"aws_iam_user": [user], "aws_iam_group": [group], "aws_iam_role": [role],
                  "aws_iam_account_alias": [alias], "aws_iam_policy": [local],
                  "aws_iam_group_policy": [f"{group}:{inline}"], "aws_iam_user_policy": [f"{user}:{inline}"],
                  "aws_iam_instance_profile": [profile], "aws_iam_role_policy": [f"{role}:{inline}"],
                  "aws_iam_group_policy_attachment": [f"{group}/{local}", f"{group}/{managed}"],
                  "aws_iam_user_policy_attachment": [f"{user}/{local}"],
                  "aws_iam_role_policy_attachment": [f"{role}/{local}"]},
        discovery=["ListUsers", "ListGroups", "ListRoles", "ListAccessKeys", "ListPolicies",
                   "ListGroupPolicies", "ListUserPolicies", "ListRolePolicies", "ListInstanceProfiles"],
        reads=["GetUser", "GetGroup", "GetRole", "ListAccountAliases", "GetPolicy", "GetPolicyVersion",
               "GetGroupPolicy", "GetUserPolicy", "GetRolePolicy", "ListAttachedGroupPolicies",
               "ListAttachedUserPolicies", "ListAttachedRolePolicies", "GetInstanceProfile"],
    )
