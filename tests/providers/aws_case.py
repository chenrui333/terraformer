# SPDX-License-Identifier: Apache-2.0

import json
from urllib.parse import parse_qs


def case(key, account="123456789012"):
    region = "us-west-2"
    sts = f"sts.{region}.amazonaws.com"
    sqs = f"sqs.{region}.amazonaws.com"
    access = "TERRAFORMERTESTKEY01"
    secret = "terraformer-synthetic-sqs-signing-secret"
    prefix = "fixture-"
    queues = [f"https://{sqs}/{account}/{prefix}{name}" for name in ("jobs", "orders")]
    token = "page-2"
    identity = f"""<GetCallerIdentityResponse xmlns="https://sts.amazonaws.com/doc/2011-06-15/">
  <GetCallerIdentityResult>
    <Arn>arn:aws:iam::{account}:user/fixture</Arn>
    <UserId>AIDAFIXTUREEXAMPLE001</UserId>
    <Account>{account}</Account>
  </GetCallerIdentityResult>
  <ResponseMetadata><RequestId>11111111-2222-3333-4444-555555555555</RequestId></ResponseMetadata>
</GetCallerIdentityResponse>"""

    def route(method, host, path, query, headers, body):
        if method != "POST" or path != "/" or query or host not in (sqs, sts):
            return None
        auth = headers.get("Authorization", "")
        if not auth.startswith(f"AWS4-HMAC-SHA256 Credential={access}/"):
            return None
        if f"/{region}/{host.split('.')[0]}/aws4_request" not in auth:
            return None
        if host == sts:
            if parse_qs(body) == {b"Action": [b"GetCallerIdentity"], b"Version": [b"2011-06-15"]}:
                return 200, identity, {"Content-Type": "text/xml"}
            return None

        target = headers.get("X-Amz-Target")
        try:
            request = json.loads(body)
        except (ValueError, UnicodeDecodeError):
            return None
        if not isinstance(request, dict):
            return None
        content = {"Content-Type": "application/x-amz-json-1.0"}
        if target == "AmazonSQS.ListQueues":
            # SQS only returns a continuation token when the client sets MaxResults.
            limit = request.get("MaxResults")
            if type(limit) is not int or not 1 <= limit <= 1000 or request.get("QueueNamePrefix") != prefix:
                return None
            if "NextToken" not in request:
                return 200, {"QueueUrls": queues[:1], "NextToken": token}, content
            if request["NextToken"] == token:
                return 200, {"QueueUrls": queues[1:]}, content
            return None

        url = request.get("QueueUrl")
        if url not in queues:
            return None
        if target == "AmazonSQS.ListQueueTags":
            return 200, {"Tags": {"Environment": "fixture"}}, content
        if target != "AmazonSQS.GetQueueAttributes":
            return None
        names = request.get("AttributeNames")
        if names == ["Policy", "RedrivePolicy", "RedriveAllowPolicy"]:
            return 200, {"Attributes": {}}, content
        if names != ["All"]:
            return None
        return 200, {"Attributes": {
            "QueueArn": f"arn:aws:sqs:{region}:{account}:{url.rsplit('/', 1)[1]}",
            "VisibilityTimeout": "45" if url == queues[0] else "60",
            "MaximumMessageSize": "262144",
            "MessageRetentionPeriod": "345600",
            "DelaySeconds": "0",
            "ReceiveMessageWaitTimeSeconds": "10",
            "SqsManagedSseEnabled": "true",
            "CreatedTimestamp": "1700000000",
            "LastModifiedTimestamp": "1700000000",
            "ApproximateNumberOfMessages": "0",
            "ApproximateNumberOfMessagesNotVisible": "0",
            "ApproximateNumberOfMessagesDelayed": "0",
        }}, content

    return {
        # The CLI's explicit default profile takes precedence over environment credentials.
        "args": [key, "--resources=sqs", f"--regions={region}", "--profile="],
        "env": {
            "AWS_ACCESS_KEY_ID": access,
            "AWS_SECRET_ACCESS_KEY": secret,
            "AWS_EC2_METADATA_DISABLED": "true",
            "SQS_PREFIX": prefix,
        },
        "sensitive": [access, secret],
        "hosts": [sts, sqs],
        "expected": {"aws_sqs_queue": queues},
        "other_account": lambda: case(key, "210987654321")["route"],
        "discovery": ["AmazonSQS.ListQueues"],
        "reads": ["AmazonSQS.GetQueueAttributes", "AmazonSQS.ListQueueTags"],
        "route": route,
    }
