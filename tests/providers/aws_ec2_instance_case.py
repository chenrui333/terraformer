# SPDX-License-Identifier: Apache-2.0
"""Instances whose attributes repeat each other in ways the provider rejects.

EC2 describes each network, placement and template setting once. The provider
reads several of them into two arguments that may not be configured together.
"""

import re
from base64 import b64encode

from aws_api import ACCOUNT, REGION, XML, query_case, unchanged_after
from aws_xml import items, xml


def case(key):
    web, public, cluster, appliance, router, idle, roaming, pinned, orphan = nodes = [f"i-0123456789abcdef{digit}" for digit in range(9)]
    vpc, default_vpc = "vpc-0123456789abcdef0", "vpc-0123456789abcdef1"
    template = {"id": "lt-0123456789abcdef0", "version": "3"}
    request = "sir-abcdefgh"
    kms = f"arn:aws:kms:{REGION}:{ACCOUNT}:key/c780d554-9980-4c7a-8ebd-39b3765d2baf"
    # The provider must not read the shell variable as an expression.
    script = b64encode(b"#!/bin/sh\necho ${HOSTNAME} ready\n").decode()
    kinds = {**dict.fromkeys(nodes, "m7g.large"), public: "t3.micro", cluster: "c7i.large"}

    def volume(index, data=False):
        return f"vol-0123456789abcde{'a' if data else 'f'}{index}"

    disks = {volume(index): {"size": 30, "volumeType": "gp3", "iops": 3000, "throughput": 125} for index in range(len(nodes))}
    data = volume(0, data=True)
    disks[data] = {"size": 100, "volumeType": "io2", "iops": 5000}
    disks[volume(1, data=True)] = {"size": 50, "volumeType": "gp3", "iops": 3000, "throughput": 125}

    def groups(index):
        return items("item", {"groupId": f"sg-0123456789abcdef{index}", "groupName": f"fixture-{index}"})

    def interface(index, *, device=0, created=False, check=True, association=None, ipv6=None, second=None):
        """created marks an interface that existed before the instance."""
        addresses = [f"10.0.{device}.{10 + index}", *([second] if second else [])]
        return {
            "networkInterfaceId": f"eni-0123456789abcde{device}{index}", "subnetId": f"subnet-0123456789abcdef{device}", "vpcId": vpc,
            "ownerId": ACCOUNT, "status": "in-use", "sourceDestCheck": check, "privateIpAddress": addresses[0], "interfaceType": "interface",
            "groupSet": groups(index), "association": association,
            "attachment": {"attachmentId": f"eni-attach-0123456789abcde{device}{index}", "deviceIndex": device, "networkCardIndex": 0,
                           "status": "attached", "deleteOnTermination": not created},
            "ipv6AddressesSet": items("item", {"ipv6Address": ipv6, "isPrimaryIpv6": False}) if ipv6 else [],
            "privateIpAddressesSet": items("item", *({"privateIpAddress": address, "primary": address == addresses[0]} for address in addresses))}

    def on_host(host, affinity):
        return {"availabilityZone": f"{REGION}a", "groupName": "", "tenancy": "host", "hostId": f"h-0123456789abcdef{host}", "affinity": affinity}

    def instance(index, interfaces, state="running", volumes=None, **fields):
        primary = interfaces[0]
        attached = volumes or [volume(index)]
        return {
            "instanceId": nodes[index], "imageId": "ami-0123456789abcdef0", "instanceState": {"code": 16 if state == "running" else 80, "name": state},
            "instanceType": kinds[nodes[index]], "privateDnsName": f"ip-10-0-0-{10 + index}.example.test",
            "privateIpAddress": primary["privateIpAddress"], "subnetId": primary["subnetId"], "vpcId": vpc, "keyName": "fixture",
            "launchTime": "2024-01-02T03:04:05.000Z", "architecture": "arm64", "rootDeviceType": "ebs", "rootDeviceName": "/dev/xvda",
            "ebsOptimized": True, "sourceDestCheck": primary["sourceDestCheck"], "monitoring": {"state": "disabled"},
            "virtualizationType": "hvm", "enaSupport": True,
            "placement": {"availabilityZone": f"{REGION}a", "groupName": "", "tenancy": "default"},
            "cpuOptions": {"coreCount": 2, "threadsPerCore": 1}, "hibernationOptions": {"configured": False}, "enclaveOptions": {"enabled": False},
            "maintenanceOptions": {"autoRecovery": "default"},
            "metadataOptions": {"state": "applied", "httpTokens": "required", "httpPutResponseHopLimit": 2, "httpEndpoint": "enabled",
                                "httpProtocolIpv6": "disabled", "instanceMetadataTags": "disabled"},
            "privateDnsNameOptions": {"hostnameType": "ip-name", "enableResourceNameDnsARecord": False, "enableResourceNameDnsAAAARecord": False},
            "capacityReservationSpecification": {"capacityReservationPreference": "open"},
            "iamInstanceProfile": {"arn": f"arn:aws:iam::{ACCOUNT}:instance-profile/fixture-web", "id": "AIPAEXAMPLE0123456789"},
            "groupSet": groups(index), "tagSet": items("item", {"key": "Name", "value": f"fixture-{index}"}),
            "blockDeviceMapping": items("item", *({
                "deviceName": "/dev/xvda" if identity == volume(index) else "/dev/sdf" if identity == data else "/dev/sdg",
                "ebs": {"volumeId": identity, "status": "attached", "deleteOnTermination": identity == volume(index)}} for identity in attached)),
            "networkInterfaceSet": items("item", *interfaces), **fields}

    address = {"publicIp": "198.51.100.7", "ipOwnerId": "amazon", "publicDnsName": "ec2-198-51-100-7.example.test"}
    instances = {
        web: instance(0, [interface(0, association=address)], volumes=[volume(0), data], ipAddress=address["publicIp"], dnsName=address["publicDnsName"]),
        # A Spot instance from a launch template, in the default VPC.
        public: instance(1, [interface(1, association=address)], vpcId=default_vpc, ipAddress=address["publicIp"], dnsName=address["publicDnsName"],
                         instanceLifecycle="spot", spotInstanceRequestId=request),
        cluster: instance(2, [interface(2, ipv6="2001:db8::12", second="10.0.0.120")], ipv6Address="2001:db8::12",
                          placement={"availabilityZone": f"{REGION}a", "groupName": "fixture-rack", "groupId": "pg-0123456789abcdef0", "tenancy": "default"}),
        appliance: instance(3, [interface(3, created=True), interface(3, device=1, created=True)]),
        router: instance(4, [interface(4, created=True, check=False)]),
        idle: instance(5, [interface(5)], state="stopped"),
        roaming: instance(6, [interface(6)], placement=on_host(6, "default")),
        pinned: instance(7, [interface(7)], placement=on_host(7, "host")),
        # Its template still exists, but not the version that it was started from.
        orphan: instance(8, [interface(8)]),
    }
    started_from = {public: template, orphan: {**template, "version": "1"}}
    attributes = {
        "userData": {"userData": {"value": script}}, "disableApiStop": {"disableApiStop": {"value": False}},
        "disableApiTermination": {"disableApiTermination": {"value": True}},
        "instanceInitiatedShutdownBehavior": {"instanceInitiatedShutdownBehavior": {"value": "stop"}},
    }

    def reservations(*identities):
        return xml(reservationSet=items("item", *(
            {"reservationId": "r-0123456789abcdef0", "ownerId": ACCOUNT, "instancesSet": items("item", instances[identity])} for identity in identities)))

    def respond(action, params):
        if action == "DescribeInstances":
            running = {"Filter.1.Name": "instance-state-name", "Filter.1.Value.1": "running", "Filter.1.Value.2": "stopped"}
            if params == running:
                return reservations(web, public) + "<nextToken>page-2</nextToken>"
            if params == {**running, "NextToken": "page-2"}:
                return reservations(cluster, appliance, router, idle, roaming, pinned, orphan)
            if set(params) == {"InstanceId.1"} and params["InstanceId.1"] in instances:
                return reservations(params["InstanceId.1"])
        if action == "DescribeInstanceAttribute" and params.get("InstanceId") in instances and params.get("Attribute") in attributes:
            return xml(instanceId=params["InstanceId"], **attributes[params["Attribute"]])
        if action == "DescribeInstanceTypes" and params.get("InstanceType.1") in kinds.values():
            kind = params["InstanceType.1"]
            return xml(instanceTypeSet=items("item", {"instanceType": kind, "burstablePerformanceSupported": kind.startswith("t3")}))
        if action == "DescribeInstanceCreditSpecifications" and params == {"InstanceId.1": public}:
            return xml(instanceCreditSpecificationSet=items("item", {"instanceId": public, "cpuCredits": "unlimited"}))
        if action == "DescribeVpcs" and params.get("VpcId.1") in (vpc, default_vpc):
            identity = params["VpcId.1"]
            return xml(vpcSet=items("item", {"vpcId": identity, "isDefault": identity == default_vpc, "state": "available"}))
        if action == "DescribeTags":
            wanted = set(params.values())
            tag = next((name for name in template if f"aws:ec2launchtemplate:{name}" in wanted), None)
            node = next((node for node in started_from if node in wanted), None)
            if node is None or tag is None:
                return "<tagSet/>"
            return xml(tagSet=items("item", {"resourceId": node, "resourceType": "instance", "key": f"aws:ec2launchtemplate:{tag}", "value": started_from[node][tag]}))
        if action == "DescribeLaunchTemplates" and params.get("LaunchTemplateId.1") == template["id"]:
            return xml(launchTemplates=items("item", {"launchTemplateId": template["id"], "launchTemplateName": "fixture-template",
                                                      "defaultVersionNumber": 2, "latestVersionNumber": 4}))
        if action == "DescribeLaunchTemplateVersions" and params.get("LaunchTemplateId") == template["id"]:
            if template["version"] not in params.values():
                return 400, ("<Response><Errors><Error><Code>InvalidLaunchTemplateId.VersionNotFound</Code><Message>Deleted</Message></Error></Errors>"
                             "<RequestID>fixture</RequestID></Response>"), XML
            return xml(launchTemplateVersionSet=items("item", {"launchTemplateId": template["id"], "launchTemplateName": "fixture-template",
                                                               "versionNumber": template["version"], "defaultVersion": False,
                                                               "launchTemplateData": {"instanceType": "t3.micro"}}))
        if action == "DescribeSpotInstanceRequests" and params == {"SpotInstanceRequestId.1": request}:
            return xml(spotInstanceRequestSet=items("item", {"spotInstanceRequestId": request, "instanceId": public, "state": "active", "type": "one-time",
                                                             "status": {"code": "fulfilled", "message": "Fulfilled"},
                                                             "spotPrice": "0.010400", "instanceInterruptionBehavior": "terminate"}))
        if action == "DescribeVolumes":
            wanted = [identity for identity in disks if identity in params.values()]
            return xml(volumeSet=items("item", *(
                {"volumeId": identity, **disks[identity], "availabilityZone": f"{REGION}a", "createTime": "2024-01-02T03:04:05.000Z",
                 "status": "in-use", "encrypted": True, "kmsKeyId": kms} for identity in wanted)))
        return None

    def identity(kind, attrs):
        node = attrs["id"]
        index = nodes.index(node)
        if (attrs["instance_type"], attrs["iam_instance_profile"], attrs["vpc_security_group_ids"], attrs["disable_api_termination"]) != (
                kinds[node], "fixture-web", [f"sg-0123456789abcdef{index}"], True):
            raise RuntimeError("instance lost its type, profile, group or protection")
        if attrs["metadata_options"][0]["http_tokens"] != "required":
            raise RuntimeError("instance lost its metadata protection")
        if attrs["root_block_device"][0]["volume_id"] != volume(index) or [disk["volume_id"] for disk in attrs["ebs_block_device"]] != (
                [volume(0, data=True)] if node == web else []):
            raise RuntimeError("instance lost a disk")
        return node

    def check_hcl(files):
        blocks = {}
        for block in re.split(r'^(?=resource ")', "\n".join(files.values()), flags=re.M):
            if match := re.match(r'resource "aws_instance" "tfer--(i-[0-9a-f]+)', block):
                blocks[match[1]] = set(re.findall(r"^  (\w+)\b", block, flags=re.M)), block
        if set(blocks) != set(imported):
            raise RuntimeError("an instance without its template version would be replaced")
        settings = {"subnet_id", "vpc_security_group_ids", "private_ip"}
        for node in imported:
            names, block = blocks[node]
            reused = node == appliance
            if ("primary_network_interface" in names) != reused or bool(settings & names) == reused:
                raise RuntimeError(f"{node} does not describe its network once: {sorted(names)}")
            if names & {"associate_public_ip_address", "ebs_block_device", "host_id"}:
                raise RuntimeError(f"{node} is configured as it runs now, not as it was made")
            if "security_groups" in names:
                raise RuntimeError(f"{node} names a group that it already identifies")
        if "eni-0123456789abcde03" not in blocks[appliance][1] or "eni-0123456789abcde13" in blocks[appliance][1]:
            raise RuntimeError("the appliance must reuse its own primary interface only")
        if not re.search(r'source_dest_check\s*=\s*"?false', blocks[router][1]):
            raise RuntimeError("the router lost its forwarding")
        for pair in ({"ipv6_addresses", "ipv6_address_count"}, {"placement_group", "placement_group_id"}):
            if len(pair & blocks[cluster][0]) != 1:
                raise RuntimeError(f"the cluster node must have one of {sorted(pair)}")
        if (template["id"] in blocks[public][1]) == ("fixture-template" in blocks[public][1]):
            raise RuntimeError("the launch template must be identified once")

    # What AWS changes while an instance lives must not plan its replacement.
    elastic = {**address, "publicIp": "198.51.100.8", "ipOwnerId": ACCOUNT}
    changes = {
        "a stopped instance starts": (instances[idle], instance(
            5, [interface(5, association=address)], ipAddress=address["publicIp"])),
        "a running instance stops": (instances[web], instance(0, [interface(0)], state="stopped", volumes=[volume(0), data])),
        "an instance gets an Elastic IP": (instances[router], instance(
            4, [interface(4, created=True, check=False, association=elastic)], ipAddress=elastic["publicIp"])),
        "an instance with its own interface gets an Elastic IP": (instances[appliance], instance(
            3, [interface(3, created=True, association=elastic), interface(3, device=1, created=True)], ipAddress=elastic["publicIp"])),
        "an instance moves to another host": (instances[roaming], instance(6, [interface(6)], placement=on_host(8, "default"))),
        "AWS recovers the host of a pinned instance": (instances[pinned], instance(7, [interface(7)], placement=on_host(9, "host"))),
        "a first data volume is attached": (instances[roaming], instance(
            6, [interface(6)], volumes=[volume(6), data], placement=on_host(6, "default"))),
        "another data volume is attached": (instances[web], instance(
            0, [interface(0, association=address)], volumes=[volume(0), data, volume(1, data=True)],
            ipAddress=address["publicIp"], dnsName=address["publicDnsName"])),
        "a data volume is detached": (instances[web], instance(
            0, [interface(0, association=address)], ipAddress=address["publicIp"], dnsName=address["publicDnsName"])),
        "a data volume grows": (disks[data], {**disks[data], "size": 200}),
    }

    imported = [node for node in nodes if node != orphan]
    result = query_case(
        key, "ec2_instance", "ec2", respond, expected={"aws_instance": imported},
        discovery=["DescribeInstances", "DescribeInstanceAttribute"],
        reads=["DescribeInstances", "DescribeInstanceAttribute", "DescribeInstanceTypes", "DescribeInstanceCreditSpecifications", "DescribeVolumes",
               "DescribeVpcs", "DescribeLaunchTemplates", "DescribeSpotInstanceRequests"])
    result.update(identity=identity, check_hcl=check_hcl, check_changes=unchanged_after(changes), outcome={("unsupported", "aws_instance"): 1})
    return result
