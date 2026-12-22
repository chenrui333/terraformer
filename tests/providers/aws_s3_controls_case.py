# SPDX-License-Identifier: Apache-2.0
"""Bucket settings owned by standalone resources, read by virtual host."""

import json

from aws_api import ACCOUNT, REGION, XML, api_case


def case(key):
    # "docs" has no region in ListBuckets, so discovery must look it up.
    site, docs, elsewhere = "fixture-site", "fixture-docs", "fixture-elsewhere"
    s3 = f"s3.{REGION}.amazonaws.com"
    hosts = {f"{bucket}.{s3}": bucket for bucket in (site, docs)}
    control = f"{ACCOUNT}.s3-control.{REGION}.amazonaws.com"
    tag_paths = {f"/v20180820/tags/arn:aws:s3:::{bucket}": bucket for bucket in (site, docs)}
    owner = "1" * 64
    namespace = "http://s3.amazonaws.com/doc/2006-03-01/"
    logs = "fixture-logs"
    arn = f"arn:aws:%s:{REGION}:{ACCOUNT}:%s"
    topic, queue, function = arn % ("sns", "uploads"), arn % ("sqs", "uploads"), arn % ("lambda", "function:thumbnail")
    created = "s3:ObjectCreated:*"

    def ownership(value):
        return f"<OwnershipControls><Rule><ObjectOwnership>{value}</ObjectOwnership></Rule></OwnershipControls>"

    def key_filter(name, value):
        return (f"<Filter><S3Key><FilterRule><Name>{name}</Name><Value>{value}</Value></FilterRule></S3Key></Filter>")

    acl = f"""<AccessControlPolicy xmlns="{namespace}"><Owner><ID>{owner}</ID></Owner>
      <AccessControlList><Grant><Grantee xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance" xsi:type="CanonicalUser">
      <ID>{owner}</ID></Grantee><Permission>FULL_CONTROL</Permission></Grant></AccessControlList></AccessControlPolicy>"""
    configs = {
        site: {
            "acl": acl,
            "accelerate": "<AccelerateConfiguration><Status>Enabled</Status></AccelerateConfiguration>",
            "cors": """<CORSConfiguration>
              <CORSRule><ID>uploads</ID><AllowedHeader>*</AllowedHeader><AllowedMethod>PUT</AllowedMethod>
              <AllowedMethod>POST</AllowedMethod><AllowedOrigin>https://app.example.test</AllowedOrigin>
              <ExposeHeader>ETag</ExposeHeader><MaxAgeSeconds>3000</MaxAgeSeconds></CORSRule>
              <CORSRule><AllowedMethod>GET</AllowedMethod><AllowedOrigin>*</AllowedOrigin></CORSRule></CORSConfiguration>""",
            "logging": f"""<BucketLoggingStatus><LoggingEnabled><TargetBucket>{logs}</TargetBucket>
              <TargetPrefix>site/</TargetPrefix><TargetObjectKeyFormat><PartitionedPrefix>
              <PartitionDateSource>EventTime</PartitionDateSource></PartitionedPrefix></TargetObjectKeyFormat>
              </LoggingEnabled></BucketLoggingStatus>""",
            "notification": f"""<NotificationConfiguration>
              <TopicConfiguration><Id>to-topic</Id><Topic>{topic}</Topic><Event>s3:ObjectRemoved:*</Event></TopicConfiguration>
              <QueueConfiguration><Id>to-queue</Id><Queue>{queue}</Queue><Event>{created}</Event>
              {key_filter("Prefix", "incoming/")}</QueueConfiguration>
              <CloudFunctionConfiguration><Id>to-function</Id><CloudFunction>{function}</CloudFunction>
              <Event>{created}</Event>{key_filter("Suffix", ".png")}</CloudFunctionConfiguration>
              </NotificationConfiguration>""",
            "ownershipControls": ownership("BucketOwnerEnforced"),
            "requestPayment": "<RequestPaymentConfiguration><Payer>Requester</Payer></RequestPaymentConfiguration>",
            "versioning": "<VersioningConfiguration/>",
            "website": """<WebsiteConfiguration><IndexDocument><Suffix>index.html</Suffix></IndexDocument>
              <ErrorDocument><Key>errors/404.html</Key></ErrorDocument><RoutingRules><RoutingRule>
              <Condition><KeyPrefixEquals>old/</KeyPrefixEquals></Condition>
              <Redirect><ReplaceKeyPrefixWith>new/</ReplaceKeyPrefixWith></Redirect></RoutingRule></RoutingRules>
              </WebsiteConfiguration>""",
        },
        docs: {
            "acl": acl,
            # Unset acceleration and the default payer are not configuration.
            "accelerate": "<AccelerateConfiguration/>",
            "location": f'<LocationConstraint xmlns="{namespace}">{REGION}</LocationConstraint>',
            "logging": f"""<BucketLoggingStatus><LoggingEnabled><TargetBucket>{logs}</TargetBucket><TargetPrefix/>
              <TargetObjectKeyFormat><SimplePrefix/></TargetObjectKeyFormat></LoggingEnabled></BucketLoggingStatus>""",
            "notification": "<NotificationConfiguration><EventBridgeConfiguration/></NotificationConfiguration>",
            "ownershipControls": ownership("BucketOwnerPreferred"),
            "requestPayment": "<RequestPaymentConfiguration><Payer>BucketOwner</Payer></RequestPaymentConfiguration>",
            "versioning": "<VersioningConfiguration/>",
            # An empty replacement strips the prefix, so it must not be lost.
            "website": """<WebsiteConfiguration><IndexDocument><Suffix>index.html</Suffix></IndexDocument>
              <RoutingRules><RoutingRule><Condition><KeyPrefixEquals>docs/</KeyPrefixEquals></Condition>
              <Redirect><ReplaceKeyPrefixWith></ReplaceKeyPrefixWith></Redirect></RoutingRule></RoutingRules>
              </WebsiteConfiguration>""",
        },
    }
    configs[site]["location"] = configs[docs]["location"]
    missing = {
        "cors": "NoSuchCORSConfiguration", "encryption": "ServerSideEncryptionConfigurationNotFoundError",
        "lifecycle": "NoSuchLifecycleConfiguration", "object-lock": "ObjectLockConfigurationNotFoundError",
        "policy": "NoSuchBucketPolicy", "publicAccessBlock": "NoSuchPublicAccessBlockConfiguration",
        "replication": "ReplicationConfigurationNotFoundError",
    }
    collections = {
        "analytics": "Analytics", "intelligent-tiering": "IntelligentTiering",
        "inventory": "Inventory", "metrics": "Metrics",
    }

    def handle(method, host, path, query, body):
        if body:
            return None
        if host == control:
            if method != "GET" or path not in tag_paths or query:
                return None
            return 200, ("<ListTagsForResourceResult><Tags><Tag><Key>Bucket</Key>"
                         f"<Value>{tag_paths[path]}</Value></Tag></Tags></ListTagsForResourceResult>"), XML
        if path != "/":
            return None
        if host == s3:
            if method != "GET" or query.get("max-buckets") != ["1000"] or query.get("x-id") != ["ListBuckets"]:
                return None
            pages = {None: ([(elsewhere, "us-east-1"), (site, REGION)], "buckets-2"), "buckets-2": ([(docs, None)], None)}
            token = query.get("continuation-token", [None])[0]
            if token not in pages:
                return None
            buckets, following = pages[token]
            entries = "".join(f"<Bucket><Name>{name}</Name>" + (f"<BucketRegion>{region}</BucketRegion>" if region else "") +
                              "</Bucket>" for name, region in buckets)
            following = f"<ContinuationToken>{following}</ContinuationToken>" if following else ""
            return 200, f'<ListAllMyBucketsResult xmlns="{namespace}"><Buckets>{entries}</Buckets>{following}</ListAllMyBucketsResult>', XML
        bucket = hosts[host]
        if method == "HEAD" and not query:
            return 200, b"", {"x-amz-bucket-region": REGION}
        if method != "GET":
            return None
        for param, kind in collections.items():
            operation = f"ListBucket{kind}Configurations"
            if query == {param: [""], "x-id": [operation]}:
                return 200, f"<{operation}Result><IsTruncated>false</IsTruncated></{operation}Result>", XML
        if len(query) != 1:
            return None
        param, value = next(iter(query.items()))
        if value != [""]:
            return None
        if param in configs[bucket]:
            return 200, configs[bucket][param], XML
        if param in missing:
            return 404, f"<Error><Code>{missing[param]}</Code><Message>Not configured</Message></Error>", XML
        return None

    def request_name(host, path, query):
        if host in hosts:
            return f"{hosts[host]}?{next(iter(query), '')}"
        return "ListBuckets" if host == s3 else path

    def expect(condition, kind):
        if not condition:
            raise RuntimeError(f"lost {kind} settings")

    def identity(kind, attrs):
        bucket = attrs["bucket"]
        if kind == "aws_s3_bucket_ownership_controls":
            wanted = "BucketOwnerEnforced" if bucket == site else "BucketOwnerPreferred"
            expect(attrs["rule"] == [{"object_ownership": wanted}], kind)
        elif kind == "aws_s3_bucket_accelerate_configuration":
            expect(attrs["status"] == "Enabled", kind)
        elif kind == "aws_s3_bucket_request_payment_configuration":
            expect(attrs["payer"] == "Requester", kind)
        elif kind == "aws_s3_bucket_cors_configuration":
            uploads = next(rule for rule in attrs["cors_rule"] if rule["id"] == "uploads")
            expect(len(attrs["cors_rule"]) == 2 and sorted(uploads["allowed_methods"]) == ["POST", "PUT"]
                   and uploads["expose_headers"] == ["ETag"] and uploads["max_age_seconds"] == 3000, kind)
        elif kind == "aws_s3_bucket_logging":
            layout = attrs["target_object_key_format"][0]
            expect(attrs["target_bucket"] == logs and attrs["target_prefix"] == ("site/" if bucket == site else "")
                   and len(layout["partitioned_prefix"]) == (bucket == site)
                   and len(layout["simple_prefix"]) == (bucket == docs), kind)
        elif kind == "aws_s3_bucket_notification":
            if bucket == docs:
                expect(attrs["eventbridge"] is True and not attrs["queue"], kind)
            else:
                expect(attrs["queue"][0]["queue_arn"] == queue and attrs["queue"][0]["filter_prefix"] == "incoming/"
                       and attrs["queue"][0]["id"] == "to-queue" and attrs["topic"][0]["topic_arn"] == topic
                       and attrs["lambda_function"][0]["lambda_function_arn"] == function
                       and attrs["lambda_function"][0]["filter_suffix"] == ".png", kind)
        elif kind == "aws_s3_bucket_website_configuration":
            redirect = json.loads(attrs["routing_rules"])[0]["Redirect"]
            expect(redirect == {"ReplaceKeyPrefixWith": "new/" if bucket == site else ""}
                   and attrs["index_document"] == [{"suffix": "index.html"}], kind)
        return attrs["id"]

    both, controls = [docs, site], ["accelerate", "cors", "logging", "notification", "ownershipControls",
                                    "requestPayment", "website"]
    denied = ["ListBuckets", f"{docs}?location", *(f"{site}?{param}" for param in controls)]
    result = api_case(
        key, "s3", "s3", handle, extra_hosts=[*hosts, control],
        expected={"aws_s3_bucket": both, "aws_s3_bucket_accelerate_configuration": [site],
                  "aws_s3_bucket_cors_configuration": [site], "aws_s3_bucket_logging": both,
                  "aws_s3_bucket_notification": both, "aws_s3_bucket_ownership_controls": both,
                  "aws_s3_bucket_request_payment_configuration": [site], "aws_s3_bucket_website_configuration": both},
        discovery=denied, reads=[*tag_paths, f"{docs}?website", f"{docs}?logging"],
    )
    result["deny_individually"] = denied
    result["request_name"] = request_name
    result["denied"] = lambda message: (403, f"<Error><Code>AccessDenied</Code><Message>{message}</Message></Error>", XML)
    result["identity"] = identity
    return result
