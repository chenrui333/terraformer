// SPDX-License-Identifier: Apache-2.0

package inventory

func init() {
	const partition = `arn:aws(?:-[a-z0-9]+)*:`
	const scope = `[a-z0-9-]+:[0-9]{12}:`
	const uuid = `[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`
	const topic = partition + `sns:` + scope + `(?:[A-Za-z0-9_-]{1,256}|[A-Za-z0-9_-]{1,251}\.fifo)`
	const kafka = partition + `kafka:` + scope
	// Queue ARNs join across services. Provider state holds a URL instead,
	// which adoption resolves to the ARN.
	register("aws_sqs_queue", "sqs", `^`+partition+`sqs:`+scope+`(?:[A-Za-z0-9_-]{1,80}|[A-Za-z0-9_-]{1,75}\.fifo)$`, "fifo_queue max_receive_count visibility_timeout_seconds message_retention_seconds delay_seconds max_message_size receive_wait_time_seconds encryption content_based_deduplication", 0)
	register("aws_sns_topic", "sns", `^`+topic+`$`, "fifo_topic", importByID)
	register("aws_sns_topic_subscription", "sns", `^`+topic+`:`+uuid+`$`, "protocol", 0)
	register("aws_cloudwatch_event_bus", "cloudwatch", `^[A-Za-z0-9_.-]+(?:/[A-Za-z0-9_.-]+)*$`, "policy_attached", importByID)
	// Rules on the default bus omit its name. Only partner buses have slashes.
	register("aws_cloudwatch_event_rule", "cloudwatch", `^(?:(?:[A-Za-z0-9_.-]{1,256}|aws\.partner(?:/[A-Za-z0-9_.-]+){2,})/)?[A-Za-z0-9_.-]{1,64}$`, "state schedule_expression", importByID)
	cluster := `^` + kafka + `cluster/[A-Za-z0-9-]{1,64}/` + uuid + `(?:-[0-9]+)?$`
	register("aws_msk_cluster", "msk", cluster, "number_of_broker_nodes", 0)
	register("aws_msk_serverless_cluster", "msk", cluster, "", 0)
	register("aws_msk_configuration", "msk", `^`+kafka+`configuration/[A-Za-z0-9._-]{1,128}/[A-Za-z0-9_-]{1,128}$`, "latest_revision", 0)
}
