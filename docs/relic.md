### Use with New Relic

Set `NEW_RELIC_API_KEY` and `NEW_RELIC_ACCOUNT_ID` in the environment.

```sh
./terraformer import newrelic --resources=alert,infra,synthetics
./terraformer import newrelic --resources=alert_policy --filter=alert_policy=12345
```

#### Region

Discovery and provider refresh use the same region. Select it with `--region`
or `NEW_RELIC_REGION`; the flag takes precedence and the default is `US`.

```sh
export NEW_RELIC_REGION=EU
./terraformer import newrelic --resources=alert,infra,synthetics
```

Names are case-insensitive: `US`, `EU`, `JP`, `GOV` (or `FEDRAMP`) and
`Staging`, as in the New Relic provider. Other values stop the import instead
of falling back to `US`. Alert and infrastructure discovery use REST API v2,
which New Relic
[does not offer in `JP`](https://github.com/newrelic/terraform-provider-newrelic/blob/v3.102.4/website/docs/r/alert_channel.html.markdown).

Saved plans record the discovery region, and replay does not read
`NEW_RELIC_REGION` again. Generated configuration contains neither the account
nor the region. Keep `NEW_RELIC_ACCOUNT_ID` and `NEW_RELIC_REGION` set when
you run Terraform, or add `account_id` and `region` to the provider block.

#### Alert groups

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
