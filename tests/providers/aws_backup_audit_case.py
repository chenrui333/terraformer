# SPDX-License-Identifier: Apache-2.0
"""Audit frameworks, report plans, restore tests and the settings of AWS Backup."""

import json

from aws_api import ACCOUNT, REGION, api_case


def case(key):
    prefix = f"arn:aws:backup:{REGION}:{ACCOUNT}:"
    created = 1750000000
    # AWS adds a UUID to the names in these ARNs.
    unique = "11111111-2222-3333-4444-555555555555"
    framework, report, restore, selection = "fixture_framework", "fixture_report", "fixture_restore", "fixture_databases"
    role = f"arn:aws:iam::{ACCOUNT}:role/fixture-restore"
    arns = {name: f"{prefix}{kind}:{name}-{unique}" for kind, name in (
        ("framework", framework), ("report-plan", report), ("restore-testing-plan", restore))}
    controls = [
        {"ControlName": "BACKUP_RECOVERY_POINT_MINIMUM_RETENTION_CHECK",
         "ControlInputParameters": [{"ParameterName": "requiredRetentionDays", "ParameterValue": "35"}]},
        {"ControlName": "BACKUP_RESOURCES_PROTECTED_BY_BACKUP_PLAN", "ControlScope": {"ComplianceResourceTypes": ["EBS"]}},
    ]
    opted, managed = {"Aurora": True, "EBS": True, "S3": False}, {"DynamoDB": True, "EFS": True}
    pages = {
        "/audit/frameworks": ("Frameworks", [], [{"FrameworkName": framework, "FrameworkArn": arns[framework], "NumberOfControls": 2, "DeploymentStatus": "COMPLETED"}]),
        "/audit/report-plans": ("ReportPlans", [{"ReportPlanName": report, "ReportPlanArn": arns[report]}]),
        "/restore-testing/plans": ("RestoreTestingPlans", [{
            "RestoreTestingPlanName": restore, "RestoreTestingPlanArn": arns[restore], "ScheduleExpression": "cron(0 5 ? * 1 *)",
            "ScheduleExpressionTimezone": "Etc/UTC", "StartWindowHours": 24, "CreationTime": created}]),
        f"/restore-testing/plans/{restore}/selections": ("RestoreTestingSelections", [{
            "RestoreTestingPlanName": restore, "RestoreTestingSelectionName": selection, "ProtectedResourceType": "RDS",
            "IamRoleArn": role, "ValidationWindowHours": 4, "CreationTime": created}]),
        "/backup-vaults": ("BackupVaultList", []), "/backup/plans": ("BackupPlansList", []),
    }
    objects = {
        f"/audit/frameworks/{framework}": {
            "FrameworkName": framework, "FrameworkArn": arns[framework], "FrameworkDescription": "Retention rules", "FrameworkControls": controls,
            "FrameworkStatus": "ACTIVE", "DeploymentStatus": "COMPLETED", "CreationTime": created},
        f"/audit/report-plans/{report}": {"ReportPlan": {
            "ReportPlanName": report, "ReportPlanArn": arns[report], "ReportPlanDescription": "Weekly report", "DeploymentStatus": "COMPLETED", "CreationTime": created,
            "ReportDeliveryChannel": {"S3BucketName": "fixture-reports", "S3KeyPrefix": "backup", "Formats": ["CSV", "JSON"]},
            "ReportSetting": {"ReportTemplate": "CONTROL_COMPLIANCE_REPORT", "FrameworkArns": [arns[framework]], "NumberOfFrameworks": 1}}},
        f"/restore-testing/plans/{restore}": {"RestoreTestingPlan": {
            "RestoreTestingPlanName": restore, "RestoreTestingPlanArn": arns[restore], "ScheduleExpression": "cron(0 5 ? * 1 *)",
            "ScheduleExpressionTimezone": "Etc/UTC", "StartWindowHours": 24, "CreationTime": created,
            "RecoveryPointSelection": {"Algorithm": "LATEST_WITHIN_WINDOW", "ExcludeVaults": [], "IncludeVaults": ["*"],
                                       "RecoveryPointTypes": ["SNAPSHOT"], "SelectionWindowDays": 7}}},
        f"/restore-testing/plans/{restore}/selections/{selection}": {"RestoreTestingSelection": {
            "RestoreTestingPlanName": restore, "RestoreTestingSelectionName": selection, "IamRoleArn": role, "ProtectedResourceType": "RDS",
            "ProtectedResourceArns": ["*"], "ProtectedResourceConditions": {"StringEquals": [], "StringNotEquals": []},
            "RestoreMetadataOverrides": {}, "ValidationWindowHours": 4, "CreationTime": created}},
        "/account-settings": {"ResourceTypeOptInPreference": opted, "ResourceTypeManagementPreference": managed},
        "/global-settings": {"GlobalSettings": {"isCrossAccountBackupEnabled": "true"}, "LastUpdateTime": created},
        **{f"/tags/{arn}": {"Tags": {"Environment": "fixture"}} for arn in arns.values()},
    }

    def handle(method, host, path, query, body):
        if method != "GET" or body:
            return None
        if path in pages:
            name, *rows = pages[path]
            token = query.pop("nextToken", query.pop("NextToken", ["0"]))[0]
            if query.keys() - {"maxResults", "MaxResults"} or not token.isdigit() or int(token) >= len(rows):
                return None
            more = {"NextToken": str(int(token) + 1)} if int(token) + 1 < len(rows) else {}
            return 200, {name: rows[int(token)], **more}
        return (200, objects[path]) if path in objects and not query else None

    def identity(kind, attrs):
        name = attrs.get("id") or attrs["name"]
        if kind == "aws_backup_framework":
            observed = {row["name"]: {item["name"]: item["value"] for item in row["input_parameter"]} for row in attrs["control"]}
            if observed != {"BACKUP_RECOVERY_POINT_MINIMUM_RETENTION_CHECK": {"requiredRetentionDays": "35"}, "BACKUP_RESOURCES_PROTECTED_BY_BACKUP_PLAN": {}}:
                raise RuntimeError("framework lost a control or its input")
        elif kind == "aws_backup_report_plan":
            channel, setting = attrs["report_delivery_channel"][0], attrs["report_setting"][0]
            if (channel["s3_bucket_name"], sorted(channel["formats"]), setting["framework_arns"]) != ("fixture-reports", ["CSV", "JSON"], [arns[framework]]):
                raise RuntimeError("report plan lost its delivery or framework")
        elif kind == "aws_backup_restore_testing_plan":
            if (attrs["schedule_expression"], attrs["recovery_point_selection"][0]["selection_window_days"]) != ("cron(0 5 ? * 1 *)", 7):
                raise RuntimeError("restore test lost its schedule or window")
        elif kind == "aws_backup_restore_testing_selection":
            if (attrs["name"], attrs["restore_testing_plan_name"], attrs["iam_role_arn"], attrs["protected_resource_arns"]) != (selection, restore, role, ["*"]):
                raise RuntimeError("restore selection lost its plan, role or resources")
            return f"{selection}:{restore}"
        elif kind == "aws_backup_region_settings":
            if (attrs["resource_type_opt_in_preference"], attrs["resource_type_management_preference"]) != (opted, managed):
                raise RuntimeError("region settings lost a preference")
        elif attrs["global_settings"] != {"isCrossAccountBackupEnabled": "true"}:
            raise RuntimeError("global settings lost a value")
        return name

    def replay(cli, run, root, args):
        """A saved plan keeps the ID of the types whose schema has none."""
        if cli != "terraform":
            return
        run(root, "terraformer", "plan", *args[2:], "--path-output=saved")
        plan, = (root / "saved").rglob("plan.json")
        run(root, "terraformer", "import", "plan", str(plan))
        # Plans can be edited, so they leave out what only the provider may write.
        private = {"private", "identity", "identity_schema_version"}

        def output(name):
            files = {}
            for path in (root / name).rglob("*"):
                if ".terraform" not in path.parts and path.suffix == ".tf":
                    files[str(path.relative_to(root / name))] = path.read_text()
                elif path.name == "terraform.tfstate":
                    files["state"] = [[row["type"], row["name"], {key: value for key, value in instance.items() if key not in private}]
                                      for row in json.loads(path.read_text())["resources"] for instance in row["instances"]]
            return files

        direct, replayed = output("generated"), output("saved")
        if not direct.get("state") or direct != replayed:
            raise RuntimeError(f"a saved plan changed the output: {json.dumps(direct)} {json.dumps(replayed)}")
        print("REPLAY", len(replayed), "files", flush=True)

    result = api_case(
        key, "backup", "backup", handle,
        expected={"aws_backup_framework": [framework], "aws_backup_report_plan": [report], "aws_backup_restore_testing_plan": [restore],
                  "aws_backup_restore_testing_selection": [f"{selection}:{restore}"], "aws_backup_region_settings": [REGION], "aws_backup_global_settings": [ACCOUNT]},
        discovery=[*pages, "/account-settings", "/global-settings"], reads=[*objects])
    result.update(identity=identity, check_changes=replay)
    return result
