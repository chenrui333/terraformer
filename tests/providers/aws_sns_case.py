# SPDX-License-Identifier: Apache-2.0
"""Topics, customized policies and subscriptions this account can manage."""

import json
from xml.sax.saxutils import escape

from aws_api import ACCOUNT, REGION, XML, adoptable, query_case


def case(key):
    prefix = f"arn:aws:sns:{REGION}:{ACCOUNT}:"
    alerts, orders = prefix + "fixture-alerts", prefix + "fixture-orders.fifo"
    generated = prefix + "fixture-20240102030405000000000001"
    foreign = "210987654321"
    queue = f"arn:aws:sqs:{REGION}:{ACCOUNT}:fixture-alerts"
    letters = f"arn:aws:sqs:{REGION}:{ACCOUNT}:fixture-dlq"
    function = f"arn:aws:lambda:{REGION}:{ACCOUNT}:function:fixture-notify"
    password, token = "****", "0123456789abcdef0123456789abcdef"

    def default_policy(topic):
        return {"Version": "2008-10-17", "Id": "__default_policy_ID", "Statement": [{
            "Sid": "__default_statement_ID", "Effect": "Allow", "Principal": {"AWS": "*"},
            "Action": ["SNS:GetTopicAttributes", "SNS:SetTopicAttributes", "SNS:AddPermission", "SNS:RemovePermission",
                       "SNS:DeleteTopic", "SNS:Subscribe", "SNS:ListSubscriptionsByTopic", "SNS:Publish"],
            "Resource": topic, "Condition": {"StringEquals": {"AWS:SourceOwner": ACCOUNT}},
        }]}

    # Console edits keep the default IDs, so only the content differs.
    custom = default_policy(alerts)
    custom["Statement"].append({
        "Sid": "TeamPublish", "Effect": "Allow", "Principal": {"AWS": f"arn:aws:iam::{ACCOUNT}:root"},
        "Action": "SNS:Publish", "Resource": alerts,
        "Condition": {"StringEquals": {"aws:ResourceTag/team": "${aws:PrincipalTag/team}"}},
    })
    topics = {
        alerts: {"Policy": json.dumps(custom), "DisplayName": "Fixture alerts", "KmsMasterKeyId": "alias/aws/sns"},
        orders: {"Policy": json.dumps(default_policy(orders)), "FifoTopic": "true",
                 "ContentBasedDeduplication": "true", "FifoThroughputScope": "MessageGroup"},
        generated: {"Policy": json.dumps(default_policy(generated))},
    }
    filter_policy = {"severity": ["high", {"prefix": "crit"}]}

    def subscription(topic, number, protocol, endpoint, owner=ACCOUNT, **attributes):
        arn = f"{topic}:00000000-1111-2222-3333-44444444444{number}"
        return {"SubscriptionArn": arn, "Owner": owner, "Protocol": protocol, "Endpoint": endpoint, "TopicArn": topic}, {
            "SubscriptionArn": arn, "Owner": owner, "Protocol": protocol, "Endpoint": endpoint, "TopicArn": topic,
            "RawMessageDelivery": "false", "PendingConfirmation": "false", "ConfirmationWasAuthenticated": "true",
            **attributes,
        }

    managed = [
        subscription(alerts, 0, "sqs", queue, RawMessageDelivery="true", FilterPolicy=json.dumps(filter_policy),
                     FilterPolicyScope="MessageAttributes",
                     RedrivePolicy=json.dumps({"deadLetterTargetArn": letters})),
        subscription(alerts, 1, "https", "https://alerts.example.test/hooks/sns"),
        subscription(generated, 2, "lambda", function),
    ]
    readable = {attributes["SubscriptionArn"]: attributes for _, attributes in managed}
    # Never read: another account's, unconfirmed, or carrying a credential.
    pending = {**managed[1][0], "SubscriptionArn": "PendingConfirmation"}
    excluded = [
        subscription(alerts, 3, "sqs", f"arn:aws:sqs:{REGION}:{foreign}:partner", owner=foreign)[0],
        subscription(alerts, 4, "https", f"https://hook:{password}@alerts.example.test/sns")[0],
        subscription(alerts, 5, "https", f"https://events.example.test/integration/{token}/enqueue")[0],
    ]
    subscriptions = {
        alerts: ([managed[0][0], excluded[0], pending], [excluded[1], managed[1][0], excluded[2]]),
        orders: ([],), generated: ([managed[2][0]],),
    }

    def members(name, items):
        body = "".join("<member>" + "".join(f"<{k}>{escape(v)}</{k}>" for k, v in item.items()) + "</member>" for item in items)
        return f"<{name}>{body}</{name}>"

    def entries(attributes):
        body = "".join(f"<entry><key>{k}</key><value>{escape(v)}</value></entry>" for k, v in attributes.items())
        return f"<Attributes>{body}</Attributes>"

    def paged(name, pages, token):
        index = {None: 0, "page-2": 1}.get(token, len(pages))
        if index >= len(pages):
            return None
        following = "<NextToken>page-2</NextToken>" if index + 1 < len(pages) else ""
        return members(name, pages[index]) + following

    def respond(action, params):
        if action == "ListTopics":
            token = params.pop("NextToken", None)
            pages = ([{"TopicArn": alerts}], [{"TopicArn": orders}, {"TopicArn": generated}])
            return None if params else paged("Topics", pages, token)
        if action == "ListSubscriptionsByTopic":
            token = params.pop("NextToken", None)
            topic = params.pop("TopicArn", None)
            return None if params or topic not in subscriptions else paged("Subscriptions", subscriptions[topic], token)
        if len(params) != 1:
            return None
        field, arn = next(iter(params.items()))
        if action == "GetTopicAttributes" and field == "TopicArn" and arn in topics:
            return entries({"TopicArn": arn, "Owner": ACCOUNT, "DisplayName": "", "SubscriptionsConfirmed": "1",
                            "SubscriptionsPending": "0", "SubscriptionsDeleted": "0", **topics[arn]})
        if action == "GetDataProtectionPolicy" and field == "ResourceArn" and arn in topics and arn != orders:
            return "<DataProtectionPolicy></DataProtectionPolicy>"
        if action == "ListTagsForResource" and field == "ResourceArn" and arn in topics:
            return "<Tags><member><Key>Environment</Key><Value>fixture</Value></member></Tags>"
        if action == "GetSubscriptionAttributes" and field == "SubscriptionArn" and arn in readable:
            return entries(readable[arn])
        return None

    def identity(kind, attrs):
        if kind == "aws_sns_topic_policy":
            if json.loads(attrs["policy"]) != custom or attrs["arn"] != alerts:
                raise RuntimeError("lost customized topic policy")
        elif kind == "aws_sns_topic" and attrs["id"] == orders:
            if not attrs["fifo_topic"] or not attrs["content_based_deduplication"]:
                raise RuntimeError("lost FIFO settings")
        elif kind == "aws_sns_topic_subscription":
            source = readable[attrs["id"]]
            if (attrs["topic_arn"], attrs["protocol"], attrs["endpoint"]) != (
                    source["TopicArn"], source["Protocol"], source["Endpoint"]):
                raise RuntimeError("lost subscription endpoint")
            if attrs["protocol"] == "sqs" and (not attrs["raw_message_delivery"]
                                               or json.loads(attrs["filter_policy"]) != filter_policy):
                raise RuntimeError("lost subscription delivery settings")
        return attrs["id"]

    discovery = ["ListTopics", "GetTopicAttributes", "GetDataProtectionPolicy", "ListSubscriptionsByTopic"]
    result = query_case(
        key, "sns", "sns", respond,
        expected={"aws_sns_topic": sorted(topics), "aws_sns_topic_policy": [alerts],
                  "aws_sns_topic_subscription": sorted(readable)},
        discovery=discovery, reads=["GetTopicAttributes", "ListTagsForResource", "GetSubscriptionAttributes"],
    )
    result["sensitive"] = [*result["sensitive"], password + "@alerts", token]
    result["denied"] = lambda message: (403, ("<ErrorResponse><Error><Type>Sender</Type><Code>AuthorizationError</Code>"
                                              f"<Message>{message}</Message></Error></ErrorResponse>"), XML)
    result["identity"] = identity
    # The colons belong to the ID, so it needs quotes.
    result["missing_filter"] = f"sns_topic='{prefix}fixture-absent'"
    return adoptable(result, {"aws_sns_topic": sorted(topics)}, inspect_tags=True)
