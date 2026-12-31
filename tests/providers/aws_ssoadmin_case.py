# SPDX-License-Identifier: Apache-2.0
"""Permission sets of IAM Identity Center with every kind of attachment, next to an empty one."""

import json

from aws_api import ACCOUNT
from aws_json import json_case


def case(key):
    instance = "arn:aws:sso:::instance/ssoins-0123456789abcdef"
    sets = "arn:aws:sso:::permissionSet/ssoins-0123456789abcdef/ps-"
    admin, audit = sets + "0123456789abcdef", sets + "fedcba9876543210"
    group, user = "11111111-2222-3333-4444-555555555555", "66666666-7777-8888-9999-000000000000"
    peer = "210987654321"
    managed = ["arn:aws:iam::aws:policy/ReadOnlyAccess", "arn:aws:iam::aws:policy/job-function/Billing"]
    boundary = "arn:aws:iam::aws:policy/PowerUserAccess"
    custom = {"Name": "fixture-deploy", "Path": "/teams/"}
    # Identity Center has its own ${...} variables.
    policy = json.dumps({"Version": "2012-10-17", "Statement": [{
        "Effect": "Allow", "Action": "s3:GetObject", "Resource": "arn:aws:s3:::fixture/${aws:PrincipalTag/team}/*"}]})
    abac = [{"Key": "team", "Value": {"Source": ["${path:enterprise.department}"]}}]
    created = 1700000000
    details = {
        admin: {"Name": "FixtureAdmin", "PermissionSetArn": admin, "Description": "Fixture administrators", "CreatedDate": created,
                "SessionDuration": "PT4H", "RelayState": "https://console.aws.amazon.com/ec2"},
        audit: {"Name": "FixtureAudit", "PermissionSetArn": audit, "CreatedDate": created, "SessionDuration": "PT1H"},
    }
    assignments = {ACCOUNT: [(group, "GROUP")], peer: [(group, "GROUP"), (user, "USER")]}
    absent = (400, {"__type": "ResourceNotFoundException", "Message": "Not configured"})

    def respond(operation, request):
        request = {name: value for name, value in request.items() if value is not None}
        token = request.pop("NextToken", None)
        if operation == "ListInstances" and not request:
            return {"Instances": [{"InstanceArn": instance, "IdentityStoreId": "d-0123456789", "OwnerAccountId": ACCOUNT, "Status": "ACTIVE"}]}
        if request.pop("InstanceArn", None) != instance:
            return None
        if operation == "DescribeInstanceAccessControlAttributeConfiguration" and not request:
            return {"Status": "ENABLED", "InstanceAccessControlAttributeConfiguration": {"AccessControlAttributes": abac}}
        if operation == "ListPermissionSets" and not request:
            return {"PermissionSets": [audit]} if token == "page-2" else {"PermissionSets": [admin], "NextToken": "page-2"}
        if operation == "ListTagsForResource" and request.keys() == {"ResourceArn"} and request["ResourceArn"] in details:
            return {"Tags": [{"Key": "Environment", "Value": "fixture"}] if request["ResourceArn"] == admin else []}
        chosen = request.pop("PermissionSetArn", None)
        if chosen not in details:
            return None
        full = chosen == admin
        if operation == "ListAccountAssignments" and request.keys() == {"AccountId"} and full:
            return {"AccountAssignments": [{"AccountId": request["AccountId"], "PermissionSetArn": admin, "PrincipalId": principal, "PrincipalType": kind}
                                           for principal, kind in assignments.get(request["AccountId"], [])]}
        if request:
            return None
        if operation == "DescribePermissionSet":
            return {"PermissionSet": details[chosen]}
        if operation == "ListManagedPoliciesInPermissionSet":
            return {"AttachedManagedPolicies": [{"Arn": arn, "Name": arn.rsplit("/", 1)[1]} for arn in managed] if full else []}
        if operation == "ListCustomerManagedPolicyReferencesInPermissionSet":
            return {"CustomerManagedPolicyReferences": [custom] if full else []}
        if operation == "GetInlinePolicyForPermissionSet":
            return {"InlinePolicy": policy if full else ""}
        if operation == "GetPermissionsBoundaryForPermissionSet":
            return {"PermissionsBoundary": {"ManagedPolicyArn": boundary}} if full else absent
        if operation == "ListAccountsForProvisionedPermissionSet":
            return {"AccountIds": list(assignments) if full else []}
        return None

    def identity(kind, attrs):
        if attrs["instance_arn"] != instance:
            raise RuntimeError(f"{kind} belongs to another instance")
        if kind == "aws_ssoadmin_permission_set":
            source = details[attrs["arn"]]
            if (attrs["name"], attrs["session_duration"], attrs["relay_state"] or None) != (
                    source["Name"], source["SessionDuration"], source.get("RelayState")):
                raise RuntimeError("permission set lost its name, session duration or relay state")
            if (attrs["tags"] or {}) != ({"Environment": "fixture"} if attrs["arn"] == admin else {}):
                raise RuntimeError("wrong permission set tags")
        elif kind == "aws_ssoadmin_instance_access_control_attributes":
            if [(row["key"], row["value"][0]["source"]) for row in attrs["attribute"]] != [("team", ["${path:enterprise.department}"])]:
                raise RuntimeError("instance lost an access control attribute")
        elif attrs["permission_set_arn"] != admin:
            raise RuntimeError(f"{kind} belongs to another permission set")
        elif kind == "aws_ssoadmin_permission_set_inline_policy" and json.loads(attrs["inline_policy"]) != json.loads(policy):
            raise RuntimeError("wrong inline policy")
        elif kind == "aws_ssoadmin_permissions_boundary_attachment" and attrs["permissions_boundary"][0]["managed_policy_arn"] != boundary:
            raise RuntimeError("wrong permissions boundary")
        elif kind == "aws_ssoadmin_customer_managed_policy_attachment" and attrs["customer_managed_policy_reference"] != [{"name": "fixture-deploy", "path": "/teams/"}]:
            raise RuntimeError("wrong customer managed policy")
        return attrs["id"]

    of_admin = f"{admin},{instance}"
    fixture = json_case(
        key, "sso", "SWBExternalService", respond, resource="ssoadmin",
        expected={
            "aws_ssoadmin_instance_access_control_attributes": [instance],
            "aws_ssoadmin_permission_set": sorted([of_admin, f"{audit},{instance}"]),
            "aws_ssoadmin_managed_policy_attachment": sorted(f"{arn},{of_admin}" for arn in managed),
            "aws_ssoadmin_customer_managed_policy_attachment": [f"fixture-deploy,/teams/,{of_admin}"],
            "aws_ssoadmin_permission_set_inline_policy": [of_admin],
            "aws_ssoadmin_permissions_boundary_attachment": [of_admin],
            "aws_ssoadmin_account_assignment": sorted(f"{principal},{kind},{account},AWS_ACCOUNT,{of_admin}"
                                                      for account, rows in assignments.items() for principal, kind in rows),
        },
        discovery=["ListInstances", "DescribeInstanceAccessControlAttributeConfiguration", "ListPermissionSets", "DescribePermissionSet",
                   "ListManagedPoliciesInPermissionSet", "ListCustomerManagedPolicyReferencesInPermissionSet", "GetInlinePolicyForPermissionSet",
                   "GetPermissionsBoundaryForPermissionSet", "ListAccountsForProvisionedPermissionSet", "ListAccountAssignments"],
        reads=["DescribePermissionSet", "ListTagsForResource", "ListAccountAssignments"])
    fixture["identity"] = identity
    return fixture
