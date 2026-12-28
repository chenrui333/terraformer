# SPDX-License-Identifier: Apache-2.0
"""Refresh route tables and their explicit associations, not the implicit main binding."""

import re

from aws_api import ACCOUNT, adoptable, query_case


def case(key):
    tables = ["rtb-0123456789abcdef0", "rtb-0123456789abcdef1"]
    associations = ["rtbassoc-0123456789abcdef0", "rtbassoc-0123456789abcdef1"]

    def association(table, identity, target, state="associated"):
        main = "false" if target else "true"
        return f"""<item><routeTableAssociationId>{identity}</routeTableAssociationId>
          <routeTableId>{table}</routeTableId><main>{main}</main>{target}
          <associationState><state>{state}</state></associationState></item>"""

    def respond(action, params):
        if action != "DescribeRouteTables":
            return None
        token = foreign = ""
        if not params:
            table = tables[0]
            token = "<nextToken>edge</nextToken>"
            # The VPC owner's table, visible to this participant account.
            shared = "rtb-0123456789abcdef2"
            binding = association(shared, "rtbassoc-0123456789abcdef4", "<subnetId>subnet-0123456789abcdef2</subnetId>")
            foreign = f"""<item><routeTableId>{shared}</routeTableId><vpcId>vpc-0123456789abcdef1</vpcId>
              <ownerId>210987654321</ownerId><associationSet>{binding}</associationSet></item>"""
        elif params == {"NextToken": "edge"}:
            table = tables[1]
        elif set(params) == {"RouteTableId.1"} and params["RouteTableId.1"] in tables:
            table = params["RouteTableId.1"]
        elif (params.get("Filter.1.Name") == "association.route-table-association-id"
              and params.get("Filter.1.Value.1") in associations):
            table = tables[associations.index(params["Filter.1.Value.1"])]
        else:
            return None
        static = ""
        if table == tables[0]:
            static = """<item><destinationCidrBlock>0.0.0.0/0</destinationCidrBlock>
              <gatewayId>igw-0123456789abcdef0</gatewayId><state>active</state><origin>CreateRoute</origin></item>"""
            bindings = (association(table, "rtbassoc-0123456789abcdef2", "")
                        + association(table, associations[0], "<subnetId>subnet-0123456789abcdef0</subnetId>")
                        + association(table, "rtbassoc-0123456789abcdef3",
                                      "<subnetId>subnet-0123456789abcdef1</subnetId>", "disassociating"))
        else:
            bindings = association(table, associations[1], "<gatewayId>igw-0123456789abcdef0</gatewayId>")
        return f"""<routeTableSet>{foreign}<item><routeTableId>{table}</routeTableId>
          <vpcId>vpc-0123456789abcdef0</vpcId><ownerId>{ACCOUNT}</ownerId>
          <routeSet><item><destinationCidrBlock>10.0.0.0/16</destinationCidrBlock>
          <gatewayId>local</gatewayId><state>active</state><origin>CreateRouteTable</origin></item>{static}</routeSet>
          <associationSet>{bindings}</associationSet><tagSet/></item></routeTableSet>{token}"""

    def check_hcl(files):
        # route is optional and computed: omitting it still plans clean.
        hcl = " ".join(" ".join(files.values()).split())
        if not re.search(r'\broute (= \[ )?\{[^}]*\bcidr_block = "0\.0\.0\.0/0"[^}]*\bgateway_id = "igw-0123456789abcdef0"', hcl):
            raise RuntimeError("the static default route is missing from the generated configuration")

    result = query_case(
        key, "route_table", "ec2", respond,
        expected={"aws_route_table": tables, "aws_route_table_association": associations},
        discovery=["DescribeRouteTables"], reads=["DescribeRouteTables"],
    )
    result["check_hcl"] = check_hcl
    # The first table is the main one, which its VPC owns.
    return adoptable(result, {"aws_route_table": tables[1:]})
