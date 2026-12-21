# SPDX-License-Identifier: Apache-2.0
"""Only the two selected relationships may be discovered or refreshed."""

from aws_api import ACCOUNT, query_case


def case(key):
    user = "fixture-reader"
    group = "fixture-auditors"
    policy = f"arn:aws:iam::{ACCOUNT}:policy/team/ReadOnly"
    membership = f"{user}/{group}"
    attachment = f"{group}/{policy}"

    def respond(action, params):
        if action == "ListUsers" and not params:
            return ("<Users><member><UserName>unrelated</UserName></member>"
                    f"<member><UserName>{user}</UserName></member></Users>")
        if action == "ListGroups" and not params:
            return ("<Groups><member><GroupName>unrelated</GroupName></member></Groups>"
                    "<IsTruncated>true</IsTruncated><Marker>auditors</Marker>")
        if action == "ListGroups" and params == {"Marker": "auditors"}:
            return f"<Groups><member><GroupName>{group}</GroupName></member></Groups>"
        if action == "ListGroupsForUser" and params == {"UserName": user}:
            return ("<Groups><member><GroupName>unrelated</GroupName></member>"
                    f"<member><GroupName>{group}</GroupName></member></Groups>")
        if action == "ListAttachedGroupPolicies" and params == {"GroupName": group}:
            return ("<AttachedPolicies><member><PolicyName>ReadOnly</PolicyName>"
                    f"<PolicyArn>{policy}</PolicyArn></member></AttachedPolicies>")
        return None

    return query_case(
        key, "iam", "iam", respond,
        flags=[f"--filter=iam_user_group_membership={membership}",
               f"--filter=aws_iam_group_policy_attachment='{attachment}'"],
        expected={"aws_iam_user_group_membership": [membership], "aws_iam_group_policy_attachment": [attachment]},
        discovery=["ListUsers", "ListGroups"], reads=["ListGroupsForUser", "ListAttachedGroupPolicies"],
    )
