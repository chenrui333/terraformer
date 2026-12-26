# AWS messaging inventory

Scan one account and region at a time with a full AWS build. Select both ends of a relationship to see whether the destination was observed. A link is not proof of ownership, delivery, or permission to publish.

```sh
terraformer inventory aws --profile audit --region us-east-1 --types aws_sqs_queue,aws_sns_topic,aws_sns_topic_subscription > queues.json
terraformer inventory aws --profile audit --region us-east-1 --types aws_cloudwatch_event_bus,aws_cloudwatch_event_rule > events.json
terraformer inventory aws --profile audit --region us-east-1 --types aws_msk_cluster,aws_msk_serverless_cluster,aws_msk_configuration > kafka.json
```

**The MSK example includes AWS Config projections.** Even successful projections write an incomplete snapshot and exit nonzero. Recording is optional and may lag or omit fields; an empty result is not evidence of absence. Select only the native list types for a scan without Config. A first-call denial is reported separately. Failed child reads, repeated pages and conflicting identities cannot establish completeness.

## Queues and topics

- `aws_sqs_queue` requires `sqs:ListQueues` and `sqs:GetQueueAttributes`. Only the queue ARN and redrive policy are requested. The snapshot compares FIFO status and the maximum receive count, and links a source queue to its same-region, same-account dead-letter queue. The observation ID is the ARN, **not** the Terraform state URL; [adoption](adoption.md#when-state-and-inventory-ids-differ) resolves the URL. Only canonical regional HTTPS queue URLs for the caller on `amazonaws.com` or `amazonaws.com.cn` are followed; other forms make the scan incomplete. URLs and policy documents are not exported.
- `aws_sns_topic` requires `sns:ListTopics` and records the topic ARN and FIFO status. `aws_sns_topic_subscription` also requires `sns:ListSubscriptionsByTopic`. It covers confirmed subscriptions on the scanned account's topics, not subscriptions to foreign topics. Lists can return `PendingConfirmation` or `Deleted` instead of an ARN; these rows are skipped. State can already contain the pending subscription ARN, so an unmatched owner is not evidence of absence. The subscription ARN uses the topic account; the owner classification describes the subscriber. Inventory also retains the protocol and topic link. Only SQS endpoints produce destination links, with the queue's own region and account. SNS returns endpoint strings in list responses; HTTP URLs, email addresses, phone numbers and other non-queue endpoints are discarded. No endpoint is contacted.

## EventBridge

- `aws_cloudwatch_event_bus` requires `events:ListEventBuses`. `aws_cloudwatch_event_rule` also requires `events:ListRules`. The default bus and service-managed rules are external observations. Rules link to their bus and compare enabled state, not patterns, descriptions or schedules. Rule IDs are `rule` on the default bus and `bus/rule` elsewhere.
- Target inventory (`aws_cloudwatch_event_target`) is deferred. [AWS Config cannot select fields inside the targets array](https://repost.aws/knowledge-center/config-advanced-query-error). Both the whole array and `ListTargetsByRule` can return sensitive inputs, HTTP parameters and transformers. Inventory requests neither. A rule without observed destinations does not mean the rule has no targets.

## Amazon MSK

- `aws_msk_configuration` uses `kafka:ListConfigurations` for configuration ARNs, names and latest revision numbers. It does not fetch revision contents.
- `aws_msk_cluster` and `aws_msk_serverless_cluster` use `config:SelectResourceConfig` for `AWS::MSK::Cluster` and `AWS::MSK::ServerlessCluster`. Recorded subnet and security group links are inferred because shared networking can have another owner. Provisioned clusters compare broker count and link to a configuration only if Config records a typed relationship with its ARN. The [Config cluster schema](https://github.com/awslabs/aws-config-resource-schema/blob/master/config/properties/resource-types/AWS::MSK::Cluster.properties.json) does not expose the applied revision. Neither a matching name nor the latest available revision proves which configuration is active. Missing evidence does not imply default configuration. No native cluster response, broker endpoint, ZooKeeper connection string or SCRAM secret is requested.

Config observations have unknown ownership. Topic, subscription, cluster and configuration ARNs and bus names can match state identities. Queues match through the state URL, and rules through the bus and rule name. None of these types automatically recommends an import. Equality of the selected metadata does not establish equivalent permissions, routing payloads or broker settings.
