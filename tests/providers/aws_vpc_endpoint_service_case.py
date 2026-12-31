# SPDX-License-Identifier: Apache-2.0
"""Provider-side PrivateLink inventory and the notifications this account owns."""

from aws_api import ACCOUNT, REGION, adoptable, query_case


def case(key):
    services = ["vpce-svc-0123456789abcdef0", "vpce-svc-0123456789abcdef1"]

    notification = "aws_vpc_endpoint_connection_notification"
    endpoint, foreign, requester = (f"vpce-0123456789abcdef{n}" for n in range(3))
    foreign_service = "vpce-svc-0123456789abcdef9"
    # Notification ID: parent element, parent ID and events. The first page
    # holds only notifications that this account does not own.
    excluded = {"vpce-nfn-0123456789abcdef7": ("serviceId", foreign_service, ["Accept"]),
                "vpce-nfn-0123456789abcdef8": ("vpcEndpointId", foreign, ["Accept"]),
                "vpce-nfn-0123456789abcdef9": ("vpcEndpointId", requester, ["Accept"])}
    owned = {"vpce-nfn-0123456789abcdef0": ("serviceId", services[0], ["Accept", "Connect", "Delete", "Reject"]),
             "vpce-nfn-0123456789abcdef1": ("vpcEndpointId", endpoint, ["Accept", "Reject"])}
    topic = f"arn:aws:sns:{REGION}:210987654321:privatelink-alerts"

    def notify(entries):
        items = "".join(f"""<item><connectionNotificationId>{identity}</connectionNotificationId><{field}>{parent}</{field}>
          <connectionNotificationType>Topic</connectionNotificationType><connectionNotificationArn>{topic}</connectionNotificationArn>
          <connectionEvents>{"".join(f"<item>{event}</item>" for event in events)}</connectionEvents>
          <connectionNotificationState>Enabled</connectionNotificationState></item>""" for identity, (field, parent, events) in entries.items())
        return f"<connectionNotificationSet>{items}</connectionNotificationSet>"

    def consumer(identity, owner, managed, state):
        return f"""<item><vpcEndpointId>{identity}</vpcEndpointId><ownerId>{owner}</ownerId><state>{state}</state>
          <requesterManaged>{managed}</requesterManaged></item>"""

    def filtered(name, values):
        return {"Filter.1.Name": name, **{f"Filter.1.Value.{n}": value for n, value in enumerate(sorted(values), 1)}}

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
          <availabilityZoneSet><item>{REGION}a</item></availabilityZoneSet><tagSet/></item>"""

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
            elif params == filtered("service-id", [services[0], foreign_service]):
                data = configuration(services[0], False)
            elif set(params) == {"ServiceId.1"} and params["ServiceId.1"] in services:
                data = configuration(params["ServiceId.1"], params["ServiceId.1"] == services[1])
            else:
                return None
            return f"<serviceConfigurationSet>{data}</serviceConfigurationSet>{token}"
        if action == "DescribeVpcEndpointServicePermissions" and params.get("ServiceId") in services:
            return """<allowedPrincipals><item><principalType>Account</principalType>
              <principal>arn:aws:iam::210987654321:root</principal></item></allowedPrincipals>"""
        if action == "DescribeVpcEndpointConnectionNotifications":
            if not params:
                return notify(excluded) + "<nextToken>owned</nextToken>"
            if params == {"NextToken": "owned"}:
                return notify(owned)
            if set(params) == {"ConnectionNotificationId"} and params["ConnectionNotificationId"] in owned:
                return notify({params["ConnectionNotificationId"]: owned[params["ConnectionNotificationId"]]})
        if action == "DescribeVpcEndpoints":
            scope = filtered("vpc-endpoint-id", [endpoint, foreign, requester])
            if params == scope:
                return f"""<vpcEndpointSet>{consumer(foreign, "210987654321", "false", "available")}
                  {consumer(requester, ACCOUNT, "true", "available")}</vpcEndpointSet><nextToken>owned</nextToken>"""
            if params == {**scope, "NextToken": "owned"}:
                return f"""<vpcEndpointSet>{consumer(endpoint, ACCOUNT, "false", "pendingAcceptance")}</vpcEndpointSet>"""
        return None

    def identity(kind, attrs):
        if kind == notification:
            field, parent, events = owned[attrs["id"]]
            parents = {"serviceId": attrs.get("vpc_endpoint_service_id") or "", "vpcEndpointId": attrs.get("vpc_endpoint_id") or ""}
            if parents != {"serviceId": "", "vpcEndpointId": "", field: parent}:
                raise RuntimeError("wrong notification parent")
            if sorted(attrs["connection_events"]) != events or attrs["connection_notification_arn"] != topic:
                raise RuntimeError("wrong notification events or topic")
        return attrs["id"]

    def check_hcl(files):
        # allowed_principals is optional and computed: omitting it still plans clean.
        hcl = " ".join(" ".join(files.values()).split())
        if hcl.count('allowed_principals = [ "arn:aws:iam::210987654321:root"') != len(services):
            raise RuntimeError("allowed_principals is missing from the generated configuration")
        # The provider accepts exactly one parent, so an empty one is an error.
        if hcl.count(" vpc_endpoint_service_id = ") != 1 or hcl.count(" vpc_endpoint_id = ") != 1:
            raise RuntimeError("a notification must name one service or endpoint")

    result = query_case(
        key, "vpc_endpoint_service", "ec2", respond,
        expected={"aws_vpc_endpoint_service": services, notification: sorted(owned)},
        discovery=["DescribeVpcEndpointServiceConfigurations", "DescribeVpcEndpointConnectionNotifications", "DescribeVpcEndpoints"],
        reads=["DescribeVpcEndpointServiceConfigurations", "DescribeVpcEndpointServicePermissions",
               "DescribeVpcEndpointConnectionNotifications"],
    )
    result.update(identity=identity, check_hcl=check_hcl, imports={(notification, key): key for key in owned})

    def scan(action, params):
        return respond(action, params) if params else (
            f"<serviceConfigurationSet>{configuration(services[0], False)}{configuration(services[1], True)}</serviceConfigurationSet>")

    return adoptable(result, {"aws_vpc_endpoint_service": services},
                     scan=query_case(key, "", "ec2", scan, expected={}, discovery=[], reads=[]))
