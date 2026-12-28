# SPDX-License-Identifier: Apache-2.0
"""A trail with its own event selectors next to a trail that only validates its log files."""

from aws_api import ACCOUNT, REGION
from aws_json import json_case


def case(key):
    arn = f"arn:aws:cloudtrail:{REGION}:{ACCOUNT}:trail/"
    audit, data = "fixture-audit", "fixture-data"
    role = f"arn:aws:iam::{ACCOUNT}:role/fixture-trail"
    logs = f"arn:aws:logs:{REGION}:{ACCOUNT}:log-group:fixture-trail:*"
    kms = f"arn:aws:kms:{REGION}:{ACCOUNT}:key/c780d554-9980-4c7a-8ebd-39b3765d2baf"

    def trail(name, **fields):
        return {"Name": name, "TrailARN": arn + name, "HomeRegion": REGION, "S3BucketName": "fixture-logs", "IsMultiRegionTrail": True,
                "IsOrganizationTrail": False, "IncludeGlobalServiceEvents": True, "LogFileValidationEnabled": True,
                "HasCustomEventSelectors": False, "HasInsightSelectors": False, "RecursiveLogging": False, **fields}

    trails = {
        audit: trail(audit, KmsKeyId=kms, CloudWatchLogsLogGroupArn=logs, CloudWatchLogsRoleArn=role),
        data: trail(data, IsMultiRegionTrail=False, IncludeGlobalServiceEvents=False, S3KeyPrefix="data", HasCustomEventSelectors=True),
    }

    def respond(operation, request):
        names = [name.removeprefix(arn) for name in request.get("trailNameList", [])]
        if operation == "DescribeTrails" and all(name in trails for name in names):
            return {"trailList": [trails[name] for name in names or trails]}
        if operation == "ListEventDataStores" and request == {}:
            return {"EventDataStores": []}
        if operation == "GetTrailStatus" and request["Name"].removeprefix(arn) in trails:
            return {"IsLogging": request["Name"].endswith(audit)}
        if operation == "GetEventSelectors" and request["TrailName"].removeprefix(arn) == data:
            return {"TrailARN": arn + data, "EventSelectors": [{
                "ReadWriteType": "WriteOnly", "IncludeManagementEvents": False, "ExcludeManagementEventSources": [],
                "DataResources": [{"Type": "AWS::S3::Object", "Values": ["arn:aws:s3:::fixture-orders/"]}]}]}
        if operation == "ListTags" and len(request["ResourceIdList"]) == 1:
            return {"ResourceTagList": [{"ResourceId": request["ResourceIdList"][0], "TagsList": [{"Key": "Environment", "Value": "fixture"}]}]}
        return None

    def identity(kind, attrs):
        source = trails[attrs["name"]]
        if (attrs["arn"], attrs["enable_logging"], attrs["is_multi_region_trail"], attrs["kms_key_id"] or None) != (
                source["TrailARN"], attrs["name"] == audit, source["IsMultiRegionTrail"], source.get("KmsKeyId")):
            raise RuntimeError("trail lost its logging state, scope or key")
        if attrs["name"] == data and attrs["event_selector"][0]["data_resource"][0]["values"] != ["arn:aws:s3:::fixture-orders/"]:
            raise RuntimeError("trail lost its event selector")
        return attrs["name"]

    result = json_case(
        key, "cloudtrail", "CloudTrail_20131101", respond, expected={"aws_cloudtrail": sorted(trails)},
        discovery=["DescribeTrails", "ListEventDataStores"],
        reads=["DescribeTrails", "GetTrailStatus", "GetEventSelectors", "ListTags"])
    result["identity"] = identity
    return result
