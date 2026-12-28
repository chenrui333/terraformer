# SPDX-License-Identifier: Apache-2.0
"""Customer-owned gateway endpoint, with the route table and policy managed inline."""

from aws_api import ACCOUNT, REGION, adoptable, query_case


def case(key):
    endpoint = "vpce-0123456789abcdef0"
    service = f"com.amazonaws.{REGION}.s3"
    policy = ('{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Principal":"*","Action":"s3:GetObject","Resource":"*",'
              '"Condition":{"StringEquals":{"s3:ExistingObjectTag/team":"${aws:PrincipalTag/team}"}}}]}')

    def respond(action, params):
        if action == "DescribeVpcEndpoints":
            if not params:
                return """<vpcEndpointSet><item><vpcEndpointId>vpce-0123456789abcdef1</vpcEndpointId>
                  <requesterManaged>true</requesterManaged><state>available</state></item>
                  <item><vpcEndpointId>vpce-0123456789abcdef2</vpcEndpointId><state>pendingAcceptance</state></item>
                  </vpcEndpointSet><nextToken>owned</nextToken>"""
            if params in ({"NextToken": "owned"}, {"VpcEndpointId.1": endpoint}):
                return f"""<vpcEndpointSet><item><vpcEndpointId>{endpoint}</vpcEndpointId>
                  <vpcId>vpc-0123456789abcdef0</vpcId><ownerId>{ACCOUNT}</ownerId>
                  <vpcEndpointType>Gateway</vpcEndpointType><serviceName>{service}</serviceName>
                  <state>available</state><requesterManaged>false</requesterManaged>
                  <serviceRegion>{REGION}</serviceRegion><ipAddressType>ipv4</ipAddressType>
                  <policyDocument>{policy}</policyDocument><privateDnsEnabled>false</privateDnsEnabled>
                  <routeTableIdSet><item>rtb-0123456789abcdef0</item></routeTableIdSet><tagSet/></item></vpcEndpointSet>"""
        if action == "DescribePrefixLists" and params == {"Filter.1.Name": "prefix-list-name", "Filter.1.Value.1": service}:
            return f"""<prefixListSet><item><prefixListId>pl-01234567</prefixListId>
              <prefixListName>{service}</prefixListName><cidrSet><item>192.0.2.0/24</item></cidrSet></item></prefixListSet>"""
        return None

    def check_hcl(files):
        # route_table_ids is optional and computed: omitting it still plans clean.
        if 'route_table_ids = [ "rtb-0123456789abcdef0"' not in " ".join(" ".join(files.values()).split()):
            raise RuntimeError("route_table_ids is missing from the generated configuration")

    result = query_case(
        key, "vpc_endpoint", "ec2", respond, expected={"aws_vpc_endpoint": [endpoint]},
        discovery=["DescribeVpcEndpoints"], reads=["DescribeVpcEndpoints", "DescribePrefixLists"],
    )
    result["check_hcl"] = check_hcl
    return adoptable(result, {"aws_vpc_endpoint": [endpoint]})
