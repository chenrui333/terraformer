# SPDX-License-Identifier: Apache-2.0
"""Owned standard shares and active resource and principal associations."""

import json

from aws_api import ACCOUNT, REGION, api_case


def case(key):
    share = f"arn:aws:ram:{REGION}:{ACCOUNT}:resource-share/12345678-1234-1234-1234-123456789012"
    principal = "210987654321"
    resource = f"arn:aws:ec2:{REGION}:{ACCOUNT}:subnet/subnet-0123456789abcdef0"
    permission = "arn:aws:ram::aws:permission/AWSRAMDefaultPermissionSubnet"
    active = {"resourceShareArn": share, "owningAccountId": ACCOUNT, "name": "fixture", "status": "ACTIVE",
              "allowExternalPrincipals": True, "featureSet": "STANDARD", "tags": [{"key": "Name", "value": "fixture"}]}
    shares, associations, permissions = "/getresourceshares", "/getresourceshareassociations", "/listresourcesharepermissions"
    entities = {"RESOURCE": ("resourceArn", resource), "PRINCIPAL": ("principal", principal)}

    def operation(path, body):
        if path == associations:
            return f'{path}:{json.loads(body)["associationType"]}'
        return path

    def handle(method, host, path, query, body):
        if method != "POST" or query:
            return None
        data = json.loads(body)
        if path == shares:
            scoped = {"resourceOwner": "SELF", "resourceShareStatus": "ACTIVE"}
            if data == scoped:
                return 200, {"resourceShares": [{**active, "resourceShareArn": share + "1", "featureSet": "CREATED_FROM_POLICY"},
                                                {**active, "resourceShareArn": share + "2", "owningAccountId": principal}],
                             "nextToken": "second"}
            if data in ({**scoped, "nextToken": "second"}, {"resourceOwner": "SELF", "resourceShareArns": [share]}):
                return 200, {"resourceShares": [active]}
        if path == permissions and data == {"resourceShareArn": share}:
            return 200, {"permissions": [{"arn": permission, "resourceType": "ec2:Subnet", "version": "1"}]}
        if path == associations and data.get("associationType") in entities:
            typ = data["associationType"]
            field, entity = entities[typ]
            base = {"associationType": typ, "resourceShareArns": [share]}
            association = {"resourceShareArn": share, "associationType": typ, "associatedEntity": entity, "status": "ASSOCIATED"}
            scoped = {**base, "associationStatus": "ASSOCIATED"}
            if data == scoped:
                other = ACCOUNT if typ == "PRINCIPAL" else resource.replace(ACCOUNT, principal)
                return 200, {"resourceShareAssociations": [{**association, "associatedEntity": other},
                                                          {**association, "status": "DISASSOCIATING", "associatedEntity": entity + "1"}],
                             "nextToken": "second"}
            if data in ({**scoped, "nextToken": "second"}, {**base, field: entity}):
                return 200, {"resourceShareAssociations": [association]}
        return None

    def identity(kind, attrs):
        if kind == "aws_ram_resource_share":
            if attrs["permission_arns"] != [permission] or not attrs["allow_external_principals"]:
                raise RuntimeError("lost share permissions")
        elif attrs["resource_share_arn"] != share or (attrs.get("resource_arn") or attrs.get("principal")) != attrs["id"].split(",")[1]:
            raise RuntimeError("lost share association")
        return attrs["id"]

    discovery = [shares, *(f"{associations}:{typ}" for typ in entities)]
    result = api_case(key, "ram", "ram", handle, discovery=discovery, reads=[*discovery, permissions],
                      expected={"aws_ram_resource_share": [share], "aws_ram_resource_association": [f"{share},{resource}"],
                                "aws_ram_principal_association": [f"{share},{principal}"]})
    result.update(identity=identity, operation=operation)
    return result
