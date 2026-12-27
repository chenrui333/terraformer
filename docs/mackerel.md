### Use with Mackerel

Set `MACKEREL_API_KEY` in the environment.

```bash
 ./terraformer import mackerel --resources=service
 ./terraformer import mackerel --resources=service --filter=service=name1:name2:name4
 ./terraformer import mackerel --resources=aws_integration --filter=aws_integration=id1:id2:id4
```

List of supported Mackerel services:

*   `alert_group_setting`
    * `mackerel_alert_group_setting`
*   `aws_integration`
    * `mackerel_aws_integration`
        * Sensitive field `secret_key` is not generated and needs to be manually set
        * `external_id` is generated. AWS does not treat it as a secret.
*   `channel`
    * `mackerel_channel`
        * Only email channels with events are imported. Slack, webhook and Google Chat channels are skipped, or rejected if selected by exact ID, because their required URL can be a credential. Other channel types are skipped or rejected in the same way.
*   `downtime`
    * `mackerel_downtime`
*   `monitor`
    * `mackerel_monitor`
        * External monitors with request headers such as `Authorization` are skipped, or rejected if selected by exact ID. Common headers without credentials, such as `Cache-Control`, are imported.
*   `notification_group`
    * `mackerel_notification_group`
*   `role`
    * `mackerel_role`
*   `service`
    * `mackerel_service`