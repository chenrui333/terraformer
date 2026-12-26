// SPDX-License-Identifier: Apache-2.0

package inventory

import "github.com/chenrui333/terraformer/internal/lazyregexp"

func init() {
	const partition = `arn:aws(?:-[a-z0-9]+)*:`
	const scope = `[a-z0-9-]+:[0-9]{12}:`
	const uuid = `[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`
	const topic = partition + `sns:` + scope + `(?:[A-Za-z0-9_-]{1,256}|[A-Za-z0-9_-]{1,251}\.fifo)`
	const kafka = partition + `kafka:` + scope
	// Queue ARNs join across services. Provider state holds a URL instead,
	// which adoption resolves to the ARN.
	Register("aws_sqs_queue", Capability{Service: "sqs", StateID: lazyregexp.New(`^` + partition + `sqs:` + scope + `(?:[A-Za-z0-9_-]{1,80}|[A-Za-z0-9_-]{1,75}\.fifo)$`), Fields: []string{"fifo_queue", "max_receive_count",
		"visibility_timeout_seconds", "message_retention_seconds", "delay_seconds", "max_message_size", "receive_wait_time_seconds", "encryption", "content_based_deduplication"}})
	Register("aws_sns_topic", Capability{Service: "sns", StateID: lazyregexp.New(`^` + topic + `$`), Fields: []string{"fifo_topic"}})
	Register("aws_sns_topic_subscription", Capability{Service: "sns", StateID: lazyregexp.New(`^` + topic + `:` + uuid + `$`), Fields: []string{"protocol"}})
	Register("aws_cloudwatch_event_bus", Capability{Service: "cloudwatch", Fields: []string{"policy_attached"}, StateID: lazyregexp.New(`^[A-Za-z0-9_.-]+(?:/[A-Za-z0-9_.-]+)*$`)})
	// Rules on the default bus omit its name. Only partner buses have slashes.
	Register("aws_cloudwatch_event_rule", Capability{Service: "cloudwatch", StateID: lazyregexp.New(`^(?:(?:[A-Za-z0-9_.-]{1,256}|aws\.partner(?:/[A-Za-z0-9_.-]+){2,})/)?[A-Za-z0-9_.-]{1,64}$`), Fields: []string{"state", "schedule_expression"}})
	cluster := lazyregexp.New(`^` + kafka + `cluster/[A-Za-z0-9-]{1,64}/` + uuid + `(?:-[0-9]+)?$`)
	Register("aws_msk_cluster", Capability{Service: "msk", StateID: cluster, Fields: []string{"number_of_broker_nodes"}})
	Register("aws_msk_serverless_cluster", Capability{Service: "msk", StateID: cluster})
	Register("aws_msk_configuration", Capability{Service: "msk", StateID: lazyregexp.New(`^` + kafka + `configuration/[A-Za-z0-9._-]{1,128}/[A-Za-z0-9_-]{1,128}$`), Fields: []string{"latest_revision"}})
}
