# SPDX-License-Identifier: Apache-2.0

import json
from urllib.parse import quote, unquote

from aws_api import ACCOUNT, XML, adoptable, query_case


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
    issuer = "oidc.eks.us-west-2.amazonaws.com/id/0123456789ABCDEF0123456789ABCDEF"
    oidc = f"arn:aws:iam::{ACCOUNT}:oidc-provider/{issuer}"
    audiences = ["fixture-app", "sts.amazonaws.com"]
    thumbprint = "0123456789abcdef0123456789abcdef01234567"
    document = quote(json.dumps({"Version": "2012-10-17", "Statement": [{
        "Effect": "Allow", "Action": "s3:GetObject", "Resource": "arn:aws:s3:::fixture-home/${aws:username}/*",
    }]}))
    web_identity = {
        "Effect": "Allow", "Principal": {"Federated": oidc}, "Action": "sts:AssumeRoleWithWebIdentity",
        "Condition": {"StringEquals": {f"{issuer}:aud": "sts.amazonaws.com",
                                       f"{issuer}:sub": "system:serviceaccount:apps:fixture-worker"}},
    }
    trust = quote(json.dumps({"Version": "2012-10-17", "Statement": [{
        "Effect": "Allow", "Principal": {"Service": "ec2.amazonaws.com"}, "Action": "sts:AssumeRole",
    }, web_identity]}))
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
        "ListOpenIDConnectProviders": f"<OpenIDConnectProviderList><member><Arn>{oidc}</Arn></member></OpenIDConnectProviderList>",
        "ListSAMLProviders": "<SAMLProviderList/>",
    }
    user_actions = {
        "GetUser": f"<User>{user_xml}{tag}</User>", "ListUserPolicies": inline_names,
        "ListAttachedUserPolicies": attached(managed) + "<IsTruncated>true</IsTruncated><Marker>local</Marker>",
        "ListGroupsForUser": "<Groups/>",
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
        "ListAttachedRolePolicies": attached(local) + "<IsTruncated>true</IsTruncated><Marker>aws</Marker>",
    }

    def respond(action, params):
        if not params:
            if action == "GetAccountPasswordPolicy":
                return 404, ("<ErrorResponse><Error><Type>Sender</Type><Code>NoSuchEntity</Code>"
                             "<Message>No account password policy</Message></Error></ErrorResponse>"), XML
            return inventory.get(action)
        if params == {"Scope": "Local"} and action == "ListPolicies":
            return f"<Policies><member>{policy_xml}</member></Policies>"
        if action == "GetOpenIDConnectProvider" and params == {"OpenIDConnectProviderArn": oidc}:
            clients = "".join(f"<member>{client}</member>" for client in audiences)
            return (f"<Url>{issuer}</Url><ClientIDList>{clients}</ClientIDList>"
                    f"<ThumbprintList><member>{thumbprint}</member></ThumbprintList>{created}{tag}")
        if action == "ListAttachedRolePolicies" and params == {"RoleName": role, "Marker": "aws"}:
            return attached(managed) + "<IsTruncated>false</IsTruncated>"
        if action == "GetInstanceProfile" and params == {"InstanceProfileName": profile}:
            return f"<InstanceProfile>{profile_xml}{tag}</InstanceProfile>"
        if action == "ListRolePolicies" and params == {"RoleName": role, "Marker": "next"}:
            return inline_names + "<IsTruncated>false</IsTruncated>"
        if action == "GetPolicy" and params == {"PolicyArn": local}:
            return f"<Policy>{policy_xml}{tag}</Policy>"
        if action == "GetPolicyVersion" and params == {"PolicyArn": local, "VersionId": "v3"}:
            return (f"<PolicyVersion><Document>{document}</Document><VersionId>v3</VersionId>"
                    "<IsDefaultVersion>true</IsDefaultVersion></PolicyVersion>")
        if action == "ListAttachedUserPolicies" and params == {"UserName": user, "Marker": "local"}:
            return attached(local) + "<IsTruncated>false</IsTruncated>"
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

    def identity(kind, attrs):
        if kind == "aws_iam_policy":
            if (attrs["arn"] != local or attrs["path"] != "/team/" or attrs["name"] != policy
                    or json.loads(attrs["policy"]) != json.loads(unquote(document))):
                raise RuntimeError("lost the customer policy path or default version document")
        if kind == "aws_iam_openid_connect_provider":
            if (attrs["url"] != issuer or sorted(attrs["client_id_list"]) != audiences
                    or attrs["thumbprint_list"] != [thumbprint]):
                raise RuntimeError("lost issuer path, audience or thumbprint")
        if kind == "aws_iam_role" and web_identity not in json.loads(attrs["assume_role_policy"])["Statement"]:
            raise RuntimeError("lost OIDC principal or trust conditions")
        if kind.endswith("_policy_attachment"):
            principal = kind.split("_")[2]
            if attrs["id"] != f"{attrs[principal]}/{attrs['policy_arn']}":
                raise RuntimeError(f"{kind} lost its policy owner")
        return attrs["id"]

    result = query_case(
        key, "iam", "iam", respond,
        expected={"aws_iam_user": [user], "aws_iam_group": [group], "aws_iam_role": [role],
                  "aws_iam_account_alias": [alias], "aws_iam_policy": [local],
                  "aws_iam_group_policy": [f"{group}:{inline}"], "aws_iam_user_policy": [f"{user}:{inline}"],
                  "aws_iam_instance_profile": [profile], "aws_iam_role_policy": [f"{role}:{inline}"],
                  "aws_iam_group_policy_attachment": [f"{group}/{local}", f"{group}/{managed}"],
                  "aws_iam_user_policy_attachment": [f"{user}/{local}", f"{user}/{managed}"],
                  "aws_iam_role_policy_attachment": [f"{role}/{local}", f"{role}/{managed}"],
                  "aws_iam_openid_connect_provider": [oidc]},
        discovery=["ListUsers", "ListGroups", "ListRoles", "ListAccessKeys", "ListPolicies",
                   "ListGroupPolicies", "ListUserPolicies", "ListRolePolicies", "ListInstanceProfiles",
                   "ListOpenIDConnectProviders"],
        reads=["GetUser", "GetGroup", "GetRole", "ListAccountAliases", "GetPolicy", "GetPolicyVersion",
               "GetGroupPolicy", "GetUserPolicy", "GetRolePolicy", "ListAttachedGroupPolicies",
               "ListAttachedUserPolicies", "ListAttachedRolePolicies", "GetInstanceProfile", "GetOpenIDConnectProvider"],
    )
    result["identity"] = identity
    result["imports"] = {("aws_iam_policy", local): local}

    def scan(action, params):
        return respond(action, {"Scope": "Local"} if action == "ListPolicies" else params)

    return adoptable(result, {"aws_iam_role": [role], "aws_iam_policy": [local]},
                     scan=query_case(key, "", "iam", scan, expected={}, discovery=[], reads=[]))
