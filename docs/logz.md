### Use with Logz.io

Use `logzio/logzio` **1.19.0 or newer** and set `LOGZIO_API_TOKEN` in your
environment. Terraformer uses `LOGZIO_BASE_URL` for discovery and passes it
to the plugin as `custom_api_url` for refresh. The default is `https://api.logz.io`.
For a different endpoint, also set `LOGZIO_CUSTOM_API_URL` when running Terraform
on the generated files. Neither the token nor the endpoint is written to them.

```sh
export LOGZIO_BASE_URL=https://api-eu.logz.io
export LOGZIO_CUSTOM_API_URL="$LOGZIO_BASE_URL"
./terraformer import logzio -r=alerts,alert_notification_endpoints
./terraformer import logzio -r=alerts --filter=alert_v2=123456
```

`alerts` discovers log alerts from `/v2/alerts` by numeric ID, not unified
or Grafana alerts. The provider removed `logzio_alert` in 1.10.0. Regenerate
old import plans and reconcile existing state before adopting the new addresses;
do not manage the same alert under both types.

List of supported Logz.io resources:

*   `alert_notification_endpoints`
    * `logzio_endpoint`
    * BigPanda, Datadog, Opsgenie, PagerDuty, ServiceNow and VictorOps endpoints are skipped, or rejected if selected by exact ID, because the provider requires their credential. The same applies to Slack and Microsoft Teams endpoints, whose URL is a credential, and to custom endpoints with a credential in the URL or with headers such as `Authorization`.
*   `alerts`
    * `logzio_alert_v2`
