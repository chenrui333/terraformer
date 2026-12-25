// SPDX-License-Identifier: Apache-2.0

package inventory

import "regexp"

func init() {
	const partition = `arn:aws(?:-[a-z0-9]+)*:`
	const scope = `[a-z0-9-]+:[0-9]{12}:`
	const uuid = `[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`
	const topic = partition + `sns:` + scope + `(?:[A-Za-z0-9_-]{1,256}|[A-Za-z0-9_-]{1,251}\.fifo)`
	const kafka = partition + `kafka:` + scope
	// Queue ARNs join across services without storing provider state URLs.
	Register("aws_sqs_queue", Capability{Service: "sqs", Fields: []string{"fifo_queue", "max_receive_count"}})
	Register("aws_sns_topic", Capability{Service: "sns", StateID: regexp.MustCompile(`^` + topic + `$`), Fields: []string{"fifo_topic"}})
	Register("aws_sns_topic_subscription", Capability{Service: "sns", StateID: regexp.MustCompile(`^` + topic + `:` + uuid + `$`), Fields: []string{"protocol"}})
	Register("aws_cloudwatch_event_bus", Capability{Service: "cloudwatch", StateID: regexp.MustCompile(`^[A-Za-z0-9_.-]+(?:/[A-Za-z0-9_.-]+)*$`)})
	// Do not equate composite inventory IDs with provider-generated target IDs.
	Register("aws_cloudwatch_event_rule", Capability{Service: "cloudwatch", Fields: []string{"state"}})
	Register("aws_cloudwatch_event_target", Capability{Service: "cloudwatch"})
	cluster := regexp.MustCompile(`^` + kafka + `cluster/[A-Za-z0-9-]{1,64}/` + uuid + `(?:-[0-9]+)?$`)
	Register("aws_msk_cluster", Capability{Service: "msk", StateID: cluster, Fields: []string{"configuration_revision", "number_of_broker_nodes"}})
	Register("aws_msk_serverless_cluster", Capability{Service: "msk", StateID: cluster})
	Register("aws_msk_configuration", Capability{Service: "msk", StateID: regexp.MustCompile(`^` + kafka + `configuration/[A-Za-z0-9._-]{1,128}/[A-Za-z0-9_-]{1,128}$`), Fields: []string{"latest_revision"}})
}
