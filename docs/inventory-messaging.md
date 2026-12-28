# AWS messaging inventory

Scan one account and region at a time with a full AWS build. Select both ends of a relationship to see whether the destination was observed. A link is not proof of ownership, delivery, or permission to publish.

```sh
terraformer inventory aws --profile audit --region us-east-1 --types aws_sqs_queue,aws_sns_topic,aws_sns_topic_subscription > queues.json
terraformer inventory aws --profile audit --region us-east-1 --types aws_cloudwatch_event_bus,aws_cloudwatch_event_rule > events.json
terraformer inventory aws --profile audit --region us-east-1 --types aws_msk_cluster,aws_msk_serverless_cluster,aws_msk_configuration > kafka.json
```

**The MSK example includes AWS Config projections.** Even successful projections write an incomplete snapshot and exit nonzero. Recording is optional and may lag or omit fields; an empty result is not evidence of absence. Select only the native list types for a scan without Config. A first-call denial is reported separately. Failed child reads, repeated pages and conflicting identities cannot establish completeness.

## Queues and topics

- `aws_sqs_queue` requires `sqs:ListQueues` and `sqs:GetQueueAttributes`. The scan requests named attributes only, never the queue policy. The snapshot compares FIFO status, content-based deduplication, visibility timeout, retention, delay, maximum message size, receive wait time and the maximum receive count. `encryption` is `SSE-KMS`, `SSE-SQS` or `(not set)`; the key ID is not recorded. The scan links a source queue to its same-region, same-account dead-letter queue. The observation ID is the ARN, **not** the Terraform state URL; [adoption](adoption.md#when-state-and-inventory-ids-differ) resolves the URL. Only canonical regional HTTPS queue URLs for the caller on `amazonaws.com` or `amazonaws.com.cn` are followed; other forms make the scan incomplete. URLs and policy documents are not exported.
- `aws_sns_topic` requires `sns:ListTopics` and records the topic ARN and FIFO status. `aws_sns_topic_subscription` also requires `sns:ListSubscriptionsByTopic`. It covers confirmed subscriptions on the scanned account's topics, not subscriptions to foreign topics. Lists can return `PendingConfirmation` or `Deleted` instead of an ARN; these rows are skipped. State can already contain the pending subscription ARN, so an unmatched owner is not evidence of absence. The subscription ARN uses the topic account; the owner classification describes the subscriber. Inventory also retains the protocol and topic link. Only SQS endpoints produce destination links, with the queue's own region and account. SNS returns endpoint strings in list responses; HTTP URLs, email addresses, phone numbers and other non-queue endpoints are discarded. No endpoint is contacted.

## EventBridge

- `aws_cloudwatch_event_bus` requires `events:ListEventBuses`. `aws_cloudwatch_event_rule` also requires `events:ListRules`. The default bus and service-managed rules are external observations. A bus records whether it has a resource policy, never the document. Rules link to their bus and compare enabled state and schedule expression, not patterns or descriptions. A rule with only a pattern has the schedule `(not set)`. Rule IDs are `rule` on the default bus and `bus/rule` elsewhere.
- `aws_cloudwatch_event_archive` requires `events:ListArchives`. It records the state and retention and links the event bus. A retention of `(not set)` keeps events indefinitely. Event patterns are not recorded.
- `aws_scheduler_schedule_group` and `aws_scheduler_schedule` require `scheduler:ListScheduleGroups` and `scheduler:ListSchedules`, respectively. A schedule is `group/name` and records its state and the service it invokes, with a link to a queue, topic, function, log group or bus. Universal targets are recorded as `aws-sdk:SERVICE`. The scan never calls `scheduler:GetSchedule`, which returns the target input, so the expression and time zone are not compared.
- Target inventory (`aws_cloudwatch_event_target`) is deferred. [AWS Config cannot select fields inside the targets array](https://repost.aws/knowledge-center/config-advanced-query-error). Both the whole array and `ListTargetsByRule` can return sensitive inputs, HTTP parameters and transformers. Inventory requests neither. A rule without observed destinations does not mean the rule has no targets.

## Amazon MSK

- `aws_msk_configuration` uses `kafka:ListConfigurations` for configuration ARNs, names and latest revision numbers. It does not fetch revision contents.
- `aws_msk_cluster` and `aws_msk_serverless_cluster` use `config:SelectResourceConfig` for `AWS::MSK::Cluster` and `AWS::MSK::ServerlessCluster`. Recorded subnet and security group links are inferred because shared networking can have another owner. Provisioned clusters compare broker count and link to a configuration only if Config records a typed relationship with its ARN. The [Config cluster schema](https://github.com/awslabs/aws-config-resource-schema/blob/master/config/properties/resource-types/AWS::MSK::Cluster.properties.json) does not expose the applied revision. Neither a matching name nor the latest available revision proves which configuration is active. Missing evidence does not imply default configuration. No native cluster response, broker endpoint, ZooKeeper connection string or SCRAM secret is requested.

Config observations have unknown ownership. Topic, subscription, cluster and configuration ARNs and bus names can match state identities. Queues match through the state URL, and rules through the bus and rule name. A scan with [`--inspect-tags`](inventory.md#reading-tags-for-adoption) lets [adoption](adoption.md) propose topics, buses, rules and schedule groups for explicit targets. No type recommends an import by itself. Equality of the selected metadata does not establish equivalent permissions, routing payloads or broker settings.
