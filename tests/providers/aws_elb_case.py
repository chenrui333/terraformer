# SPDX-License-Identifier: Apache-2.0
"""Classic Load Balancers, whose instances register themselves."""

from aws_api import ACCOUNT, REGION, query_case
from aws_xml import items, xml


def case(key):
    web, internal = "fixture-web", "fixture-20240102030405000000000001"
    vpc, group = "vpc-0123456789abcdef0", "sg-0123456789abcdef0"
    subnets = [f"subnet-0123456789abcdef{digit}" for digit in range(2)]
    certificate = f"arn:aws:acm:{REGION}:{ACCOUNT}:certificate/11111111-2222-3333-4444-555555555555"

    def listener(protocol, port, backend, backend_port, ssl=None, policies=()):
        return {"Listener": {"Protocol": protocol, "LoadBalancerPort": port, "InstanceProtocol": backend, "InstancePort": backend_port,
                             "SSLCertificateId": ssl}, "PolicyNames": items("member", *policies)}

    def balancer(name, scheme, listeners, target, instances):
        return {
            "LoadBalancerName": name, "DNSName": f"{name}.example.test", "CanonicalHostedZoneNameID": "Z0123456789EXAMPLE", "Scheme": scheme,
            "ListenerDescriptions": items("member", *listeners), "VPCId": vpc, "Subnets": items("member", *subnets),
            "AvailabilityZones": items("member", f"{REGION}a", f"{REGION}b"), "SecurityGroups": items("member", group),
            "SourceSecurityGroup": {"OwnerAlias": ACCOUNT, "GroupName": "fixture"}, "CreatedTime": "2024-01-02T03:04:05Z",
            "Instances": items("member", *({"InstanceId": node} for node in instances)),
            "HealthCheck": {"Target": target, "Interval": 30, "Timeout": 5, "HealthyThreshold": 10, "UnhealthyThreshold": 2}}

    balancers = {
        web: balancer(web, "internet-facing", [listener("HTTPS", 443, "HTTP", 8080, certificate, ["ELBSecurityPolicy-TLS-1-2-2017-01"]),
                                               listener("HTTP", 80, "HTTP", 8080)], "HTTP:8080/health", ["i-0123456789abcdef0"]),
        internal: balancer(internal, "internal", [listener("TCP", 5432, "TCP", 5432)], "TCP:5432", []),
    }

    def attributes(name):
        log = {"Enabled": True, "S3BucketName": "fixture-logs", "S3BucketPrefix": "web", "EmitInterval": 5} if name == web else {"Enabled": False}
        return {"CrossZoneLoadBalancing": {"Enabled": name == web}, "AccessLog": log, "ConnectionDraining": {"Enabled": name == web, "Timeout": 300},
                "ConnectionSettings": {"IdleTimeout": 60},
                "AdditionalAttributes": items("member", {"Key": "elb.http.desyncmitigationmode", "Value": "defensive"})}

    def respond(action, params):
        name = params.get("LoadBalancerNames.member.1") or params.get("LoadBalancerName")
        if action == "DescribeLoadBalancers":
            if params in ({}, {"Marker": "page-2"}):
                row = balancers[internal if params else web]
                return xml(LoadBalancerDescriptions=items("member", row), NextMarker=None if params else "page-2")
            if name in balancers:
                return xml(LoadBalancerDescriptions=items("member", balancers[name]))
        if action == "DescribeLoadBalancerAttributes" and name in balancers:
            return xml(LoadBalancerAttributes=attributes(name))
        if action == "DescribeTags" and name in balancers:
            return xml(TagDescriptions=items("member", {"LoadBalancerName": name, "Tags": items("member", {"Key": "Environment", "Value": "fixture"})}))
        return None

    def security_groups(action, params):
        if action == "DescribeSecurityGroups" and {group, "fixture"} & set(params.values()):
            return xml(securityGroupInfo=items("item", {"groupId": group, "groupName": "fixture", "ownerId": ACCOUNT, "vpcId": vpc, "groupDescription": "Fixture"}))
        return None

    def identity(kind, attrs):
        ports = sorted((entry["lb_port"], entry["lb_protocol"].upper(), entry["ssl_certificate_id"]) for entry in attrs["listener"])
        wanted = {web: [(80, "HTTP", ""), (443, "HTTPS", certificate)], internal: [(5432, "TCP", "")]}[attrs["id"]]
        if ports != wanted or attrs["internal"] != (attrs["id"] == internal) or attrs["health_check"][0]["target"] != (
                "HTTP:8080/health" if attrs["id"] == web else "TCP:5432"):
            raise RuntimeError("load balancer lost its listeners, scheme or health check")
        return attrs["id"]

    def check_hcl(files):
        if "i-0123456789abcdef0" in "\n".join(files.values()):
            raise RuntimeError("configured an instance that registers itself")

    result = query_case(key, "elb", "elasticloadbalancing", respond, version="2012-06-01", expected={"aws_elb": sorted(balancers)},
                        discovery=["DescribeLoadBalancers"], reads=["DescribeLoadBalancers", "DescribeLoadBalancerAttributes", "DescribeTags"])
    network = query_case(key, "", "ec2", security_groups, expected={}, discovery=[], reads=[])
    route = result["route"]
    result["hosts"].append(f"ec2.{REGION}.amazonaws.com")
    result["route"] = lambda method, host, *rest: (network["route"] if host.startswith("ec2.") else route)(method, host, *rest)
    result.update(identity=identity, check_hcl=check_hcl)
    return result
