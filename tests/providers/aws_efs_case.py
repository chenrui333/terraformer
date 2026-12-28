# SPDX-License-Identifier: Apache-2.0
"""EFS file systems with their network, access, protection and replication settings."""

import json

from aws_api import ACCOUNT, REGION, adoptable, api_case


def case(key):
    api = "/2015-02-01"
    systems, targets, points = f"{api}/file-systems", f"{api}/mount-targets", f"{api}/access-points"
    replications = f"{systems}/replication-configurations"
    arn = f"arn:aws:elasticfilesystem:{REGION}:{ACCOUNT}"
    kms = f"arn:aws:kms:{REGION}:{ACCOUNT}:key/11111111-2222-3333-4444-555555555555"
    shared, replica, zonal, incoming = (f"fs-0123456789abcdef{digit}" for digit in range(4))
    remote, origin = "fs-0123456789abcdef9", "fs-0123456789abcdef8"
    mounts = [f"fsmt-0123456789abcdef{digit}" for digit in range(2)]
    root, jobs = (f"fsap-0123456789abcdef{digit}" for digit in range(2))
    group = "sg-0123456789abcdef0"
    tags = [{"Key": "Environment", "Value": "fixture"}]

    def system(name, throughput, protection, **extra):
        return {"FileSystemId": name, "FileSystemArn": f"{arn}:file-system/{name}", "CreationToken": f"token-{name}",
                "OwnerId": ACCOUNT, "CreationTime": 1750000000, "LifeCycleState": "available", "NumberOfMountTargets": 0,
                "PerformanceMode": "generalPurpose", "ThroughputMode": throughput, "Encrypted": True, "KmsKeyId": kms,
                "SizeInBytes": {"Value": 6144, "ValueInIA": 0, "ValueInStandard": 6144}, "Tags": tags,
                "FileSystemProtection": {"ReplicationOverwriteProtection": protection}, **extra}

    zone = {"AvailabilityZoneName": REGION + "a", "AvailabilityZoneId": "usw2-az1"}
    rows = {
        shared: system(shared, "elastic", "ENABLED", NumberOfMountTargets=2),
        # EFS holds a replica read-only. Its protection cannot be configured.
        replica: system(replica, "bursting", "REPLICATING"),
        zonal: system(zonal, "provisioned", "DISABLED", ProvisionedThroughputInMibps=64.0, **zone),
        incoming: system(incoming, "bursting", "REPLICATING"),
    }
    lifecycle = {shared: [{"TransitionToIA": "AFTER_30_DAYS"}, {"TransitionToArchive": "AFTER_90_DAYS"},
                          {"TransitionToPrimaryStorageClass": "AFTER_1_ACCESS"}]}
    policy = {"Version": "2012-10-17", "Statement": [{
        "Effect": "Allow", "Principal": {"AWS": f"arn:aws:iam::{ACCOUNT}:root"},
        "Action": "elasticfilesystem:ClientMount", "Resource": f"{arn}:file-system/{shared}",
        "Condition": {"StringEquals": {"aws:PrincipalTag/user": "${aws:username}"}}}]}
    backups = {shared: "ENABLED", zonal: "DISABLED"}
    mounted = {name: {"MountTargetId": name, "FileSystemId": shared, "OwnerId": ACCOUNT, "LifeCycleState": "available",
                      "SubnetId": f"subnet-0123456789abcdef{index}", "IpAddress": f"10.0.{index}.10",
                      "NetworkInterfaceId": f"eni-0123456789abcdef{index}", "VpcId": "vpc-0123456789abcdef0",
                      "AvailabilityZoneName": f"{REGION}{'ab'[index]}", "AvailabilityZoneId": f"usw2-az{index + 1}"}
               for index, name in enumerate(mounts)}
    mounted[mounts[1]]["Ipv6Address"] = "2001:db8:1::10"
    entry = {"FileSystemId": shared, "OwnerId": ACCOUNT, "LifeCycleState": "available", "Tags": tags}
    access = {
        # Zero is the root user, not an unset ID.
        root: {**entry, "PosixUser": {"Uid": 0, "Gid": 0}, "RootDirectory": {"Path": "/"}},
        jobs: {**entry, "PosixUser": {"Uid": 1000, "Gid": 1000, "SecondaryGids": [0, 2000]}, "RootDirectory": {
            "Path": "/jobs", "CreationInfo": {"OwnerUid": 1000, "OwnerGid": 0, "Permissions": "0750"}}},
    }
    for name, row in access.items():
        row.update(AccessPointId=name, AccessPointArn=f"{arn}:access-point/{name}", ClientToken=f"token-{name}")

    def replication(source, target, region, source_region=REGION):
        source_arn = f"arn:aws:elasticfilesystem:{source_region}:{ACCOUNT}:file-system/{source}"
        return {"SourceFileSystemId": source, "SourceFileSystemArn": source_arn,
                "OriginalSourceFileSystemArn": source_arn, "SourceFileSystemRegion": source_region,
                "CreationTime": 1750000000, "Destinations": [{"FileSystemId": target, "Region": region, "Status": "ENABLED"}]}

    # DescribeReplicationConfigurations takes the local participant ID, not
    # necessarily the source ID that the provider must preserve in configuration.
    copies = {shared: replication(shared, replica, REGION), zonal: replication(zonal, remote, "us-east-1"),
              incoming: replication(origin, incoming, REGION, source_region="us-east-1")}
    missing = 404, {"ErrorCode": "PolicyNotFound", "Message": "No policy"}, {"X-Amzn-ErrorType": "PolicyNotFound"}
    # Collection, member, page cursor in the request and response, ID selector.
    collections = {
        systems: ("FileSystems", rows, "Marker", "NextMarker", "FileSystemId"),
        targets: ("MountTargets", mounted, "Marker", "NextMarker", "MountTargetId"),
        points: ("AccessPoints", access, "NextToken", "NextToken", "AccessPointId"),
        replications: ("Replications", copies, "NextToken", "NextToken", "FileSystemId"),
    }

    def handle(method, host, path, query, body):
        if method != "GET" or body or any(len(values) != 1 for values in query.values()):
            return None
        query = {name: values[0] for name, values in query.items()}
        if path in collections:
            field, found, cursor, following, selector = collections[path]
            if query.keys() == {selector}:
                name = query[selector]
                return (200, {field: [found[name]]}) if name in found else None
            if path == targets:
                parent = query.pop("FileSystemId", None)
                if parent not in rows:
                    return None
                if parent != shared:
                    return (200, {field: []}) if not query else None
            values = list(found.values())
            if not query:
                return 200, {field: values[:1], following: "page-2"}
            return (200, {field: values[1:]}) if query == {cursor: "page-2"} else None
        if query:
            return None
        for name in rows:
            if path == f"{systems}/{name}/lifecycle-configuration":
                return 200, {"LifecyclePolicies": lifecycle.get(name, [])}
            if path == f"{systems}/{name}/policy":
                return (200, {"FileSystemId": name, "Policy": json.dumps(policy)}) if name == shared else missing
            if path == f"{systems}/{name}/backup-policy":
                return (200, {"BackupPolicy": {"Status": backups[name]}}) if name in backups else missing
        for name in mounted:
            if path == f"{targets}/{name}/security-groups":
                return 200, {"SecurityGroups": [group]}
        return None

    def identity(kind, attrs):
        name = attrs["id"]
        if kind == "aws_efs_file_system":
            row = rows[name]
            got = tuple(attrs[field] for field in ("arn", "kms_key_id", "throughput_mode", "encrypted"))
            if got != (row["FileSystemArn"], kms, row["ThroughputMode"], True) or attrs["tags"] != {"Environment": "fixture"}:
                raise RuntimeError("wrong file system identity, encryption or throughput")
            if (attrs["provisioned_throughput_in_mibps"] or 0) != row.get("ProvisionedThroughputInMibps", 0):
                raise RuntimeError("wrong provisioned throughput")
            if len(attrs["lifecycle_policy"]) != len(lifecycle.get(name, [])):
                raise RuntimeError("wrong lifecycle policies")
        elif kind == "aws_efs_mount_target":
            row = mounted[name]
            got = tuple(attrs[field] or None for field in ("file_system_id", "subnet_id", "ip_address", "ipv6_address"))
            if got != (shared, row["SubnetId"], row["IpAddress"], row.get("Ipv6Address")) or attrs["security_groups"] != [group]:
                raise RuntimeError("wrong mount target network")
        elif kind == "aws_efs_access_point":
            user, path = access[name]["PosixUser"], access[name]["RootDirectory"]["Path"]
            got = attrs["posix_user"][0]
            if (attrs["file_system_id"], got["uid"], got["gid"], attrs["root_directory"][0]["path"]) != (
                    shared, user["Uid"], user["Gid"], path):
                raise RuntimeError("wrong access point user or directory")
        elif kind == "aws_efs_replication_configuration":
            target = attrs["destination"][0]
            row = copies[name]
            want = row["Destinations"][0]
            if (attrs["source_file_system_id"], attrs["source_file_system_region"], target["file_system_id"], target["region"]) != (
                    row["SourceFileSystemId"], row["SourceFileSystemRegion"], want["FileSystemId"], want["Region"]):
                raise RuntimeError("wrong replication direction")
        elif attrs["file_system_id"] != name:
            raise RuntimeError("policy lost its file system")
        elif kind == "aws_efs_file_system_policy" and json.loads(attrs["policy"]) != policy:
            raise RuntimeError("wrong file system policy")
        elif kind == "aws_efs_backup_policy" and attrs["backup_policy"] != [{"status": backups[name]}]:
            raise RuntimeError("wrong backup policy")
        return name

    def check_hcl(files):
        text = "\n".join(files.values())
        # Protection, groups and the root directory are optional and computed.
        if "REPLICATING" in text or not all(value in text for value in (
                "replication_overwrite", group, "AFTER_1_ACCESS", "0750", "2001:db8:1::10", "$${aws:username}")):
            raise RuntimeError("lost EFS settings or configured a read-only replica")

    children = [f"{systems}/{name}/{child}" for name in rows for child in ("policy", "backup-policy")]
    result = api_case(
        key, "efs", "elasticfilesystem", handle,
        expected={"aws_efs_file_system": list(rows), "aws_efs_mount_target": mounts, "aws_efs_access_point": [root, jobs],
                  "aws_efs_replication_configuration": sorted(copies), "aws_efs_file_system_policy": [shared],
                  "aws_efs_backup_policy": [shared, zonal]},
        discovery=[*collections, *children],
        reads=[*collections, f"{replications}/{incoming}", *(f"{systems}/{name}/lifecycle-configuration" for name in rows),
               *(f"{targets}/{name}/security-groups" for name in mounts),
               *(f"{systems}/{name}/backup-policy" for name in backups), f"{systems}/{shared}/policy"],
    )

    def request_name(host, path, query):
        if path == replications and query == {"FileSystemId": [incoming]}:
            return f"{replications}/{incoming}"
        return path

    result.update(identity=identity, check_hcl=check_hcl, request_name=request_name, imports={
        (kind, names[0]): names[0] for kind, names in result["expected"].items()})
    result["imports"]["aws_efs_replication_configuration", incoming] = incoming
    return adoptable(result, {"aws_efs_file_system": [shared, zonal], "aws_efs_access_point": [root, jobs]})
