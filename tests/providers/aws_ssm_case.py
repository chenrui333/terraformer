# SPDX-License-Identifier: Apache-2.0
"""Plain text parameters import with their values. Encrypted ones are never read."""

import re

from aws_api import ACCOUNT, REGION
from aws_json import json_case


def case(key):
    arn = f"arn:aws:ssm:{REGION}:{ACCOUNT}:parameter"
    template, hosts, secret = "/fixture/app/template", "fixture-hosts", "/fixture/app/password"
    image = "/fixture/app/image"
    # The value holds a literal marker, not Terraform interpolation.
    values = {template: "queue=${name}\nregion=%{here}", hosts: "a.example,b.example", image: "ami-0123456789abcdef0"}
    metadata = {
        template: {"Type": "String", "Tier": "Advanced", "DataType": "text", "Description": "Worker template", "AllowedPattern": ".*"},
        hosts: {"Type": "StringList", "Tier": "Standard", "DataType": "text"},
        image: {"Type": "String", "Tier": "Standard", "DataType": "aws:ec2:image"},
        secret: {"Type": "SecureString", "Tier": "Standard", "DataType": "text", "KeyId": "alias/aws/ssm"},
    }
    empty = {
        "ListDocuments": "DocumentIdentifiers", "ListAssociations": "Associations", "DescribeMaintenanceWindows": "WindowIdentities",
        "DescribePatchBaselines": "BaselineIdentities", "DescribePatchGroups": "Mappings", "ListResourceDataSync": "ResourceDataSyncItems",
        "DescribeActivations": "ActivationList",
    }

    def described(name):
        return {"Name": name, "ARN": f"{arn}/{name.lstrip('/')}", "Version": 3, "LastModifiedDate": 1750000000, **metadata[name]}

    def respond(operation, request):
        if operation in empty:
            return {empty[operation]: []}
        if operation == "GetDefaultPatchBaseline":
            return {"OperatingSystem": request["OperatingSystem"]}
        if operation == "GetServiceSetting":
            return {"ServiceSetting": {"SettingId": request["SettingId"], "SettingValue": "fixture", "Status": "Default"}}
        if operation == "DescribeParameters":
            request.pop("MaxResults", None)
            if not request:
                return {"Parameters": [described(secret), described(template)], "NextToken": "page-2"}
            if request == {"NextToken": "page-2"}:
                return {"Parameters": [described(hosts), described(image)]}
            # The provider looks up the metadata of one parameter.
            for name in values:
                if request == {"ParameterFilters": [{"Key": "Name", "Option": "Equals", "Values": [name]}]}:
                    return {"Parameters": [described(name)]}
            return None
        # A request for the encrypted parameter has no answer and fails the case.
        if operation == "GetParameter" and request.get("Name") in values:
            name = request["Name"]
            row = described(name)
            return {"Parameter": {**{field: row[field] for field in ("Name", "ARN", "Type", "Version", "DataType", "LastModifiedDate")}, "Value": values[name]}}
        if operation == "ListTagsForResource" and request.get("ResourceType") == "Parameter" and request.get("ResourceId") in values:
            return {"TagList": [{"Key": "Environment", "Value": "fixture"}] if request["ResourceId"] == template else []}
        return None

    def identity(kind, attrs):
        name = attrs["id"]
        row = metadata[name]
        if (attrs["name"], attrs["type"], attrs["value"], attrs["tier"], attrs["data_type"]) != (name, row["Type"], values[name], row["Tier"], row["DataType"]):
            raise RuntimeError(f"wrong parameter {name}")
        if attrs["key_id"]:
            raise RuntimeError("a plain parameter acquired a key")
        return name

    def check_hcl(files):
        text = "\n".join(files.values())
        if secret in text or "SecureString" in text:
            raise RuntimeError("configured an encrypted parameter")
        if "$${name}" not in text or "%%{here}" not in text or len(re.findall(r"\bvalue\s*=", text)) < len(values):
            raise RuntimeError("lost a parameter value or its literal markers")

    result = json_case(
        key, "ssm", "AmazonSSM", respond, expected={"aws_ssm_parameter": sorted(values)},
        discovery=["DescribeParameters", *empty, "GetDefaultPatchBaseline", "GetServiceSetting"],
        reads=["DescribeParameters", "GetParameter", "ListTagsForResource"],
    )
    result.update(identity=identity, check_hcl=check_hcl, imports={("aws_ssm_parameter", name): name for name in values})
    return result
