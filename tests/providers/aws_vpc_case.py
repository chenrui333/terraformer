# SPDX-License-Identifier: Apache-2.0

from aws_api import ACCOUNT, adoptable, query_case


def case(key):
    ids = ["vpc-0123456789abcdef0", "vpc-0123456789abcdef1"]
    attributes = {"enableDnsSupport": "true", "enableDnsHostnames": "true",
                  "enableNetworkAddressUsageMetrics": "false"}
    # The provider resolves these defaults by a pair of unordered EC2 filters.
    defaults = {
        "DescribeNetworkAcls": ("default", "true", "networkAclSet", "networkAclId", "acl"),
        "DescribeRouteTables": ("association.main", "true", "routeTableSet", "routeTableId", "rtb"),
        "DescribeSecurityGroups": ("group-name", "default", "securityGroupInfo", "groupId", "sg"),
    }

    def respond(action, params):
        if action == "DescribeVpcs":
            token = ""
            if not params:
                vpc = ids[0]
                token = "<nextToken>vpcs-2</nextToken>"
            elif params == {"NextToken": "vpcs-2"}:
                vpc = ids[1]
            elif set(params) == {"VpcId.1"} and params["VpcId.1"] in ids:
                vpc = params["VpcId.1"]
            else:
                return None
            return f"""<vpcSet><item><vpcId>{vpc}</vpcId><state>available</state>
              <cidrBlock>10.{ids.index(vpc)}.0.0/16</cidrBlock><dhcpOptionsId>dopt-0123456789abcdef0</dhcpOptionsId>
              <ownerId>{ACCOUNT}</ownerId><instanceTenancy>default</instanceTenancy><isDefault>false</isDefault>
              <tagSet><item><key>Name</key><value>fixture</value></item></tagSet></item></vpcSet>{token}"""
        if action == "DescribeVpcAttribute":
            vpc, attr = params.get("VpcId"), params.get("Attribute")
            if vpc in ids and attr in attributes:
                return f"<vpcId>{vpc}</vpcId><{attr}><value>{attributes[attr]}</value></{attr}>"
        if action in defaults:
            field, value, collection, id_key, prefix = defaults[action]
            filters = {params.get(f"Filter.{i}.Name"): params.get(f"Filter.{i}.Value.1") for i in (1, 2)}
            vpc = filters.get("vpc-id")
            if vpc in ids and filters.get(field) == value:
                return (f"<{collection}><item><vpcId>{vpc}</vpcId>"
                        f"<{id_key}>{prefix}-{vpc[4:]}</{id_key}></item></{collection}>")
        return None

    return adoptable(query_case(
        key, "vpc", "ec2", respond, expected={"aws_vpc": ids},
        discovery=["DescribeVpcs"], reads=["DescribeVpcs", "DescribeVpcAttribute", *defaults],
    ), {"aws_vpc": ids})
