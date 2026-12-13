### Use with New Relic

Set `NEW_RELIC_API_KEY` and `NEW_RELIC_ACCOUNT_ID` in the environment.

```sh
./terraformer import newrelic --resources=alert,infra,synthetics
./terraformer import newrelic --resources=alert_policy --filter=alert_policy=12345
```

Use `alert` for all three alert groups or select individual groups by their
underscored names. Do not combine `alert` with its individual groups.

List of supported New Relic resources:

*   `alert`
    * `newrelic_alert_channel`
    * `newrelic_alert_condition`
    * `newrelic_alert_policy`
    * `newrelic_nrql_alert_condition`
*   `alert_channel`
    * `newrelic_alert_channel`
*   `alert_condition`
    * `newrelic_alert_condition`
    * `newrelic_nrql_alert_condition`
*   `alert_policy`
    * `newrelic_alert_policy`
*   `infra`
    * `newrelic_infra_alert_condition`
*   `synthetics`
    * `newrelic_synthetics_monitor`
*   `tags`
    * `newrelic_entity_tags`
