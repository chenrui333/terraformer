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
        * Sensitive field `external_id` is not generated and needs to be manually set
*   `channel`
    * `mackerel_channel`
*   `downtime`
    * `mackerel_downtime`
*   `monitor`
    * `mackerel_monitor`
*   `notification_group`
    * `mackerel_notification_group`
*   `role`
    * `mackerel_role`
*   `service`
    * `mackerel_service`