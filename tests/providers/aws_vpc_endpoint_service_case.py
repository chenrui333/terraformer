# SPDX-License-Identifier: Apache-2.0
"""Provider-side PrivateLink inventory, not the consumer's service catalog."""

from aws_api import ACCOUNT, REGION, query_case


def case(key):
    services = ["vpce-svc-0123456789abcdef0", "vpce-svc-0123456789abcdef1"]

    def configuration(identity, gateway):
        kind = "GatewayLoadBalancer" if gateway else "Interface"
        field = "gatewayLoadBalancerArnSet" if gateway else "networkLoadBalancerArnSet"
        lb = "gwy" if gateway else "net"
        arn = f"arn:aws:elasticloadbalancing:{REGION}:{ACCOUNT}:loadbalancer/{lb}/private/0123456789abcdef"
        return f"""<item><serviceId>{identity}</serviceId><serviceState>Available</serviceState>
          <serviceType><item><serviceType>{kind}</serviceType></item></serviceType>
          <serviceName>com.amazonaws.vpce.{REGION}.{identity}</serviceName>
          <acceptanceRequired>{str(not gateway).lower()}</acceptanceRequired><managesVpcEndpoints>false</managesVpcEndpoints>
          <{field}><item>{arn}</item></{field}><supportedIpAddressTypeSet><item>ipv4</item></supportedIpAddressTypeSet>
          <availabilityZoneSet><item>{REGION}a</item></availabilityZoneSet></item>"""

    def respond(action, params):
        if action == "DescribeVpcEndpointServiceConfigurations":
            token = ""
            if not params:
                data = configuration(services[0], False) + """<item><serviceId>vpce-svc-0123456789abcdef2</serviceId>
                  <serviceState>Deleting</serviceState><acceptanceRequired>true</acceptanceRequired>
                  <networkLoadBalancerArnSet><item>unavailable</item></networkLoadBalancerArnSet></item>"""
                token = "<nextToken>gateway</nextToken>"
            elif params == {"NextToken": "gateway"}:
                data = configuration(services[1], True)
            elif set(params) == {"ServiceId.1"} and params["ServiceId.1"] in services:
                data = configuration(params["ServiceId.1"], params["ServiceId.1"] == services[1])
            else:
                return None
            return f"<serviceConfigurationSet>{data}</serviceConfigurationSet>{token}"
        if action == "DescribeVpcEndpointServicePermissions" and params.get("ServiceId") in services:
            return """<allowedPrincipals><item><principalType>Account</principalType>
              <principal>arn:aws:iam::210987654321:root</principal></item></allowedPrincipals>"""
        return None

    def check_hcl(files):
        # allowed_principals is optional and computed: omitting it still plans clean.
        hcl = " ".join(" ".join(files.values()).split())
        if hcl.count('allowed_principals = [ "arn:aws:iam::210987654321:root"') != len(services):
            raise RuntimeError("allowed_principals is missing from the generated configuration")

    result = query_case(
        key, "vpc_endpoint_service", "ec2", respond, expected={"aws_vpc_endpoint_service": services},
        discovery=["DescribeVpcEndpointServiceConfigurations"],
        reads=["DescribeVpcEndpointServiceConfigurations", "DescribeVpcEndpointServicePermissions"],
    )
    result["check_hcl"] = check_hcl
    return result
