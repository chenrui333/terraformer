# SPDX-License-Identifier: Apache-2.0
"""Users, groups and memberships of the directory behind IAM Identity Center."""

from aws_api import ACCOUNT
from aws_json import json_case


def case(key):
    store = "d-0123456789"
    user, group = "11111111-2222-3333-4444-555555555555", "66666666-7777-8888-9999-000000000000"
    member, foreign = "aaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee", "ffffffff-bbbb-4ccc-8ddd-eeeeeeeeeeee"
    person = {"IdentityStoreId": store, "UserId": user, "UserName": "fixture.user", "DisplayName": "Fixture User",
              "Name": {"GivenName": "Fixture", "FamilyName": "User"}, "Emails": [{"Value": "fixture@example.com", "Type": "work", "Primary": True}],
              "Title": "Engineer", "UserStatus": "ENABLED"}
    team = {"IdentityStoreId": store, "GroupId": group, "DisplayName": "fixture-operators", "Description": "On-call engineers"}
    membership = {"IdentityStoreId": store, "MembershipId": member, "GroupId": group, "MemberId": {"UserId": user}}

    def instances(operation, request):
        if operation == "ListInstances" and not request:
            return {"Instances": [{"InstanceArn": "arn:aws:sso:::instance/ssoins-0123456789abcdef", "IdentityStoreId": store, "OwnerAccountId": ACCOUNT, "Status": "ACTIVE"}]}
        return None

    def respond(operation, request):
        if request.pop("IdentityStoreId", None) != store:
            return None
        token = request.pop("NextToken", None)
        if operation == "ListUsers" and not request:
            return {"Users": [person]}
        if operation == "ListGroups" and not request:
            return {"Groups": [team]} if token == "page-2" else {"Groups": [], "NextToken": "page-2"}
        if operation == "ListGroupMemberships" and request == {"GroupId": group}:
            # A member of a kind that nobody knows yet cannot be managed.
            return {"GroupMemberships": [membership, {**membership, "MembershipId": foreign, "MemberId": {"DeviceId": user}}]}
        if operation == "DescribeUser" and request == {"UserId": user}:
            return person
        if operation == "DescribeGroup" and request == {"GroupId": group}:
            return team
        if operation == "DescribeGroupMembership" and request == {"MembershipId": member}:
            return membership
        return None

    def identity(kind, attrs):
        if attrs["identity_store_id"] != store:
            raise RuntimeError(f"{kind} belongs to another directory")
        if kind == "aws_identitystore_user":
            name = attrs["name"][0]
            if (attrs["user_name"], name["given_name"], name["family_name"], attrs["emails"][0]["value"]) != ("fixture.user", "Fixture", "User", "fixture@example.com"):
                raise RuntimeError("user lost its names or address")
        elif kind == "aws_identitystore_group":
            if (attrs["display_name"], attrs["description"]) != ("fixture-operators", "On-call engineers"):
                raise RuntimeError("group lost its name or description")
        elif (attrs["group_id"], attrs["member_id"]) != (group, user):
            raise RuntimeError("wrong membership")
        return attrs["id"]

    # The directory comes from the list of Identity Center instances.
    parent = json_case(key, "sso", "SWBExternalService", instances, expected={}, discovery=["ListInstances"], reads=[])
    fixture = json_case(
        key, "identitystore", "AWSIdentityStore", respond,
        expected={"aws_identitystore_user": [f"{store}/{user}"], "aws_identitystore_group": [f"{store}/{group}"],
                  "aws_identitystore_group_membership": [f"{store}/{member}"]},
        discovery=["ListUsers", "ListGroups", "ListGroupMemberships"], reads=["DescribeUser", "DescribeGroup", "DescribeGroupMembership"])
    directory = fixture["route"]
    fixture["hosts"] = [*fixture["hosts"], *(host for host in parent["hosts"] if host not in fixture["hosts"])]
    fixture["route"] = lambda method, host, *request: (parent if host == parent["hosts"][1] else {"route": directory})["route"](method, host, *request)
    fixture["discovery"] = [*parent["discovery"], *fixture["discovery"]]
    fixture["identity"] = identity
    return fixture
