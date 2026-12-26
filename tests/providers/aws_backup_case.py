# SPDX-License-Identifier: Apache-2.0
"""Customer backup vaults and their settings next to vaults that AWS controls."""

import json
import re

from aws_api import ACCOUNT, REGION, api_case


def case(key):
    vaults = "/backup-vaults"
    arn = f"arn:aws:backup:{REGION}:{ACCOUNT}:backup-vault"
    kms = f"arn:aws:kms:{REGION}:{ACCOUNT}:key/11111111-2222-3333-4444-555555555555"
    topic = f"arn:aws:sns:{REGION}:{ACCOUNT}:fixture-backups"
    default, archive, recovered = "Default", "fixture_archive", "fixture_recovered"
    rows = {name: {"BackupVaultName": name, "BackupVaultArn": f"{arn}:{name}", "VaultType": "BACKUP_VAULT",
                   "VaultState": "AVAILABLE", "EncryptionKeyArn": kms, "CreationDate": 1750000000,
                   "NumberOfRecoveryPoints": 3, "Locked": name == archive}
            for name in (default, archive, recovered)}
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
        f"/tags/{arn}:{recovered}": {"Tags": {}},
        **{f"{vaults}/{name}": row for name, row in rows.items()},
    }
    absent = {f"{vaults}/{name}/{child}" for name in (default, recovered) for child in ("access-policy", "notification-configuration")}
    recovered_reads = 0

    def handle(method, host, path, query, body):
        nonlocal recovered_reads
        if method != "GET" or body:
            return None
        # The first page contains only vaults that cannot be managed.
        if path == vaults and not query:
            return 200, {"BackupVaultList": excluded, "NextToken": "vaults-2"}
        if path == vaults and query == {"nextToken": ["vaults-2"]}:
            recovered_reads = 0
            return 200, {"BackupVaultList": list(rows.values())}
        if query:
            return None
        if path == f"{vaults}/{recovered}":
            recovered_reads += 1
        # Only the first provider read sees a missing vault. Import can recover it.
        if path in absent or (path == f"{vaults}/{recovered}" and recovered_reads == 1):
            return 404, {"Code": "ERROR_9601", "Message": "Not configured"}, {"X-Amzn-ErrorType": "ResourceNotFoundException"}
        return (200, responses[path]) if path in responses else None

    def identity(kind, attrs):
        name = attrs["id"]
        if kind == "aws_backup_vault":
            if name == recovered:
                if recovered_reads < 2:
                    raise RuntimeError("vault was not read after disappearing")
                print("vault fallback force_destroy:", attrs.get("force_destroy"), flush=True)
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
        # AWS does not return this setting, so a plain provider import omits it.
        if len(re.findall(r'\bforce_destroy\s*=\s*"?false\b', text)) < 2:
            raise RuntimeError("the deletion preference is unset")

    children = ("aws_backup_vault_policy", "aws_backup_vault_notifications", "aws_backup_vault_lock_configuration")
    result = api_case(
        key, "backup", "backup", handle,
        expected={"aws_backup_vault": sorted(rows), **{kind: [archive] for kind in children}},
        discovery=[vaults, *(path for path in responses if path[1:].split("/")[0] in
                             ("backup", "audit", "restore-testing", "account-settings", "global-settings")),
                   f"{vaults}/{archive}/access-policy", f"{vaults}/{archive}/notification-configuration"],
        reads=[*(f"{vaults}/{name}" for name in rows), f"{vaults}/{archive}/access-policy",
               f"{vaults}/{archive}/notification-configuration", *(f"/tags/{arn}:{name}" for name in rows)],
    )
    result.update(identity=identity, check_hcl=check_hcl, imports={
        (kind, name): name for kind, names in result["expected"].items() for name in names})
    return result
