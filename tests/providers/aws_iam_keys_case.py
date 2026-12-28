# SPDX-License-Identifier: Apache-2.0
"""Active and inactive access keys, whose secrets AWS never returns."""

from aws_api import query_case
from aws_xml import items, xml


def case(key):
    user = "fixture-deploy"
    # The keys that the AWS documentation uses.
    active, inactive = "AKIAIOSFODNN7EXAMPLE", "AKIAI44QH8DHBEXAMPLE"
    status = {active: "Active", inactive: "Inactive"}

    def respond(action, params):
        if action == "ListUsers" and not params:
            return xml(Users=items("member", {"UserName": "unrelated"}, {"UserName": user}))
        if action == "ListAccessKeys" and params == {"UserName": "unrelated"}:
            return xml(AccessKeyMetadata=[])
        if action == "ListAccessKeys" and params == {"UserName": user}:
            return xml(AccessKeyMetadata=items("member", *(
                {"UserName": user, "AccessKeyId": identity, "Status": state, "CreateDate": "2024-01-02T03:04:05Z"} for identity, state in status.items())))
        if action == "GetAccessKeyLastUsed" and params.get("AccessKeyId") in status:
            return xml(UserName=user, AccessKeyLastUsed={"ServiceName": "N/A", "Region": "N/A"})
        return None

    def identity(kind, attrs):
        if (attrs["user"], attrs["status"]) != (user, status[attrs["id"]]):
            raise RuntimeError("access key lost its user or status")
        return attrs["id"]

    result = query_case(
        key, "iam", "iam", respond, flags=[f"--filter=iam_access_key={active}:{inactive}"],
        expected={"aws_iam_access_key": sorted(status)}, discovery=["ListUsers", "ListAccessKeys"], reads=["ListAccessKeys"])
    result["identity"] = identity
    return result
