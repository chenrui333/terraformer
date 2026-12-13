### Use with [Grafana](https://grafana.com)

This provider uses the [terraform-provider-grafana](https://registry.terraform.io/providers/grafana/grafana/latest).

#### Example

```
GRAFANA_AUTH=api_token GRAFANA_URL=https://stack.grafana.net ./terraformer import grafana -r=grafana_dashboard // Import with Grafana API token
GRAFANA_AUTH=username:password GRAFANA_URL=https://stack.grafana.net ./terraformer import grafana -r=grafana_dashboard // Import with HTTP basic auth
```

#### Configuration

| Env variable               | Description | Required | Default |
| -------------------------- | -------------------------------------------------------------------- | --- | - |
| GRAFANA_AUTH               | API token or HTTP basic auth (if pattern is `username:password`)     | yes | - |
| GRAFANA_URL                | URL to the Grafana instance, e.g. https://stack.grafana.net          | yes | - |
| GRAFANA_ORG_ID             | Grafana organisation ID                                              | no  | 1 |
| HTTPS_TLS_KEY              | Path to TLS key file                                                 | no  | - |
| HTTPS_TLS_CERT             | Path to TLS cert file                                                | no  | - |
| HTTPS_CA_CERT              | Path to CA cert file                                                 | no  | - |
| HTTPS_INSECURE_SKIP_VERIFY | Whether to skip TLS certificate validation (1 for true, 0 for false) | no  | 0 |

The generated `provider.tf` omits `auth` and `tls_key`. When running Terraform against the generated code, set `GRAFANA_AUTH` and, if needed, `GRAFANA_TLS_KEY` (the Terraform provider does not read `HTTPS_TLS_KEY`).

Use a Grafana server with paginated search (Grafana 6.2 or newer).
Repeated pages stop the import rather than silently omitting objects.
With `grafana/grafana` 5.2.0, discovery selects objects by UID (for example,
`--filter=dashboard=my-uid`), not by title, slug or numeric folder ID.
The plugin records `orgID:UID` in state. Numeric-only folder UIDs cannot be
distinguished from legacy numeric IDs and stop the import. Use a new output
directory per Grafana stack and organization. Reconcile old addresses by UID
before switching: dashboards now embed the provider's refreshed `config_json`
instead of writing a separate slug-based file. Protect configuration like state; it may contain
sensitive user-defined content.

| Service selector | Managed resource | Filter key |
| --- | --- | --- |
| `grafana_dashboard` | `grafana_dashboard` | `dashboard` |
| `grafana_folder` | `grafana_folder` | `folder` |
