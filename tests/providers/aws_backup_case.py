# SPDX-License-Identifier: Apache-2.0
"""Customer backup vaults and their settings next to vaults that AWS controls."""

import json
import re

from aws_api import ACCOUNT, REGION, adoptable, api_case


def case(key):
    vaults = "/backup-vaults"
    arn = f"arn:aws:backup:{REGION}:{ACCOUNT}:backup-vault"
    kms = f"arn:aws:kms:{REGION}:{ACCOUNT}:key/11111111-2222-3333-4444-555555555555"
    topic = f"arn:aws:sns:{REGION}:{ACCOUNT}:fixture-backups"
    default, archive = "Default", "fixture_archive"
    rows = {name: {"BackupVaultName": name, "BackupVaultArn": f"{arn}:{name}", "VaultType": "BACKUP_VAULT",
                   "VaultState": "AVAILABLE", "EncryptionKeyArn": kms, "CreationDate": 1750000000,
                   "NumberOfRecoveryPoints": 3, "Locked": name == archive}
            for name in (default, archive)}
    rows[archive].update(MinRetentionDays=7, MaxRetentionDays=365)
    # EFS automatic backups own this vault. The provider rejects its name.
    automatic = "aws/efs/automatic-backup-vault"
    excluded = [{**rows[default], "BackupVaultName": automatic, "BackupVaultArn": f"{arn}:{automatic}"},
                {**rows[default], "BackupVaultName": "fixture-restore", "VaultType": "RESTORE_ACCESS_BACKUP_VAULT"},
                {**rows[default], "BackupVaultName": "fixture-local", "VaultType": "LOCAL_BACKUP_VAULT"}]
    policy = {"Version": "2012-10-17", "Statement": [{
        "Effect": "Deny", "Principal": "*", "Action": "backup:DeleteRecoveryPoint", "Resource": "*",
        "Condition": {"StringNotEquals": {"aws:PrincipalArn": f"arn:aws:iam::{ACCOUNT}:role/${{aws:PrincipalTag/team}}"}}}]}
    responses = {
        "/backup/plans": {"BackupPlansList": []}, "/audit/frameworks": {"Frameworks": []},
        "/audit/report-plans": {"ReportPlans": []}, "/restore-testing/plans": {"RestoreTestingPlans": []},
        "/account-settings": {}, "/global-settings": {},
        f"{vaults}/{archive}/access-policy": {
            "BackupVaultName": archive, "BackupVaultArn": f"{arn}:{archive}", "Policy": json.dumps(policy)},
        f"{vaults}/{archive}/notification-configuration": {
            "BackupVaultName": archive, "BackupVaultArn": f"{arn}:{archive}", "SNSTopicArn": topic,
            "BackupVaultEvents": ["BACKUP_JOB_FAILED", "RESTORE_JOB_COMPLETED"]},
        f"/tags/{arn}:{default}": {"Tags": {}}, f"/tags/{arn}:{archive}": {"Tags": {"Environment": "fixture"}},
        **{f"{vaults}/{name}": row for name, row in rows.items()},
    }
    absent = {f"{vaults}/{default}/{child}" for child in ("access-policy", "notification-configuration")}
    default_reads = 0
    preferences = {}

    def handle(method, host, path, query, body):
        nonlocal default_reads
        if method != "GET" or body:
            return None
        adopting = query.pop("vaultType", None)
        if adopting not in (None, ["BACKUP_VAULT"]):
            return None
        # The first page contains only vaults that cannot be managed.
        if path == vaults and not query:
            return 200, {"BackupVaultList": excluded, "NextToken": "vaults-2"}
        if path == vaults and query == {"nextToken": ["vaults-2"]}:
            if not adopting:
                default_reads = 0
            return 200, {"BackupVaultList": list(rows.values())}
        if query:
            return None
        # Exercise fallback for Default and a direct read for the archive on
        # every scan, including the plan input after rediscovery.
        if path == f"{vaults}/{default}":
            default_reads += 1
            if default_reads == 1:
                return 404, {"Message": "Missing vault"}, {"X-Amzn-ErrorType": "ResourceNotFoundException"}
        if path in absent:
            return 404, {"Code": "ERROR_9601", "Message": "Not configured"}, {"X-Amzn-ErrorType": "ResourceNotFoundException"}
        return (200, responses[path]) if path in responses else None

    def identity(kind, attrs):
        name = attrs["id"]
        if kind == "aws_backup_vault":
            preferences[name] = attrs.get("force_destroy")
            # Import returns null; a direct read may return an all-null object.
            if any(value is not None for value in (attrs.get("timeouts") or {}).values()):
                raise RuntimeError("vault acquired a configured timeout")
            if (attrs["name"], attrs["arn"], attrs["kms_key_arn"], attrs["recovery_points"]) != (name, f"{arn}:{name}", kms, 3):
                raise RuntimeError("wrong vault identity or encryption key")
            if (attrs["tags"] or {}) != ({"Environment": "fixture"} if name == archive else {}):
                raise RuntimeError("wrong vault tags")
        elif (attrs["backup_vault_name"], attrs["backup_vault_arn"]) != (name, f"{arn}:{name}"):
            raise RuntimeError("wrong parent vault")
        elif kind == "aws_backup_vault_policy" and json.loads(attrs["policy"]) != policy:
            raise RuntimeError("wrong vault access policy")
        elif kind == "aws_backup_vault_notifications" and (attrs["sns_topic_arn"], attrs["backup_vault_events"]) != (
                topic, ["BACKUP_JOB_FAILED", "RESTORE_JOB_COMPLETED"]):
            raise RuntimeError("wrong vault notifications")
        elif kind == "aws_backup_vault_lock_configuration" and (attrs["min_retention_days"], attrs["max_retention_days"]) != (7, 365):
            raise RuntimeError("wrong retention limits")
        return name

    def check_hcl(files):
        text = "\n".join(files.values())
        if text.count(kms) != len(rows) or automatic in text:
            raise RuntimeError("lost a vault key or configured a service vault")
        if default_reads < 2:
            raise RuntimeError("vault was not read after disappearing")
        # Check Terraformer state before the separate CLI imports, which do
        # not seed this preference because AWS never returns it.
        if any(preferences[name] is not False for name in rows):
            raise RuntimeError("vault state lost its deletion preference")
        if len(re.findall(r'\bforce_destroy\s*=\s*"?false\b', text)) != len(rows):
            raise RuntimeError("the deletion preference is unset")

    children = ("aws_backup_vault_policy", "aws_backup_vault_notifications", "aws_backup_vault_lock_configuration")
    result = api_case(
        key, "backup", "backup", handle,
        expected={"aws_backup_vault": [default, archive], **{kind: [archive] for kind in children}},
        discovery=[vaults, *(path for path in responses if path[1:].split("/")[0] in
                             ("backup", "audit", "restore-testing", "account-settings", "global-settings")),
                   f"{vaults}/{archive}/access-policy", f"{vaults}/{archive}/notification-configuration"],
        reads=[f"{vaults}/{default}", f"{vaults}/{archive}", f"{vaults}/{archive}/access-policy",
               f"{vaults}/{archive}/notification-configuration", f"/tags/{arn}:{default}", f"/tags/{arn}:{archive}"],
    )
    result.update(identity=identity, check_hcl=check_hcl, imports={
        (kind, name): name for kind, names in result["expected"].items() for name in names})
    return adoptable(result, {"aws_backup_vault": [archive]}, inspect_tags=True)
