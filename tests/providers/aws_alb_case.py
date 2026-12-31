# SPDX-License-Identifier: Apache-2.0
"""An impaired but serving ALB, SNI pages, and static beside ECS-managed targets."""

import json

from aws_api import ACCOUNT, REGION, adoptable, query_case


ECS = "AmazonEC2ContainerServiceV20141113."


def case(key):
    prefix = f"arn:aws:elasticloadbalancing:{REGION}:{ACCOUNT}"
    path = "app/fixture-web/0123456789abcdef"
    lb = f"{prefix}:loadbalancer/{path}"
    listener = f"{prefix}:listener/{path}/1111111111111111"
    target = f"{prefix}:targetgroup/fixture-app/2222222222222222"
    task_target = f"{prefix}:targetgroup/fixture-ecs/3333333333333333"
    controller = f"{prefix}:targetgroup/fixture-controller/4444444444444444"
    rule = f"{prefix}:listener-rule/{path}/1111111111111111/5555555555555555"
    managed_rule = rule[:-1] + "6"
    names = {target: "fixture-app", task_target: "fixture-ecs", controller: "fixture-controller"}
    addresses = {target: "10.0.0.9", task_target: "10.0.1.20"}
    cluster = f"arn:aws:ecs:{REGION}:{ACCOUNT}:cluster/web"
    service = f"arn:aws:ecs:{REGION}:{ACCOUNT}:service/web/api"
    ecs_host = f"ecs.{REGION}.amazonaws.com"
    default = f"arn:aws:acm:{REGION}:{ACCOUNT}:certificate/11111111-2222-3333-4444-555555555555"
    extra = f"arn:aws:acm:{REGION}:{ACCOUNT}:certificate/11111111-2222-3333-4444-666666666666"
    vpc = "vpc-0123456789abcdef0"

    def attributes(values):
        items = "".join(f"<member><Key>{key}</Key><Value>{value}</Value></member>" for key, value in values.items())
        return f"<Attributes>{items}</Attributes>"

    def respond(action, params):
        if action == "DescribeLoadBalancers":
            if not params:
                return f"""<LoadBalancers><member><LoadBalancerArn>{lb[:-1]}0</LoadBalancerArn>
                  <LoadBalancerName>pending</LoadBalancerName><State><Code>provisioning</Code></State></member>
                  </LoadBalancers><NextMarker>web</NextMarker>"""
            if params in ({"Marker": "web"}, {"LoadBalancerArns.member.1": lb}):
                return f"""<LoadBalancers><member><LoadBalancerArn>{lb}</LoadBalancerArn>
                  <LoadBalancerName>fixture-web</LoadBalancerName><Type>application</Type><Scheme>internal</Scheme>
                  <IpAddressType>ipv4</IpAddressType><VpcId>{vpc}</VpcId><State><Code>active_impaired</Code></State>
                  <DNSName>internal-fixture-web-1234567890.{REGION}.elb.amazonaws.com</DNSName>
                  <CanonicalHostedZoneId>Z1H1FL5HABSF5</CanonicalHostedZoneId><AvailabilityZones>
                  <member><ZoneName>{REGION}a</ZoneName><SubnetId>subnet-0123456789abcdef0</SubnetId></member>
                  <member><ZoneName>{REGION}b</ZoneName><SubnetId>subnet-0123456789abcdef1</SubnetId></member>
                  </AvailabilityZones><SecurityGroups><member>sg-0123456789abcdef0</member></SecurityGroups>
                  </member></LoadBalancers>"""
        if action == "DescribeLoadBalancerAttributes" and params == {"LoadBalancerArn": lb}:
            return attributes({
                "access_logs.s3.enabled": "false", "connection_logs.s3.enabled": "false",
                "health_check_logs.s3.enabled": "false", "deletion_protection.enabled": "true",
                "load_balancing.cross_zone.enabled": "true", "idle_timeout.timeout_seconds": "120",
                "client_keep_alive.seconds": "3600", "routing.http.desync_mitigation_mode": "defensive",
                "routing.http.drop_invalid_header_fields.enabled": "true", "routing.http2.enabled": "true",
                "routing.http.xff_header_processing.mode": "append", "routing.http.preserve_host_header.enabled": "false",
                "routing.http.x_amzn_tls_version_and_cipher_suite.enabled": "false", "waf.fail_open.enabled": "false",
                "routing.http.xff_client_port.enabled": "false", "ipv6.deny_all_igw_traffic": "true",
                "zonal_shift.config.enabled": "false",
            })
        if action == "DescribeCapacityReservation" and params == {"LoadBalancerArn": lb}:
            return "<DecreasesRemaining>2</DecreasesRemaining>"
        if action == "DescribeListeners" and params in ({"LoadBalancerArn": lb}, {"ListenerArns.member.1": listener}):
            return f"""<Listeners><member><ListenerArn>{listener}</ListenerArn><LoadBalancerArn>{lb}</LoadBalancerArn>
              <Protocol>HTTPS</Protocol><Port>443</Port><SslPolicy>ELBSecurityPolicy-TLS13-1-2-2021-06</SslPolicy>
              <Certificates><member><CertificateArn>{default}</CertificateArn></member></Certificates>
              <MutualAuthentication><Mode>off</Mode></MutualAuthentication>
              <DefaultActions><member><Type>forward</Type><Order>1</Order><TargetGroupArn>{target}</TargetGroupArn>
              <ForwardConfig><TargetGroups><member><TargetGroupArn>{target}</TargetGroupArn><Weight>1</Weight></member>
              </TargetGroups></ForwardConfig></member></DefaultActions></member></Listeners>"""
        if action == "DescribeListenerAttributes" and params == {"ListenerArn": listener}:
            return attributes({"routing.http.response.server.enabled": "true"})
        if action == "DescribeRules" and params == {"ListenerArn": listener, "PageSize": "400"}:
            return """<Rules><member><IsDefault>true</IsDefault><Priority>default</Priority></member></Rules>
              <NextMarker>paths</NextMarker>"""
        if action == "DescribeRules":
            if params == {"ListenerArn": listener, "PageSize": "400", "Marker": "paths"}:
                selected = [rule, managed_rule]
            elif params == {"RuleArns.member.1": rule}:
                selected = [rule]
            else:
                return None
            rules = "".join(f"""<member><RuleArn>{arn}</RuleArn><Priority>{10 + index}</Priority><IsDefault>false</IsDefault>
              <Conditions><member><Field>path-pattern</Field><PathPatternConfig><Values><member>/private/*</member></Values>
              </PathPatternConfig></member></Conditions><Actions><member><Order>1</Order><Type>fixed-response</Type>
              <FixedResponseConfig><StatusCode>403</StatusCode><ContentType>text/plain</ContentType><MessageBody>Forbidden</MessageBody>
              </FixedResponseConfig></member></Actions></member>""" for index, arn in enumerate(selected))
            return f"<Rules>{rules}</Rules>"
        if action == "DescribeListenerCertificates" and params.get("ListenerArn") == listener:
            if "Marker" not in params:
                return f"""<Certificates><member><CertificateArn>{default}</CertificateArn><IsDefault>true</IsDefault></member>
                  <member><CertificateArn>{default}</CertificateArn><IsDefault>false</IsDefault></member></Certificates>
                  <NextMarker>sni</NextMarker>"""
            if params["Marker"] == "sni":
                return f"<Certificates><member><CertificateArn>{extra}</CertificateArn><IsDefault>false</IsDefault></member></Certificates>"
        if action == "DescribeTargetGroups" and (not params or set(params) == {"TargetGroupArns.member.1"}):
            selected = [params["TargetGroupArns.member.1"]] if params else list(names)
            if not set(selected) <= set(names):
                return None
            groups = "".join(f"""<member><TargetGroupArn>{arn}</TargetGroupArn><TargetGroupName>{names[arn]}</TargetGroupName>
              <Protocol>HTTP</Protocol><Port>8080</Port><ProtocolVersion>HTTP1</ProtocolVersion><VpcId>{vpc}</VpcId>
              <TargetType>ip</TargetType><IpAddressType>ipv4</IpAddressType><LoadBalancerArns><member>{lb}</member></LoadBalancerArns>
              <HealthCheckEnabled>true</HealthCheckEnabled><HealthCheckProtocol>HTTP</HealthCheckProtocol>
              <HealthCheckIntervalSeconds>30</HealthCheckIntervalSeconds><HealthCheckTimeoutSeconds>5</HealthCheckTimeoutSeconds>
              <HealthCheckPort>traffic-port</HealthCheckPort><HealthCheckPath>/health</HealthCheckPath>
              <HealthyThresholdCount>5</HealthyThresholdCount><UnhealthyThresholdCount>2</UnhealthyThresholdCount>
              <Matcher><HttpCode>200</HttpCode></Matcher></member>""" for arn in selected)
            return f"<TargetGroups>{groups}</TargetGroups>"
        if action == "DescribeTargetGroupAttributes" and params.get("TargetGroupArn") in names:
            return attributes({
                "deregistration_delay.timeout_seconds": "120", "stickiness.enabled": "false", "stickiness.type": "lb_cookie",
                "stickiness.lb_cookie.duration_seconds": "86400", "slow_start.duration_seconds": "0",
                "load_balancing.cross_zone.enabled": "use_load_balancer_configuration",
                "load_balancing.algorithm.type": "round_robin", "load_balancing.algorithm.anomaly_mitigation": "off",
                "target_group_health.dns_failover.minimum_healthy_targets.count": "1",
                "target_group_health.dns_failover.minimum_healthy_targets.percentage": "off",
                "target_group_health.unhealthy_state_routing.minimum_healthy_targets.count": "1",
                "target_group_health.unhealthy_state_routing.minimum_healthy_targets.percentage": "off",
            })
        if action == "DescribeTargetHealth" and params.get("TargetGroupArn") in addresses:
            address = addresses[params["TargetGroupArn"]]
            if params.get("Targets.member.1.Id", address) != address:
                return None
            return f"""<TargetHealthDescriptions><member><Target><Id>{address}</Id><Port>8080</Port></Target>
              <TargetHealth><State>healthy</State></TargetHealth></member></TargetHealthDescriptions>"""
        if action == "DescribeTags" and params:
            items = []
            for arn in params.values():
                if arn not in (lb, lb[:-1] + "0", listener, rule, managed_rule, *names):
                    return None
                tag = {controller: "elbv2.k8s.aws/cluster", managed_rule: "ingress.k8s.aws/stack"}.get(arn, "Environment")
                items.append(f"""<member><ResourceArn>{arn}</ResourceArn>
                  <Tags><member><Key>{tag}</Key><Value>fixture</Value></member></Tags></member>""")
            return "<TagDescriptions>" + "".join(items) + "</TagDescriptions>"
        return None

    def ecs(headers, body):
        action, request = headers.get("X-Amz-Target", ""), json.loads(body)
        if action == ECS + "ListClusters" and not request:
            return {"clusterArns": [cluster]}
        if action == ECS + "ListServices" and request == {"cluster": cluster}:
            return {"serviceArns": [service]}
        if action == ECS + "DescribeServices" and request == {"cluster": cluster, "services": [service]}:
            return {"services": [{"serviceArn": service, "clusterArn": cluster, "status": "ACTIVE", "loadBalancers": [
                {"targetGroupArn": task_target, "containerName": "api", "containerPort": 8080}]}]}
        return None

    result = query_case(
        key, "alb", "elasticloadbalancing", respond, extra_hosts=[ecs_host],
        expected={"aws_lb": [lb], "aws_lb_listener": [listener], "aws_lb_listener_certificate": [f"{listener}_{extra}"],
                  "aws_lb_target_group": [target, task_target], "aws_lb_listener_rule": [rule],
                  "aws_lb_target_group_attachment": [f"{target},{addresses[target]},8080"]},
        discovery=["DescribeLoadBalancers", "DescribeTargetGroups", "DescribeRules", "DescribeTargetHealth", "DescribeTags",
                   ECS + "ListClusters", ECS + "ListServices", ECS + "DescribeServices"],
        reads=["DescribeLoadBalancers", "DescribeLoadBalancerAttributes", "DescribeCapacityReservation", "DescribeListeners",
               "DescribeListenerAttributes", "DescribeListenerCertificates", "DescribeTargetGroups", "DescribeTargetGroupAttributes",
               "DescribeTargetHealth", "DescribeTags", "DescribeRules"],
    )
    load_balancing = result["route"]

    def route(method, host, path, query, headers, body):
        if host != ecs_host:
            return load_balancing(method, host, path, query, headers, body)
        if method != "POST" or path != "/" or f"/{REGION}/ecs/aws4_request" not in headers.get("Authorization", ""):
            return None
        data = ecs(headers, body)
        return None if data is None else (200, data, {"Content-Type": "application/x-amz-json-1.1"})

    result["route"] = route

    def scan(action, params):
        return respond(action, params or ({"Marker": "web"} if action == "DescribeLoadBalancers" else params))

    return adoptable(result, {"aws_lb": [lb]},
                     scan=query_case(key, "", "elasticloadbalancing", scan, expected={}, discovery=[], reads=[]))
