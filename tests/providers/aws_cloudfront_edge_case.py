# SPDX-License-Identifier: Apache-2.0
"""CloudFront functions, signing keys, an origin access identity and real-time logs."""

from aws_api import ACCOUNT, XML, api_case
from aws_xml import items, xml


def case(key):
    api = "/2020-05-31"
    rewrite, access, signer, group = "fixture-rewrite", "EACCESSEXAMPLE", "KSIGNEREXAMPLE", "11111111-2222-3333-4444-555555555555"
    log = f"arn:aws:cloudfront::{ACCOUNT}:realtime-log-config/fixture-logs"
    role = f"arn:aws:iam::{ACCOUNT}:role/fixture-logs"
    stream = f"arn:aws:kinesis:us-east-1:{ACCOUNT}:stream/fixture-logs"
    store = f"arn:aws:cloudfront::{ACCOUNT}:key-value-store/11111111-2222-3333-4444-666666666666"
    # A template literal, not a Terraform expression.
    code = "function handler(event) {\n  return `${event.request.uri}/index.html`;\n}\n"
    public = "-----BEGIN PUBLIC KEY-----\nMFkwEwYHKoZIzj0CAQYIKoZIzj0DAQcDQgAEfixturefixturefixturefixture\n-----END PUBLIC KEY-----\n"
    name = "fixture-20240102030405000000000001"
    associations = {"Quantity": 1, "Items": items("KeyValueStoreAssociation", {"KeyValueStoreARN": store})}
    summary = {"Name": rewrite, "Status": "UNASSOCIATED",
               "FunctionConfig": {"Comment": "Adds the index page", "Runtime": "cloudfront-js-2.0", "KeyValueStoreAssociations": associations},
               "FunctionMetadata": {"FunctionARN": f"arn:aws:cloudfront::{ACCOUNT}:function/{rewrite}", "Stage": "LIVE",
                                    "CreatedTime": "2024-01-02T03:04:05Z", "LastModifiedTime": "2024-01-02T03:04:05Z"}}
    keys = {"CallerReference": name, "Name": name, "EncodedKey": public, "Comment": "Signs download links"}
    config = {"ARN": log, "Name": "fixture-logs", "SamplingRate": 25, "Fields": items("Field", "timestamp", "c-ip"),
              "EndPoints": items("member", {"StreamType": "Kinesis", "KinesisStreamConfig": {"RoleARN": role, "StreamARN": stream}})}
    key_group = {"Id": group, "LastModifiedTime": "2024-01-02T03:04:05Z",
                 "KeyGroupConfig": {"Name": "fixture-group", "Comment": "Download links", "Items": items("PublicKey", signer)}}
    lists = {
        f"{api}/function": xml(FunctionList={"Quantity": 2, "MaxItems": 100, "Items": items(
            "FunctionSummary", summary, {**summary, "FunctionMetadata": {**summary["FunctionMetadata"], "Stage": "DEVELOPMENT"}})}),
        f"{api}/origin-access-identity/cloudfront": xml(CloudFrontOriginAccessIdentityList={
            "Marker": "", "MaxItems": 100, "IsTruncated": False, "Quantity": 1,
            "Items": items("CloudFrontOriginAccessIdentitySummary", {"Id": access, "S3CanonicalUserId": "1" * 64, "Comment": "Downloads"})}),
        f"{api}/public-key": xml(PublicKeyList={"Quantity": 1, "MaxItems": 100, "Items": items(
            "PublicKeySummary", {"Id": signer, "CreatedTime": "2024-01-02T03:04:05Z", **{field: keys[field] for field in ("Name", "EncodedKey", "Comment")}})}),
        f"{api}/key-group": xml(KeyGroupList={"Quantity": 1, "MaxItems": 100, "Items": items("KeyGroupSummary", {"KeyGroup": key_group})}),
        f"{api}/realtime-log-config": xml(RealtimeLogConfigs={"Marker": "", "MaxItems": 100, "IsTruncated": False, "Items": items("member", config)}),
    }
    reads = {
        f"{api}/function/{rewrite}/describe": xml(FunctionSummary=summary),
        f"{api}/origin-access-identity/cloudfront/{access}": xml(CloudFrontOriginAccessIdentity={
            "Id": access, "S3CanonicalUserId": "1" * 64, "CloudFrontOriginAccessIdentityConfig": {"CallerReference": "terraform-1", "Comment": "Downloads"}}),
        f"{api}/public-key/{signer}": xml(PublicKey={"Id": signer, "CreatedTime": "2024-01-02T03:04:05Z", "PublicKeyConfig": keys}),
        f"{api}/key-group/{group}": xml(KeyGroup=key_group),
    }

    def handle(method, host, path, query, body):
        if method == "POST" and path == f"{api}/get-realtime-log-config" and not query:
            return 200, xml(GetRealtimeLogConfigResult={"RealtimeLogConfig": config}), XML
        if method != "GET" or body:
            return None
        if path in lists and not query:
            return 200, lists[path], XML
        if path in reads and (not query or set(query) == {"Stage"}):
            return 200, reads[path], {**XML, "ETag": "fixture-version"}
        if path == f"{api}/tagging" and query == {"Resource": [summary["FunctionMetadata"]["FunctionARN"]]}:
            return 200, xml(Tags={"Items": []}), XML
        if path == f"{api}/function/{rewrite}" and set(query) == {"Stage"}:
            return 200, code, {"Content-Type": "application/octet-stream", "ETag": "fixture-version"}
        return None

    def identity(kind, attrs):
        if kind == "aws_cloudfront_function" and (attrs["code"], attrs["key_value_store_associations"]) != (code, [store]):
            raise RuntimeError("function lost its code or key value store")
        if kind == "aws_cloudfront_public_key" and (attrs["encoded_key"], attrs["name"]) != (public, name):
            raise RuntimeError("public key lost its name or text")
        if kind == "aws_cloudfront_key_group" and attrs["items"] != [signer]:
            raise RuntimeError("key group lost its key")
        if kind == "aws_cloudfront_realtime_log_config" and attrs["endpoint"][0]["kinesis_stream_config"][0] != {"role_arn": role, "stream_arn": stream}:
            raise RuntimeError("real-time logs lost their stream")
        return attrs["id"]

    expected = {"aws_cloudfront_function": [rewrite], "aws_cloudfront_origin_access_identity": [access], "aws_cloudfront_public_key": [signer],
                "aws_cloudfront_key_group": [group], "aws_cloudfront_realtime_log_config": [log]}
    values = {"function": f"name;Value={rewrite}", "origin_access_identity": "comment;Value=Downloads", "public_key": f"name;Value={name}",
              "key_group": "name;Value=fixture-group", "realtime_log_config": "name;Value=fixture-logs"}
    result = api_case(
        key, "cloudfront", "cloudfront", handle, expected=expected, discovery=list(lists),
        reads=[*reads, f"{api}/function/{rewrite}", f"{api}/get-realtime-log-config"],
        flags=[f"--filter=Type=cloudfront_{kind};Name={value}" for kind, value in values.items()])
    result["identity"] = identity
    return result
