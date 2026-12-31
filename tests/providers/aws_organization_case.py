# SPDX-License-Identifier: Apache-2.0
"""An organization with nested units, a closed account and an AWS policy that nobody can manage."""

import json

from aws_api import ACCOUNT
from aws_json import json_case


def case(key):
    prefix = f"arn:aws:organizations::{ACCOUNT}:"
    organization, root, unit, nested = "o-fixture0001", "r-ab12", "ou-ab12-11111111", "ou-ab12-22222222"
    member, closed = "210987654321", "310987654321"
    guard, full = "p-fixture001", "p-FullAWSAccess"
    content = json.dumps({"Version": "2012-10-17", "Statement": [{
        "Effect": "Deny", "Action": "iam:*", "Resource": "*", "Condition": {"StringNotLike": {"aws:PrincipalArn": "arn:aws:iam::*:role/${aws:PrincipalTag/team}"}}}]})

    def account(number, name, state="ACTIVE"):
        return {"Id": number, "Name": name, "Arn": f"{prefix}account/{organization}/{number}", "Email": f"{name}@example.com", "State": state,
                "Status": "SUSPENDED" if state == "CLOSED" else state, "JoinedMethod": "CREATED", "JoinedTimestamp": 1700000000}

    accounts = {ACCOUNT: account(ACCOUNT, "management"), member: account(member, "workload"), closed: account(closed, "retired", "CLOSED")}
    units = {unit: ("Workloads", root), nested: ("Production", unit)}
    parents = {ACCOUNT: root, closed: root, member: nested, **{name: parent for name, (_, parent) in units.items()}}
    roots = [{"Id": root, "Name": "Root", "Arn": f"{prefix}root/{organization}/{root}",
              "PolicyTypes": [{"Type": "SERVICE_CONTROL_POLICY", "Status": "ENABLED"}]}]
    policies = {
        full: {"Id": full, "Name": "FullAWSAccess", "Arn": f"arn:aws:organizations::aws:policy/service_control_policy/{full}", "AwsManaged": True},
        guard: {"Id": guard, "Name": "fixture-guard", "Arn": f"{prefix}policy/{organization}/service_control_policy/{guard}",
                "Description": "Keep the roles", "AwsManaged": False},
    }
    for policy in policies.values():
        policy["Type"] = "SERVICE_CONTROL_POLICY"

    def unit_row(name):
        return {"Id": name, "Name": units[name][0], "Arn": f"{prefix}ou/{organization}/{name}"}

    entities = {root: ("ROOT", roots[0]), **{name: ("ORGANIZATIONAL_UNIT", unit_row(name)) for name in units},
                **{number: ("ACCOUNT", row) for number, row in accounts.items()}}
    # Each root, unit and account always has at least one of these policies.
    targets = {full: [*entities], guard: [unit, member]}

    def target_row(name):
        kind, row = entities[name]
        return {"TargetId": name, "Type": kind, "Name": row["Name"], "Arn": row["Arn"]}

    def respond(operation, request):
        request = {name: value for name, value in request.items() if value is not None}
        token = request.pop("NextToken", None)
        request.pop("MaxResults", None)
        if operation == "DescribeOrganization" and not request:
            return {"Organization": {"Id": organization, "Arn": f"{prefix}organization/{organization}", "FeatureSet": "ALL",
                                     "MasterAccountArn": accounts[ACCOUNT]["Arn"], "MasterAccountEmail": accounts[ACCOUNT]["Email"], "MasterAccountId": ACCOUNT}}
        if operation == "ListRoots" and not request:
            return {"Roots": roots}
        if operation == "ListAccounts" and not request:
            return {"Accounts": list(accounts.values())}
        if operation == "ListAWSServiceAccessForOrganization" and not request:
            return {"EnabledServicePrincipals": [{"ServicePrincipal": "sso.amazonaws.com", "DateEnabled": 1700000000}]}
        parent = request.get("ParentId")
        if operation == "ListAccountsForParent" and set(request) == {"ParentId"} and parent in (root, *units):
            # The first page of the root has only the closed account.
            if parent == root and token is None:
                return {"Accounts": [accounts[closed]], "NextToken": "page-2"}
            return {"Accounts": [row for number, row in accounts.items() if parents[number] == parent and number != closed]}
        if operation == "ListOrganizationalUnitsForParent" and set(request) == {"ParentId"} and parent in (root, *units):
            return {"OrganizationalUnits": [unit_row(name) for name in units if parents[name] == parent]}
        if operation == "ListParents" and set(request) == {"ChildId"} and request["ChildId"] in parents:
            above = parents[request["ChildId"]]
            return {"Parents": [{"Id": above, "Type": "ROOT" if above == root else "ORGANIZATIONAL_UNIT"}]}
        if operation == "DescribeAccount" and request.get("AccountId") in accounts:
            return {"Account": accounts[request["AccountId"]]}
        if operation == "DescribeOrganizationalUnit" and request.get("OrganizationalUnitId") in units:
            return {"OrganizationalUnit": unit_row(request["OrganizationalUnitId"])}
        if operation == "ListPolicies" and request == {"Filter": "SERVICE_CONTROL_POLICY"}:
            return {"Policies": list(policies.values())}
        if operation == "ListTargetsForPolicy" and request.get("PolicyId") in targets:
            return {"Targets": [target_row(name) for name in targets[request["PolicyId"]]]}
        if operation == "DescribePolicy" and request == {"PolicyId": guard}:
            return {"Policy": {"PolicySummary": policies[guard], "Content": content}}
        if operation == "ListTagsForResource" and request.get("ResourceId") in (*accounts, *units, guard):
            return {"Tags": [{"Key": "Environment", "Value": "fixture"}]}
        return None

    def identity(kind, attrs):
        name = attrs["id"]
        if kind == "aws_organizations_organization":
            if (attrs["feature_set"], attrs["enabled_policy_types"], attrs["aws_service_access_principals"]) != ("ALL", ["SERVICE_CONTROL_POLICY"], ["sso.amazonaws.com"]):
                raise RuntimeError("organization lost its features")
        elif kind == "aws_organizations_account":
            if (attrs["name"], attrs["email"], attrs["parent_id"]) != (accounts[name]["Name"], accounts[name]["Email"], parents[name]):
                raise RuntimeError("wrong account name, address or parent")
        elif kind == "aws_organizations_organizational_unit":
            if (attrs["name"], attrs["parent_id"]) != units[name]:
                raise RuntimeError("wrong unit name or parent")
        elif kind == "aws_organizations_policy":
            if json.loads(attrs["content"]) != json.loads(content) or attrs["type"] != "SERVICE_CONTROL_POLICY":
                raise RuntimeError("wrong policy document")
        elif name != f'{attrs["target_id"]}:{attrs["policy_id"]}':
            raise RuntimeError("wrong policy attachment")
        return name

    # Organizations has one endpoint, in us-east-1.
    fixture = json_case(
        key, "organizations", "AWSOrganizationsV20161128", respond, resource="organization", region="us-east-1",
        expected={
            "aws_organizations_organization": [organization], "aws_organizations_account": sorted([ACCOUNT, member]),
            "aws_organizations_organizational_unit": sorted(units), "aws_organizations_policy": [guard],
            "aws_organizations_policy_attachment": sorted(f"{target}:{policy}" for policy, names in targets.items() for target in names)},
        discovery=["ListRoots", "DescribeOrganization", "ListAccountsForParent", "ListOrganizationalUnitsForParent", "ListPolicies", "ListTargetsForPolicy"],
        reads=["DescribeOrganization", "DescribeAccount", "DescribeOrganizationalUnit", "DescribePolicy", "ListTargetsForPolicy", "ListParents"])
    fixture["identity"] = identity
    return fixture
