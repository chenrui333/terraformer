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

New Relic
[retires the legacy alert channels API](https://docs.newrelic.com/eol/2026/07/eol-07-31-26-rest-api-v2/)
on July 31, 2027. Channel import keeps working until then. Policies and
conditions are not affected. Both `alert` and
`alert_channel` list channels, and the import stops if that request fails, even
with a filter for another type. Select the other groups to leave channels out:

```sh
./terraformer import newrelic --resources=alert_policy,alert_condition
./terraformer import newrelic --resources='*' --excludes=alert,alert_channel
```

Export any `newrelic_alert_channel` configuration that you need before that
date. The replacements are `newrelic_notification_destination`,
`newrelic_notification_channel` and `newrelic_workflow`. Terraformer does not
import them.

List of supported New Relic resources:

*   `alert`
    * `newrelic_alert_channel`
    * `newrelic_alert_condition`
    * `newrelic_alert_policy`
    * `newrelic_nrql_alert_condition`
*   `alert_channel`
    * `newrelic_alert_channel`
    * Channels with a key, webhook URL or webhook payload are skipped, or rejected if selected by exact ID. New Relic does not return most channel credentials; add them yourself.
*   `alert_condition`
    * `newrelic_alert_condition`
    * `newrelic_nrql_alert_condition`
*   `alert_policy`
    * `newrelic_alert_policy`
*   `infra`
    * `newrelic_infra_alert_condition`
*   `synthetics`
    * `newrelic_synthetics_monitor`
    * `newrelic_synthetics_script_monitor`
    * Scripted browser and API monitors use the second type. Filters take the entity GUID for it, and the monitor ID for the first. A filter for one of the types leaves the other out.
    * The script is written to configuration and state, with a warning. Keep credentials in New Relic secure credentials. A monitor whose script has a private key or a URL with a password is skipped, or rejected if selected by exact ID.
    * Monitors with a private location are skipped too, because the provider does not read private locations.
    * Terraformer 0.22 and earlier found scripted monitors as `newrelic_synthetics_monitor`, which Terraform rejects. The type and the ID of these monitors are new. Import into a new directory. If your state has them under the old type, remove them with `terraform state rm`, which does not change New Relic, before you use the new configuration.
*   `tags`
    * `newrelic_entity_tags`
    * One resource holds all tags of a synthetic monitor or alert condition. Filters take the entity GUID. `NEW_RELIC_ACCOUNT_ID` must be the account that owns them.
