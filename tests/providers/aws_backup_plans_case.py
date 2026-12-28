# SPDX-License-Identifier: Apache-2.0
"""Customer backup plans and selections next to a plan that EFS controls."""

from aws_api import ACCOUNT, REGION, adoptable, api_case


def case(key):
    plans = "/backup/plans"
    arn = f"arn:aws:backup:{REGION}:{ACCOUNT}:"
    nightly, archive = "11111111-2222-4333-8444-555555555555", "22222222-2222-4333-8444-555555555555"
    automatic = "aws/efs/33333333-2222-4333-8444-555555555555"
    tagged, listed = "44444444-2222-4333-8444-555555555555", "55555555-2222-4333-8444-555555555555"
    role = f"arn:aws:iam::{ACCOUNT}:role/fixture-backup"
    copy = f"arn:aws:backup:us-east-1:{ACCOUNT}:backup-vault:fixture-copy"

    def rule(name, **fields):
        return {"RuleName": name, "RuleId": f"rule-{name}", "TargetBackupVaultName": "fixture-vault", "StartWindowMinutes": 60, "CompletionWindowMinutes": 180,
                "ScheduleExpression": "cron(0 5 ? * * *)", "ScheduleExpressionTimezone": "Etc/UTC", "EnableContinuousBackup": False, **fields}

    details = {
        nightly: ("fixture-nightly", [
            rule("daily", EnableContinuousBackup=True, Lifecycle={"DeleteAfterDays": 35}, RecoveryPointTags={"Origin": "fixture"}),
            rule("weekly", ScheduleExpression="cron(0 6 ? * SUN *)", ScheduleExpressionTimezone="Europe/Paris", StartWindowMinutes=480, CompletionWindowMinutes=10080,
                 Lifecycle={"MoveToColdStorageAfterDays": 30, "DeleteAfterDays": 365, "OptInToArchiveForSupportedResources": False},
                 CopyActions=[{"DestinationBackupVaultArn": copy, "Lifecycle": {"DeleteAfterDays": 90}}])]),
        archive: ("fixture-archive", [rule("monthly", ScheduleExpression="cron(0 7 1 * ? *)")]),
    }
    selections = {
        (nightly, tagged): {"SelectionName": "fixture-tagged", "IamRoleArn": role, "Resources": ["*"], "NotResources": ["arn:aws:s3:::fixture-scratch"],
                            "ListOfTags": [{"ConditionType": "STRINGEQUALS", "ConditionKey": "Backup", "ConditionValue": "daily"}],
                            "Conditions": {"StringEquals": [{"ConditionKey": "aws:ResourceTag/Tier", "ConditionValue": "gold"}], "StringNotEquals": [], "StringLike": [],
                                           "StringNotLike": [{"ConditionKey": "aws:ResourceTag/Team", "ConditionValue": "sandbox*"}]}},
        (archive, listed): {"SelectionName": "fixture-listed", "IamRoleArn": role, "Resources": [f"arn:aws:dynamodb:{REGION}:{ACCOUNT}:table/fixture"], "NotResources": [],
                            "ListOfTags": [], "Conditions": {"StringEquals": [], "StringNotEquals": [], "StringLike": [], "StringNotLike": []}},
    }

    def summary(id, name):
        return {"BackupPlanId": id, "BackupPlanArn": f"{arn}backup-plan:{id}", "BackupPlanName": name, "VersionId": "fixture-version", "CreationDate": 1750000000}

    responses = {
        "/backup-vaults": {"BackupVaultList": []}, "/audit/frameworks": {"Frameworks": []}, "/audit/report-plans": {"ReportPlans": []},
        "/restore-testing/plans": {"RestoreTestingPlans": []}, "/account-settings": {}, "/global-settings": {},
    }
    # Only adoption reads this plan. An import leaves it out by its ID.
    responses[f"{plans}/{automatic}"] = {**summary(automatic, "aws/efs/automatic-backup-plan"), "BackupPlan": {
        "BackupPlanName": "aws/efs/automatic-backup-plan", "Rules": [rule("daily")]}}
    for id, (name, rules) in details.items():
        responses[f"{plans}/{id}"] = {**summary(id, name), "BackupPlan": {"BackupPlanName": name, "Rules": rules}}
        responses[f"/tags/{arn}backup-plan:{id}"] = {"Tags": {"Environment": "fixture"} if id == nightly else {}}
        responses[f"{plans}/{id}/selections"] = {"BackupSelectionsList": [
            {"BackupPlanId": id, "SelectionId": selection, "SelectionName": body["SelectionName"], "IamRoleArn": role, "CreationDate": 1750000000}
            for (parent, selection), body in selections.items() if parent == id]}
    for (id, selection), body in selections.items():
        responses[f"{plans}/{id}/selections/{selection}"] = {"BackupPlanId": id, "SelectionId": selection, "BackupSelection": body, "CreationDate": 1750000000}

    def normal(path):
        return path.rstrip("/")

    def handle(method, host, path, query, body):
        path = normal(path)
        if method != "GET" or body:
            return None
        if path == plans:
            if not query:
                return 200, {"BackupPlansList": [summary(automatic, "aws/efs/automatic-backup-plan"), summary(nightly, "fixture-nightly")], "NextToken": "plans-2"}
            return (200, {"BackupPlansList": [summary(archive, "fixture-archive")]}) if query == {"nextToken": ["plans-2"]} else None
        return (200, responses[path]) if path in responses and not query else None

    def identity(kind, attrs):
        if kind == "aws_backup_plan":
            rules = {entry["rule_name"]: entry for entry in attrs["rule"]}
            if set(rules) != {entry["RuleName"] for entry in details[attrs["id"]][1]}:
                raise RuntimeError("lost backup rules")
            if attrs["id"] == nightly:
                weekly = rules["weekly"]
                if (weekly["schedule_expression_timezone"], weekly["start_window"], weekly["completion_window"], weekly["lifecycle"][0]["cold_storage_after"]) != (
                        "Europe/Paris", 480, 10080, 30) or weekly["copy_action"][0]["destination_vault_arn"] != copy or rules["daily"]["enable_continuous_backup"] is not True:
                    raise RuntimeError("wrong backup rule settings")
        else:
            source = selections[attrs["plan_id"], attrs["id"]]
            if (attrs["name"], attrs["iam_role_arn"], attrs["resources"], attrs["not_resources"] or []) != (
                    source["SelectionName"], role, source["Resources"], source["NotResources"]):
                raise RuntimeError("wrong backup selection")
            if attrs["id"] == tagged and (attrs["selection_tag"][0]["value"], attrs["condition"][0]["string_not_like"][0]["value"]) != ("daily", "sandbox*"):
                raise RuntimeError("lost selection conditions")
        return attrs["id"]

    def check_hcl(files):
        if automatic in "\n".join(files.values()):
            raise RuntimeError("configured a plan that EFS controls")

    children = [path for path in responses if path.startswith(plans) and not path.endswith("/selections") and automatic not in path]
    result = api_case(
        key, "backup", "backup", handle,
        expected={"aws_backup_plan": [nightly, archive], "aws_backup_selection": [tagged, listed]},
        discovery=[plans, *(path for path in responses if not path.startswith(("/tags/", plans))), *(f"{plans}/{id}/selections" for id in details)],
        reads=[*children, *(path for path in responses if path.startswith("/tags/"))],
    )
    # AWS clients differ in whether they send the final slash.
    result.update(request_name=lambda host, path, query: normal(path) or path, identity=identity, check_hcl=check_hcl, imports={
        **{("aws_backup_plan", id): id for id in details},
        **{("aws_backup_selection", selection): f"{plan}|{selection}" for plan, selection in selections}})
    return adoptable(result, {"aws_backup_plan": [nightly, archive]}, inspect_tags=True)
