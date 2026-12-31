### Use with Cloudflare

Example using a Cloudflare API Key and corresponding email:
```bash
export CLOUDFLARE_API_KEY=[CLOUDFLARE_API_KEY]
export CLOUDFLARE_EMAIL=[CLOUDFLARE_EMAIL]
export CLOUDFLARE_ACCOUNT_ID=[CLOUDFLARE_ACCOUNT_ID]
./terraformer import cloudflare --resources=dns,firewall,ruleset,access,storage,settings
```

or using a Cloudflare API Token:

```bash
export CLOUDFLARE_API_TOKEN=[CLOUDFLARE_API_TOKEN]
export CLOUDFLARE_ACCOUNT_ID=[CLOUDFLARE_ACCOUNT_ID]
./terraformer import cloudflare --resources=dns,firewall,ruleset,access,storage,settings
```

The token needs read permission for every resource type of the services you
import. A missing permission stops the import. Types that your plan does not
include, or that are not enabled for the account, are logged and skipped.

With `CLOUDFLARE_ACCOUNT_ID` set, Terraformer reads zone configuration only
for zones listed under that account. Zones owned by other accounts or with
no account ID are skipped before any zone-specific requests. Without the
variable, zone discovery includes every zone the token can see.

The `settings` service sends 33 requests for each zone, 14 of them for
`cloudflare_zone_setting`. Cloudflare allows
[1,200 requests in five minutes](https://developers.cloudflare.com/fundamentals/api/reference/limits/),
which about 36 zones use up. Terraformer then waits, so an import of many zones
takes longer. An ID filter for a zone setting, such as
`--filter=zone_setting=min_tls_version`, reads only that setting.

List of supported Cloudflare services:

* `access`
  * `cloudflare_zero_trust_access_application`
  * `cloudflare_zero_trust_access_custom_page`
  * `cloudflare_zero_trust_access_group`
  * `cloudflare_zero_trust_access_identity_provider`
  * `cloudflare_zero_trust_access_infrastructure_target`
  * `cloudflare_zero_trust_access_mtls_certificate`
  * `cloudflare_zero_trust_access_policy`
  * `cloudflare_zero_trust_access_service_token`
  * `cloudflare_zero_trust_access_short_lived_certificate`
  * `cloudflare_zero_trust_access_tag`

  Applications with SCIM authentication are skipped, or rejected if selected by
  exact ID, because an update without the credential would lose it. Cloudflare
  does not return the client secret of an identity provider, and keeps it until
  you configure another.
* `account_member`
  * `cloudflare_account_member`
* `certificates`
  * `cloudflare_certificate_authorities_hostname_associations`
  * `cloudflare_certificate_pack`
  * `cloudflare_client_certificate`
  * `cloudflare_custom_hostname`
  * `cloudflare_custom_origin_trust_store`
  * `cloudflare_mtls_certificate`
  * `cloudflare_origin_ca_certificate`
* `connectivity`
  * `cloudflare_connectivity_directory_service`
* `dns`
  * `cloudflare_dns_record`
  * `cloudflare_zone`
* `email_routing`
  * `cloudflare_email_routing_address`
  * `cloudflare_email_routing_catch_all`
  * `cloudflare_email_routing_dns`
  * `cloudflare_email_routing_rule`
  * `cloudflare_email_routing_settings`

  Avoid importing `email_routing` with `dns` when you intend to manage Email Routing DNS records
  through `cloudflare_email_routing_dns`.
* `firewall`
  * `cloudflare_access_rule`
  * `cloudflare_zone_lockdown`
* `lists`
  * `cloudflare_list`
* `load_balancing`
  * `cloudflare_healthcheck`
  * `cloudflare_load_balancer`
  * `cloudflare_load_balancer_monitor`
  * `cloudflare_load_balancer_pool`

  Health checks and monitors with request headers other than common ones such as
  `Host` or `X-Forwarded-Proto` are skipped, or rejected if selected by exact
  ID, because a header can contain a credential.
* `logpush`
  * `cloudflare_logpush_job`
* `magic_wan`
  * `cloudflare_magic_wan_gre_tunnel`
  * `cloudflare_magic_wan_ipsec_tunnel`
  * `cloudflare_magic_wan_static_route`

  IPsec pre-shared keys are not imported. Cloudflare does not return them.
* `media_platform`
  * `cloudflare_image_variant`
  * `cloudflare_pipeline`
  * `cloudflare_pipeline_stream`

  `media_platform` requires `CLOUDFLARE_ACCOUNT_ID`. Pipeline streams with schema
  field types outside the Terraform provider's scalar/json validator are skipped.
* `network_edge`
  * `cloudflare_address_map`
  * `cloudflare_magic_network_monitoring_rule`
  * `cloudflare_magic_transit_site`
  * `cloudflare_magic_transit_site_acl`
  * `cloudflare_magic_transit_site_lan`
  * `cloudflare_magic_transit_site_wan`
  * `cloudflare_regional_hostname`
  * `cloudflare_spectrum_application`
  * `cloudflare_web3_hostname`
* `notifications`
  * `cloudflare_notification_policy`
  * `cloudflare_notification_policy_webhooks`
* `page_rule`
  * `cloudflare_page_rule`
* `pages`
  * `cloudflare_pages_domain`
  * `cloudflare_pages_project`

  Projects with an encrypted variable (`secret_text`) are skipped, or rejected
  if selected by exact name. Cloudflare returns an empty value, and an update
  would store it. Values of `plain_text` variables are written to configuration
  and state; review them for secrets.
* `ruleset`
  * `cloudflare_ruleset`
* `security`
  * `cloudflare_api_shield`
  * `cloudflare_api_shield_operation`
  * `cloudflare_cloud_connector_rules`
  * `cloudflare_custom_page_asset`
  * `cloudflare_custom_pages`
  * `cloudflare_email_security_block_sender`
  * `cloudflare_email_security_impersonation_registry`
  * `cloudflare_leaked_credential_check_rule`
  * `cloudflare_page_shield_policy`
  * `cloudflare_schema_validation_schemas`
  * `cloudflare_token_validation_config`
  * `cloudflare_token_validation_rules`
  * `cloudflare_user_agent_blocking_rule`
  * `cloudflare_vulnerability_scanner_credential_set`
  * `cloudflare_vulnerability_scanner_target_environment`

  `security` requires `CLOUDFLARE_ACCOUNT_ID` for account-scoped Email Security
  and custom page resources. Default Cloudflare custom pages are skipped; only
  customized pages are imported.
* `settings`
  * `cloudflare_account_dns_settings_internal_view`
  * `cloudflare_argo_smart_routing`
  * `cloudflare_argo_tiered_caching`
  * `cloudflare_authenticated_origin_pulls_settings`
  * `cloudflare_custom_hostname_fallback_origin`
  * `cloudflare_dns_firewall`
  * `cloudflare_dns_zone_transfers_acl`
  * `cloudflare_dns_zone_transfers_incoming`
  * `cloudflare_dns_zone_transfers_outgoing`
  * `cloudflare_dns_zone_transfers_peer`
  * `cloudflare_leaked_credential_check`
  * `cloudflare_logpull_retention`
  * `cloudflare_managed_transforms`
  * `cloudflare_regional_tiered_cache`
  * `cloudflare_tiered_cache`
  * `cloudflare_total_tls`
  * `cloudflare_universal_ssl_setting`
  * `cloudflare_url_normalization_settings`
  * `cloudflare_waiting_room_settings`
  * `cloudflare_zone_cache_reserve`
  * `cloudflare_zone_cache_variants`
  * `cloudflare_zone_dnssec`
  * `cloudflare_zone_hold`
  * `cloudflare_zone_setting`

  Account-scoped settings and DNS transfer resources require `CLOUDFLARE_ACCOUNT_ID`.
  Zone singleton settings are imported only when Terraformer can see durable, explicit
  user-owned configuration. Cloudflare defaults are skipped so generated Terraform does not
  claim ownership of unset account or zone settings. Generic zone settings use a conservative
  allowlist and require Cloudflare modification metadata before import.
* `storage`
  * `cloudflare_d1_database`
  * `cloudflare_queue`
  * `cloudflare_queue_consumer`
  * `cloudflare_r2_bucket`
  * `cloudflare_r2_bucket_cors`
  * `cloudflare_r2_bucket_event_notification`
  * `cloudflare_r2_bucket_lifecycle`
  * `cloudflare_r2_bucket_lock`
  * `cloudflare_r2_custom_domain`
  * `cloudflare_r2_data_catalog`
  * `cloudflare_workers_kv_namespace`
* `turnstile`
  * `cloudflare_turnstile_widget`
* `tunnel`
  * `cloudflare_zero_trust_tunnel_cloudflared`
  * `cloudflare_zero_trust_tunnel_cloudflared_route`
  * `cloudflare_zero_trust_tunnel_cloudflared_virtual_network`
* `waiting_room`
  * `cloudflare_waiting_room`
  * `cloudflare_waiting_room_event`
  * `cloudflare_waiting_room_rules`
* `web_analytics`
  * `cloudflare_web_analytics_site`
* `workers`
  * `cloudflare_worker`
  * `cloudflare_workers_cron_trigger`
  * `cloudflare_workers_custom_domain`
  * `cloudflare_workers_for_platforms_dispatch_namespace`
  * `cloudflare_workers_route`

  `workers` discovers zone routes (including patterns that bypass a Worker).
  Set `CLOUDFLARE_ACCOUNT_ID` to also import Worker configuration, custom
  domains, non-empty cron schedules and dispatch namespaces. Denied access to
  the account's Workers inventory fails the import rather than treating the
  account as empty. With the account ID set, routes come only from zones in that
  account. Omit it to import only routes, from every zone the token can read.

  `cloudflare_worker` manages settings such as observability, tags and the
  workers.dev subdomain, not the deployed code. Preview environment entries
  contain binding names and types only. Terraformer reads script names for
  schedules, not script bodies, version modules, script settings or secret values.
  Keep authored source, assets and secret bindings in your deployment system:
  provider 5.30.0 can read deployed bytes, but cannot recover the original
  source tree or write-only binding values from them.
* `zero_trust_device_dlp`
  * `cloudflare_zero_trust_dex_rule`
  * `cloudflare_zero_trust_dex_test`
  * `cloudflare_zero_trust_device_custom_profile`
  * `cloudflare_zero_trust_device_custom_profile_local_domain_fallback`
  * `cloudflare_zero_trust_device_default_profile`
  * `cloudflare_zero_trust_device_default_profile_local_domain_fallback`
  * `cloudflare_zero_trust_device_ip_profile`
  * `cloudflare_zero_trust_device_managed_networks`
  * `cloudflare_zero_trust_dlp_custom_entry`
  * `cloudflare_zero_trust_dlp_custom_profile`
  * `cloudflare_zero_trust_dlp_settings`

  DLP custom profiles with profile-owned `entries`, `shared_entries`, or active
  `context_awareness` are skipped because the Cloudflare provider marks those
  fields as no-refresh state.
* `zero_trust_gateway`
  * `cloudflare_zero_trust_dns_location`
  * `cloudflare_zero_trust_gateway_certificate`
  * `cloudflare_zero_trust_gateway_logging`
  * `cloudflare_zero_trust_gateway_pacfile`
  * `cloudflare_zero_trust_gateway_policy`
  * `cloudflare_zero_trust_gateway_proxy_endpoint`
  * `cloudflare_zero_trust_gateway_settings`
  * `cloudflare_zero_trust_list`
  * `cloudflare_zero_trust_network_hostname_route`

Unsupported and deferred Cloudflare import decisions are tracked in
[unsupported_resources.json](../providers/cloudflare/unsupported_resources.json).

### Many zones

Cloudflare allows each user 1,200 API requests in five minutes, and blocks the
user for five minutes after that. While Terraformer looks for resources, it stays
below this limit and waits when it is reached. If Cloudflare reports another
limit for you, Terraformer uses it. The Cloudflare provider plugin then reads
each resource by its own rules, and Terraformer does not count these requests. The `settings` service needs 33 requests for each zone, so 1,000 zones
take more than two hours. Other tools that use the same user share the limit.

### Firewall rules, filters and old rate limits

Cloudflare ended support for `cloudflare_firewall_rule`, `cloudflare_filter`
([notice](https://developers.cloudflare.com/waf/reference/legacy/firewall-rules-upgrade/))
and `cloudflare_rate_limit`
([notice](https://developers.cloudflare.com/waf/reference/legacy/old-rate-limiting/upgrade/))
on June 15, 2025, and converted the rules to rulesets. `firewall` no longer
imports them. Filters and saved plans that name these types stop with an error.

Import the converted rules from the zone:

```sh
./terraformer import cloudflare --resources=ruleset
```

| Old type | Replacement in `cloudflare_ruleset` |
| --- | --- |
| `cloudflare_firewall_rule` and its `cloudflare_filter` | `http_request_firewall_custom` phase |
| `cloudflare_rate_limit` | `http_ratelimit` phase |

One ruleset holds every rule of its phase. Rule IDs change, and `allow` and
`bypass` actions become `skip`. A rule that Cloudflare could not convert is
missing from the ruleset; ask your Cloudflare account team about it.

If your Terraform state still has the old types:

1. Import the ruleset and check that `terraform plan` shows no change for it.
2. Remove the old addresses with
   [`terraform state rm`](https://developer.hashicorp.com/terraform/cli/commands/state/rm).
   Use `-dry-run` first.
3. Only then delete the old blocks from your configuration, so that Terraform
   does not try to destroy them.
