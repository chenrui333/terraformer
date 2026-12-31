# Terraformer Provider Architecture

## Purpose

This document captures Terraformer provider architecture and lifecycle patterns
for adding and maintaining providers. It is a repo-level guide for the common
wiring, generator, importability, and close-out decisions that provider work
should make explicit.

Use it with the provider-specific docs in `docs/<name>.md` and the unsupported
resource metadata convention in
[unsupported-resources.md](unsupported-resources.md). It does not replace
provider-specific investigation or tests.

## Provider lifecycle

1. Provider planning / tracking issue: define the provider, service families,
   resource buckets, authentication expectations, and known importability risks.
2. Provider skeleton: add the provider directory, command, provider-source
   mapping, registration, docs shell, and wiring tests together.
3. First importable resource: land a small resource or service that proves
   discovery, import ID seeding, refresh, generated HCL, filters, and tests.
4. Feature-gap lanes: split broad providers into focused lanes by service family
   or import shape. Kafka topics and ACLs, Datadog resource families, and
   Cloudflare account/zone/storage lanes are examples of lane-sized work.
5. Unsupported/deferred metadata: record evidence-backed resources that should
   not be imported broadly yet in provider-local `unsupported_resources.json`.
6. Close-out audit: compare code registration, docs, unsupported metadata, issue
   buckets, and stale or superseded PR branches before claiming a lane or
   tracking issue is complete.
7. Long-term maintenance: keep provider docs, provider-source mappings, tests,
   unsupported metadata, and Terraform provider version expectations aligned as
   upstream provider behavior changes.

## New provider wiring checklist

- Provider directory under `providers/<name>`.
- Provider command under `cmd/provider_cmd_<name>.go`.
- In the command file, use `//go:build !tfm_select || tfm_<name>` and
  register the command and generator together with `registerProvider`.
- Provider source mapping in `internal/provideraddr/source.go`.
- Provider source tests in `terraformutils/provider_source_test.go`.
- Provider and service registration tests.
- Docs page under `docs/<name>.md`.
- README provider list update when the provider should appear in the supported
  provider list.
- Optional `unsupported_resources.json` only after evidence-backed unsupported
  or deferred resources exist.

## Generator and service architecture

Service keys in `GetSupportedService()` map CLI `--resources=` values to
Terraform resource generators. For example, Kafka registers `topics` and `acls`
as service keys, while larger providers such as Cloudflare and Datadog group
many Terraform resources behind service-family generators.

Generators should discover remote resources with the provider or domain API.
They should then seed Terraform-provider-compatible import IDs and any required
refresh fields into Terraformer resources. The generated HCL and state must be
refreshable by the upstream Terraform provider.

Apply filters at the service scope before broad, expensive, or
permission-sensitive reads when the API supports scoped reads. Filters should
select or narrow the discovered resources; they should not rewrite global IDs or
normalize provider-facing import IDs destructively.

When a service key covers multiple Terraform resource types, keep discovery and
filter decisions aligned with both naming layers:

- Normalize typed filters between Terraformer service keys and Terraform
  resource names before deciding which loaders to run.
- Treat typed filters for other service families as unrelated to the current
  service; they should not disable this service's normal discovery path after
  service-local filter cleanup.
- Gate child, add-on, and association discovery behind matching parent or
  resource filters and known parent scope so filtered imports do not call
  unrelated APIs or emit helper resources.
- Route global, account-scoped, and effectively regional-once resources through
  one control-plane scope and de-duplicate output across requested regions.
- Keep gap inventory tooling aligned with service aliases or override mappings
  when new service families group resources under non-obvious names.
- Provider docs for multi-resource service-family generators should list the
  emitted Terraform resource types, grouped discovery buckets, and any aliases
  or override mappings used to connect service keys to those groups.

For resources that cross accounts, regions, or ownership roles, model ownership
separately from visibility:

- Do not infer accepter, handshake, proposal, or action-resource ownership from
  discovered accepted relationships.
- Distinguish owner-side and accepter-side resources, and skip or defer cases
  where proposal IDs, acceptance context, or owner identity cannot be
  reconstructed.
- Preserve ARNs, canonical state IDs, or other globally unique identities when
  the Terraform provider importer or read path requires them.
- When a supported import intentionally omits authored fields that the provider
  importer or read path cannot recover, document the omitted fields and the
  operator follow-up needed to restore them. Skip or defer the resource when
  those values are required for refreshable, valid HCL.

## Importability decision model

- Full-list import: use when safe list and read APIs exist and Terraformer can
  reconstruct refreshable configuration for every discovered resource.
- Filter-only import: use when no safe broad list API exists, but explicit ID or
  name import is useful, provider-supported, and refreshable.
- Singleton import: use when the provider has a stable singleton ID and the
  refresh context is known. Gate settings resources on explicit user-owned
  configuration, not on effective platform defaults alone.
- Deferred/unsupported: use when a resource is not safely discoverable, has no
  usable import path, represents runtime data or lifecycle actions, is
  high-cardinality row/item/event data, is provider-managed, requires
  secret/write-only fields, or has an unreconstructable body, source, or config.

## Import ID and naming rules

- Preserve upstream Terraform provider import IDs exactly.
- Do not destructively normalize composite, tuple, or delimiter-sensitive IDs.
- Generate Terraform resource names from the full resource identity.
- Add short hashes when name collisions are plausible.
- Skip or defer values that cannot be represented by upstream import syntax.

Kafka ACLs are a useful example: their pipe-delimited tuple IDs must match the
Mongey/kafka importer, and tuple values containing literal `|` characters are
deferred because the importer has no escaping form.

## Sensitive data rules

Terraformer must not export or synthesize these values:

- Passwords.
- Private keys.
- API keys or app keys.
- OAuth tokens.
- Session tokens.
- Kubeconfig contents.
- SCRAM or SASL secrets.
- Repository credentials.
- Rendered secret data.

Use environment variables, profiles, provider configuration, or manual follow-up
instead. Refresh-time provider configuration may carry secrets when the provider
requires them, but generated provider data and generated resources must remain
secret-free.

Diagnostics must not dump resource attributes or serialized configuration.
Report resource addresses and error context without credential-bearing values.

After refresh, Terraformer warns about each sensitive value that is left in
configuration or state. The warning has the resource address and the path, not
the value. State records the same paths as Terraform does, so later plans hide
these values.

`internal/credentials/sensitive.txt` has a decision for each sensitive value of
the pinned providers. Imports apply it before `PostConvertHook`, and saved plans
are checked against it again, so a plan cannot publish what an import leaves
out. The provider qualification workflow fails if a supported resource gets a
sensitive value without a decision.

| Decision | Meaning |
|---|---|
| `cleared` | An import removes the value from configuration and state. A plan without a refresh (`-refresh=false`) is still empty; for providers of the old plugin SDK, a removed list or map stays in state as an empty one for this. A normal plan refreshes first and reads the value again. It is empty only if the argument is computed or not read back. For example, `app_settings` of an Azure web app is optional: the plan shows its removal until you add it to the configuration. |
| `skipped` | An import skips a resource that has this value. |
| `checked` | An import skips a resource if the value is recognized as a credential. Other values are written with a warning. |
| `state` | State still has the value, and an import warns about it. |
| `unread` | The provider does not set it from the API, or sets a mask or placeholder. |
| `not-secret` | The provider marks the value, but it is not a credential. An import does not warn, but it still skips a resource with a private key or a URL with a password there. |

A line in brackets has a group and a provider. Each line below it has a resource
type without the prefix of the provider, a decision, and the arguments that it is for.
The table has three groups. Configuration can have the `marked` arguments. Only
state can have the `computed` ones. The `unmarked` ones are credentials that the
provider does not mark.

`internal/credentials/conditions.go` completes the table for a resource type:

- why a resource is skipped, in words that help the user
- a check that needs more than one value, such as the type of a parameter. It
  lists its arguments, and the qualification workflow looks for them in the
  provider schemas
- `onRequest`, if a user can still import the resource by its exact ID
- `secretID`, if the ID itself is a credential, which must not be logged

Add an unsafe and a safe example for each new check to
`internal/credentialtest/cases.go`. The tests run all rules against
configuration, typed state and flat state, both as an import and as an edited
plan. Those cases come from the table, so also add a credential that a provider
does not mark to `TestRequiredRules`. For a new `cleared` decision, add a
functional fixture that plans no change.

`cmd/canary_test.go` runs the whole command with a synthetic provider that puts
a different fake credential in each place. It fails if one of them reaches the
configuration, state, a plan, a report, a log, an error or a leftover file. Add
new kinds of output to it.

## Data shape and refresh stability

- Seed fields that the Terraform provider refresh path needs.
- Preserve empty maps, lists, and strings when the provider schema requires them.
- Do not claim platform defaults as Terraform-owned state.
- Gate singleton and settings resources on explicit configured or non-default
  state, not just effective API values.
- Separate durable configuration metadata from runtime, high-cardinality row,
  item, and event data.
- Reject discovered source variants that the Terraform provider cannot validate
  or refresh.

## Report what discovery leaves out

[`--strict` and the import outcome](import-outcome.md) see only what a generator
reports. Never `continue` past a user-owned object or an unreadable list in
silence. Each helper takes a reason code from `terraformutils/importreport`.

| Case | Helper |
|---|---|
| One object | `SkipResource` logs and counts it. It fails if an ID filter names the object. |
| Objects that turn out to hold a secret after refresh | `SkipRefreshed` in `PostConvertHook` |
| An object that already has a log message | `CountSkipped`, or `CountObjects` for several |
| A list that failed, and that you tolerate, such as an optional service | `CountUnread` |
| A list that you did not request, because it needs a filter or an option from the user | `CountUnselected` |
| An error | Return it. Add `importreport.WithReason` if the code would be wrong. |

`--strict-accept` never takes a `CountUnread`, whatever its reason. If you know
the objects, count them.

Use `ReasonUnavailable` only if the service itself says that it does not offer
the feature. If the answer could also be a missing permission, use
`ReasonPermission`. Pass the full Terraform type, never a name or an ID.

Some codes let a strict import pass, for example `ReasonProviderManaged`. Use them
only for what the service says about the object. A name or a default flag that a
user could also have chosen is a guess, and needs another code.

A hook that drops a refreshed resource must count it. Terraformer compares the
resources before and after the hooks and reports the rest as `unexplained`. If a
filter on one type also excludes another type, call `CountFiltered`.

## Unsupported resources metadata

Use provider-local `unsupported_resources.json` files when investigation finds
evidence-backed resources that Terraformer should not import broadly. Keep the
file next to the provider implementation, such as
`providers/<name>/unsupported_resources.json`.

Do not add speculative entries or use metadata as a backlog for missing
implementation work. The schema, allowed status values, evidence expectations,
and validation command are documented in
[unsupported-resources.md](unsupported-resources.md).

## Close-out audit checklist

Before closing a provider tracking issue or declaring a large-provider lane
complete, compare:

- Provider registration.
- Docs supported-resource list.
- Provider-local `unsupported_resources.json`.
- Issue tracker buckets.
- Stale or superseded PR branches.

For broad-provider close-outs, include counts for upstream provider resources,
Terraformer-supported resources, evidence-backed unsupported or deferred
resources, and still-unclassified resources. Separate unclassified resources
already covered by open PRs from truly remaining work, and reduce final
follow-up lanes to exact resource names whenever possible.

A lane can close while the broader tracking issue remains open. A large-provider
issue is closeable only when remaining resources are supported, evidence-backed
deferred or unsupported, or assigned to focused follow-up lanes.
Close the tracking issue as completed only after the final audit confirms docs
and provider registration are aligned, unsupported/deferred metadata validates,
previously named remaining resources are accounted for, the unclassified count
for the tracker is zero, and validation has passed. Post any close-out summary
after that final validation, not merely after the last expected lane merges.

If a clean audit finds no metadata or documentation corrections, leave the
worktree unchanged instead of creating a docs-only record of the no-op.

## Provider lifecycle notices

Reviewed on 2026-12-27. All 44 pinned Terraform providers can still be
installed, and none of their source repositories is archived. An old release
alone does not show that a provider is retired. Remove a type when its vendor
API has ended or no provider version can manage it. Otherwise keep it, document
the end date, and leave removal to a maintainer.

An import does not warn about an end date that is still ahead. The provider
guides show those dates. Saved plans and filters that name a removed type stop
with an error.

| Provider or type | Status | Decision |
| --- | --- | --- |
| `cloudflare_filter`, `cloudflare_firewall_rule`, `cloudflare_rate_limit` | [Unsupported since 2025-06-15](https://developers.cloudflare.com/waf/reference/legacy/firewall-rules-upgrade/) | Removed; import `cloudflare_ruleset` |
| `aws_sagemaker_device_fleet` | [Edge Manager ended on 2024-04-26, its APIs no longer work](https://docs.aws.amazon.com/sagemaker/latest/dg/edge-eol.html) | Removed |
| `auth0_hook` | [Ends 2027-04-30](https://auth0.com/docs/troubleshoot/product-lifecycle/deprecations-and-migrations) | Remove after the end date |
| `newrelic_alert_channel` | [REST API v2 channels end 2027-07-31](https://docs.newrelic.com/eol/2026/07/eol-07-31-26-rest-api-v2/) | Remove after the end date |
| NSG targets of `azurerm_network_watcher_flow_log` | [End 2027-09-30](https://learn.microsoft.com/en-us/azure/network-watcher/nsg-flow-logs-overview) | Keep the type; it also manages virtual network flow logs |
| `opsgenie` | [Shuts down 2027-12-15](https://www.atlassian.com/software/opsgenie/migration) | Remove after the shutdown |
| `auth0_rule`, `auth0_rule_config` | [End 2028-01-31](https://auth0.com/docs/troubleshoot/product-lifecycle/deprecations-and-migrations) | Remove after the end date |
| `azurerm_redis_cache` | [Ends 2028-09-30](https://learn.microsoft.com/en-us/azure/azure-cache-for-redis/retirement-faq) | Remove after the end date; add `azurerm_managed_redis` |
| `ibm_cis_filter` | [API unsupported after 2025-07-30](https://github.com/ibm-cloud-docs/cis/blob/master/migration-custom-rules.md) | Keep until CIS removes the API. Filters of a rule that a ruleset type imports are skipped |
| `ibm_cis_waf_group`, `ibm_cis_waf_package` | [Deprecated by the provider](https://github.com/IBM-Cloud/terraform-provider-ibm/blob/v2.12.0/website/docs/r/cis_waf_package.html.markdown), no end date found | Keep for domains that do not use managed rules yet |
| `vault_ad_secret_role` | [Engine support ended, removal planned for early 2025](https://developer.hashicorp.com/vault/docs/updates/deprecation) | Keep for older Vault servers |
| `openstack_blockstorage_volume_v1`, `openstack_blockstorage_volume_v2` | [Block Storage v2 was removed in Xena](https://docs.openstack.org/releasenotes/cinder/xena.html) | Keep for older clouds, on provider 1.54.1 |
| `pagerduty_ruleset`, `pagerduty_ruleset_rule` | [Ended in the web app on 2025-01-31, API still works](https://docs.pagerduty.com/ai-automation/aiops/rulesets) | Keep for export |
| `pagerduty_schedule` | [Deprecated by the provider](https://github.com/PagerDuty/terraform-provider-pagerduty/blob/v3.38.0/pagerduty/resource_pagerduty_schedule.go), [API still works](https://docs.pagerduty.com/incident-management/schedules/shift-based-schedules/api-upgrade-examples) | Keep; add `pagerduty_schedulev2` |
| `newrelic_alert_condition`, `newrelic_infra_alert_condition` | [Deprecated by the provider](https://github.com/newrelic/terraform-provider-newrelic/blob/v3.104.2/website/docs/r/infra_alert_condition.html.markdown), no end date | Keep |
| `datadog_downtime` | [Deprecated by the provider](https://github.com/DataDog/terraform-provider-datadog/blob/v4.35.0/docs/resources/downtime.md) | Keep; prefer `datadog_downtime_schedule` |
| AWS App Runner, Bedrock Agents Classic, Cloud9, Kendra, S3 Object Lambda and SNS data protection | [Closed to new customers, no end date](https://docs.aws.amazon.com/general/latest/gr/maintenance_services.html) | Keep for existing customers |
| `digitalocean_floating_ip` | [Renamed to reserved IP in 2022, API still documented](https://docs.digitalocean.com/reference/api/reference/floating-ips/) | Keep; add `digitalocean_reserved_ip` |
| `heroku` | [Vendor statement of 2026-12-04: still maintained and open to new customers](https://www.heroku.com/blog/an-update-on-heroku/) | Keep |
| `mikrotik` | [Upstream is active](https://github.com/ddelnano/terraform-provider-mikrotik/commits/master/), last commit 2026-08-11 | Keep |
| `rabbitmq` | [Provider supports RabbitMQ 3.10 to 3.13](https://github.com/cyrilgdn/terraform-provider-rabbitmq#readme), last release 2025-09-05 | Keep; 4.x is not supported upstream |
| `opal` | [Provider 3.x does not read back owner members](https://github.com/opalsecurity/terraform-provider-opal/blob/v3.11.19/internal/provider/owner_resource.go) | Keep on 2.0.2 |
| `panos` | The default importer uses the 1.x provider and a [2023 SDK](https://github.com/PaloAltoNetworks/pango/releases/tag/v0.10.2) | Keep; prefer `--panos-v2` for new imports |
| `xenorchestra` | Provider is active, but discovery uses a 2021 client | Keep; move to [`vatesfr/xenorchestra-go-sdk`](https://github.com/vatesfr/xenorchestra-go-sdk/releases) |

**MikroTik.** Upstream tagged 0.17.0 on 2026-07-28, but its
[release job failed](https://github.com/ddelnano/terraform-provider-mikrotik/actions/runs/30341962923),
so the registry still has 0.16.1. That version imported static DHCP leases from
RouterOS 7.25.3 and 7.24.8 with an empty plan in Terraform and OpenTofu
([run 52062057812](https://github.com/chenrui333/terraformer/actions/runs/52062057812)).
It does not manage the `server` or `lease-time` of a lease. The alternative with
more resource types is
[`terraform-routeros/routeros`](https://registry.terraform.io/providers/terraform-routeros/routeros/latest);
Terraformer does not import for it. Remove `mikrotik` if upstream archives the
provider or a current RouterOS no longer works with it.

### Reviewed releases

"Tested types" have a local test that ends with an empty plan, in the pinned
version. A test compares both columns with `tests/providers/pins.json`. See
[Provider cost](#provider-cost) for the binary size.

| Provider | Latest release | Pinned | Tested types | Decision |
| --- | --- | --- | ---: | --- |
| `auth0` | [1.66.0, 2026-12-21](https://registry.terraform.io/providers/auth0/auth0/latest) | 1.64.0 | 8 | Keep; three types end |
| `aws` | [6.75.0, 2026-12-03](https://registry.terraform.io/providers/hashicorp/aws/latest) | 6.75.0 | 327 | Keep |
| `azuread` | [3.10.0, 2026-09-24](https://registry.terraform.io/providers/hashicorp/azuread/latest) | 3.10.0 | 2 | Keep |
| `azuredevops` | [1.16.0, 2026-07-17](https://registry.terraform.io/providers/microsoft/azuredevops/latest) | 1.16.0 | 1 | Keep |
| `azurerm` | [5.16.0, 2026-12-03](https://registry.terraform.io/providers/hashicorp/azurerm/latest) | 5.16.0 | 54 | Keep |
| `cloudflare` | [5.30.0, 2026-12-05](https://registry.terraform.io/providers/cloudflare/cloudflare/latest) | 5.30.0 | 21 | Keep |
| `commercetools` | [1.23.2, 2026-10-27](https://registry.terraform.io/providers/labd/commercetools/latest) | 1.23.2 | 1 | Keep |
| `datadog` | [4.35.0, 2026-12-22](https://registry.terraform.io/providers/datadog/datadog/latest) | 4.33.0 | 19 | Keep |
| `digitalocean` | [2.115.0, 2026-12-23](https://registry.terraform.io/providers/digitalocean/digitalocean/latest) | 2.111.0 | 9 | Keep |
| `fastly` | [10.6.0, 2026-12-16](https://registry.terraform.io/providers/fastly/fastly/latest) | 10.5.0 | 1 | Keep |
| `github` | [6.13.0, 2026-07-08](https://registry.terraform.io/providers/integrations/github/latest) | 6.13.0 | 22 | Keep |
| `gitlab` | [19.7.0, 2026-12-18](https://registry.terraform.io/providers/gitlabhq/gitlab/latest) | 19.6.0 | 6 | Keep |
| `google` | [8.12.0, 2026-11-17](https://registry.terraform.io/providers/hashicorp/google/latest) | 8.12.0 | 36 | Keep |
| `google-beta` | [8.12.0, 2026-11-17](https://registry.terraform.io/providers/hashicorp/google-beta/latest) | 8.12.0 | 1 | Keep |
| `grafana` | [5.3.0, 2026-12-15](https://registry.terraform.io/providers/grafana/grafana/latest) | 5.2.0 | 2 | Keep |
| `helm` | [3.3.0, 2026-09-02](https://registry.terraform.io/providers/hashicorp/helm/latest) | 3.3.0 | 1 | Keep |
| `heroku` | [5.4.2, 2026-10-22](https://registry.terraform.io/providers/heroku/heroku/latest) | 5.4.2 | 3 | Keep |
| `honeycombio` | [0.59.0, 2026-12-18](https://registry.terraform.io/providers/honeycombio/honeycombio/latest) | 0.58.0 | 1 | Keep |
| `ibm` | [2.12.0, 2026-12-17](https://registry.terraform.io/providers/ibm-cloud/ibm/latest) | 2.11.0 | 19 | Keep |
| `ionoscloud` | [6.7.44, 2026-12-02](https://registry.terraform.io/providers/ionos-cloud/ionoscloud/latest) | 6.7.44 | 4 | Keep |
| `kafka` | [0.13.2, 2026-11-02](https://registry.terraform.io/providers/mongey/kafka/latest) | 0.13.2 | 2 | Keep |
| `keycloak` | [5.12.0, 2026-12-23](https://registry.terraform.io/providers/keycloak/keycloak/latest) | 5.11.0 | 12 | Keep |
| `kubernetes` | [3.6.0, 2026-11-27](https://registry.terraform.io/providers/hashicorp/kubernetes/latest) | 3.6.0 | 22 | Keep |
| `launchdarkly` | [3.5.0, 2026-12-17](https://registry.terraform.io/providers/launchdarkly/launchdarkly/latest) | 3.4.0 | 3 | Keep |
| `linode` | [4.11.0, 2026-12-15](https://registry.terraform.io/providers/linode/linode/latest) | 4.10.0 | 2 | Keep |
| `logzio` | [1.30.1, 2026-12-08](https://registry.terraform.io/providers/logzio/logzio/latest) | 1.30.1 | 1 | Keep |
| `mackerel` | [0.16.0, 2026-12-21](https://registry.terraform.io/providers/mackerelio-labs/mackerel/latest) | 0.15.0 | 3 | Keep |
| `mikrotik` | [0.16.1, 2024-07-02](https://registry.terraform.io/providers/ddelnano/mikrotik/latest) | 0.16.1 | 1 | Keep; see below |
| `myrasec` | [1.89.1, 2026-12-22](https://registry.terraform.io/providers/myra-security-gmbh/myrasec/latest) | 1.87.0 | 2 | Keep |
| `newrelic` | [3.104.2, 2026-12-16](https://registry.terraform.io/providers/newrelic/newrelic/latest) | 3.102.4 | 4 | Keep; one type ends |
| `ns1` | [2.9.0, 2026-06-11](https://registry.terraform.io/providers/ns1-terraform/ns1/latest) | 2.9.0 | 1 | Keep |
| `octopusdeploy` | [1.22.2, 2026-12-09](https://registry.terraform.io/providers/octopusdeploy/octopusdeploy/latest) | 1.22.2 | 7 | Keep |
| `okta` | [8.2.0, 2026-12-23](https://registry.terraform.io/providers/okta/okta/latest) | 8.0.0 | 11 | Keep |
| `opal` | [3.11.19, 2026-12-17](https://registry.terraform.io/providers/opalsecurity/opal/latest) | 2.0.2 | 1 | Keep on 2.0.2 |
| `openstack` | [3.6.0, 2026-12-15](https://registry.terraform.io/providers/terraform-provider-openstack/openstack/latest) | 3.5.1 | 1 | Keep |
| `opsgenie` | [0.6.40, 2025-10-28](https://registry.terraform.io/providers/opsgenie/opsgenie/latest) | 0.6.40 | 1 | Keep until 2027-12-15 |
| `pagerduty` | [3.38.0, 2026-12-18](https://registry.terraform.io/providers/pagerduty/pagerduty/latest) | 3.37.0 | 1 | Keep |
| `panos` | [2.0.15, 2026-11-06](https://registry.terraform.io/providers/paloaltonetworks/panos/latest) | 1.11.1 | 3 | Keep; prefer `--panos-v2` (11 types with 2.0.15) |
| `rabbitmq` | [1.10.1, 2025-09-05](https://registry.terraform.io/providers/cyrilgdn/rabbitmq/latest) | 1.10.1 | 1 | Keep; RabbitMQ 3.x only |
| `tencentcloud` | [1.83.51, 2026-12-23](https://registry.terraform.io/providers/tencentcloudstack/tencentcloud/latest) | 1.83.49 | 3 | Keep |
| `vault` | [5.14.0, 2026-11-24](https://registry.terraform.io/providers/hashicorp/vault/latest) | 5.14.0 | 22 | Keep |
| `vultr` | [2.34.1, 2026-12-16](https://registry.terraform.io/providers/vultr/vultr/latest) | 2.34.0 | 5 | Keep |
| `xenorchestra` | [0.42.0, 2026-11-27](https://registry.terraform.io/providers/vatesfr/xenorchestra/latest) | 0.42.0 | 2 | Keep; replace the client |
| `yandex` | [0.272.0, 2026-12-25](https://registry.terraform.io/providers/yandex-cloud/yandex/latest) | 0.264.0 | 4 | Keep |

## Provider cost

[Run 51998532011](https://github.com/chenrui333/terraformer/actions/runs/51998532011)
linked the full Linux/amd64 binary once without each provider. The smallest
single-provider binary is about 21.4 MiB, almost all of it shared code. Adding
a provider to the full binary costs much less:

| Providers | Added to the full binary |
| --- | ---: |
| `aws` | 60.2 MiB |
| `cloudflare`, `datadog`, `okta` | 8.5 to 14.9 MiB each |
| `azure` | 6.6 MiB |
| `google`, `auth0`, `launchdarkly`, `ibm`, `panos`, `yandex`, `pagerduty` | 2.3 to 5.0 MiB each |
| `tencentcloud`, `commercetools`, `octopusdeploy`, `gitlab`, `kafka`, `ionoscloud`, `digitalocean`, `github` | 1.0 to 1.8 MiB each |
| The other 23, including `helm` | 0.8 MiB or less each |

`azure`, `helm` and `kubernetes` were measured again in
[run 52082218651](https://github.com/chenrui333/terraformer/actions/runs/52082218651).
Kubernetes and Helm share their cluster client: each adds 0.6 MiB, both 3.5 MiB.
Removing a rarely used provider does not make the binary noticeably smaller.
Decide on its lifecycle and maintenance cost instead.

Every published provider binary contains the Google Cloud Storage client for
remote state. For a local-state build without it, run
`go run ./build -local PROVIDER`. It saves 5 to 6 MiB.

## Discovery loops

**Pagination.** Providers have their own page loops: `awsPageTokens` and
`inventoryPages` (AWS), `readGraphPage` (Entra ID), `listWithPaginationOptions`
and seven query builders (Cloudflare), `eachPage` (GitHub), `cursorPages` (IBM),
`listAllVultrResources` (Vultr) and `listPages` (Yandex Cloud). They differ in
safety: the Vultr loop does not detect a repeated cursor, so a faulty response
could keep it running forever. Do not add another variant. The proposed
shared helper owns only the loop:

```go
// Pages discards partial results. It stops on an error, an interrupt or a
// repeated cursor, and never prints the cursor.
func Pages[T any, C comparable](ctx context.Context, read func(context.Context, C) (items []T, next C, more bool, err error)) ([]T, error)
```

Each provider keeps a small adapter for its own totals, links and page sizes.
Start with Yandex Cloud, Vultr and IBM, which already have this shape.

**Interrupts.** After the first interrupt, the import command waits one second
for the current discovery, then stops and publishes nothing. The output of
this scope has the status `withheld`. A service that
does not take the context can still send requests until the process exits. The
command passes its context to services that implement `InitResourcesContext`,
such as Myra Security and Octopus Deploy, or `UseContext`, such as Google Cloud,
GitHub, Cloudflare and Datadog. Implement the method in new services
and pass the context to every request, instead of calling
`context.Background()`.

**Concurrency.** Limit parallel requests by a constant, not by the number of
objects in the account. Return results in listing order, cancel the remaining
reads on the first error, and do not return while a read is running.
`internal/parallel` does this.

**Retries.** Do not put retries around a client that has its own. Repeat only
reads, bound the attempts and the total wait, and end a wait with the context.
Never repeat a denied or invalid request. `internal/apiwait` reads `Retry-After`
and waits. Each provider decides the rest, because their limits differ:

| Provider | Repeated | Limits | Time that the service names | Known gaps |
| --- | --- | --- | --- | --- |
| `google` | 429, 500, 502 to 504, 403 for a rate limit, broken connections and timeouts; the same codes for gRPC | 8 attempts; 2 minutes of waits for a request and 10 minutes for a command, without the time of the requests | `Retry-After`, gRPC `RetryInfo` | A connection that breaks while the answer is read |
| `github` | Primary and secondary limits, also those that GraphQL reports with status 200; 502 to 504 | 5 attempts, `--rate-limit-wait` for a command | `Retry-After`, `X-RateLimit-Reset` | Broken connections; the token request of a GitHub App |
| `cloudflare` | SDK: 408, 409, 429, 5xx, broken connections | 5 attempts, or 3 for Turnstile; 2 minutes for an attempt; for a command, 1,200 requests in 5 minutes or the limit that Cloudflare names | `Retry-After`, without a maximum | Requests of other tools and of the provider plugin count too, and are not known |
| `gitlab` | SDK: 429, 5xx except 501, broken connections | 6 attempts | `Ratelimit-Reset`, `Retry-After` up to 2 minutes | `Ratelimit-Reset` has no maximum |
| `okta` | SDK: 429, a connection that ends early | 4 attempts, 90 seconds for a wait; for factors and policy rules, which use an older client, 3 attempts and 30 seconds | `X-Rate-Limit-Reset` | 5xx; no wait between attempts after an early end, for up to 15 minutes |
| `azure` | SDK: 408, 429, 500, 502 to 504, broken connections | 4 attempts | `Retry-After` up to 60 seconds | A longer `Retry-After` fails at once |
| `datadog` | SDK: 429, 5xx | 4 attempts; no retry starts later than 1 minute after the first attempt | `X-RateLimit-Reset`, `Retry-After` | Broken connections |
| `ibm` | SDK: 429, 5xx except 501, broken connections | 5 attempts | `Retry-After`: seconds without a maximum, a date up to 30 seconds | Clients of `bluemix-go` repeat only timeouts; most services do not take the context |
| `newrelic` | SDK: 429, 500, 502 and higher, broken connections | 4 attempts, for some errors 4 times again | `Retry-After` | Two loops inside the SDK, which ignores the context of a request |

If requests are still limited after that, the import report must say `rate-limit`.
Return an error with that reason, or implement `Throttled(error) bool` on the
provider for the error type of its SDK. Return an `importreport.StopError` if all
other requests of the command would meet the same limit.

## Testing expectations

- Provider source mapping tests.
- Command registration tests.
- Provider and service registration tests.
- Generator unit tests.
- Import ID tests.
- Filter tests.
- Pagination tests.
- Empty, not-found, and access-denied behavior tests.
- Unsupported metadata validation when metadata changes.

### Isolation

A provider plugin can send requests as soon as it runs, with any key that it
finds. So no test, helper or manual check starts Terraform, OpenTofu, a plugin
or an import on a machine with a network or with credentials. This also holds
for made-up keys, for a schema, and for the built-in provider. There is one way:

```sh
gh workflow run qualify-providers.yml -R chenrui333/terraformer --ref BRANCH \
  -f functional=true -f provider=vultr
```

It runs `tests/providers/functional.sh`. Do not run the harness scripts by hand.
They have three steps:

1. **Fetch.** `tests/isolation/fetch.py` downloads plugins and checks their
   signature and checksum. The scripts download interpreters and older releases
   with fixed checksums. This is the only step with a network. It starts nothing
   that it downloaded, and uses no key, proxy or setting of the user.
2. **Build.** Go compiles Terraformer and the tests.
3. **Run.** `tests/isolation/run.py` starts everything in containers.

The launcher `run.py` gives a command:

- only the loopback interface, and names of simulated services that point to it
- only the variables that its caller lists. Each name must be in
  `tests/isolation/variables.txt`
- an empty home, so no profile, `.netrc`, or Docker, Git or cloud settings
- no mount of a home, of `/etc` or of a socket
- an end: the container or namespace with all its processes stops when the
  launcher ends, also after a signal

A second check runs inside, before the command. The command does not start if
Docker or the namespace is missing, or if there is another interface, a route or
an unknown variable. Nothing switches this off. Values are synthetic and come
from the files of the case.

Go tests need no plugin, but they contain the cloud SDKs. On 2026-12-28, a changed
HTTP client missed the fake endpoint of its tests, and they sent requests to a
real service. Such a request must fail. This command compiles first and then runs
each test binary with loopback only, an empty home and the listed variables:

```sh
bash tests/isolation/go-test.sh ./providers/aws
```

- On Linux it uses new namespaces, which needs `sudo`. Tests also get new empty
  folders for `/tmp`, `/var/tmp`, `/run` and all of your home except the checkout
  and the caches of Go.
- On macOS it uses `sandbox-exec`. The sandbox denies the network, other sockets,
  the keychain, homes, temporary folders and other disks, with the same exceptions.
  Tests can still ask `trustd` to verify certificates. The sandbox cannot stop a
  child process that leaves the process group.
- On other systems it refuses. Do not use plain `go test` instead.

Jobs on Windows runners use plain `go test`: they have **no isolation**. These
runners hold no credentials, and every test that they run also runs isolated on
Linux. A test that misses its fake endpoint fails there.

| Entry point | Starts | Isolation |
| --- | --- | --- |
| `tests/isolation/fetch.py` | `gpg`, to check a signature | Needs a network. No variables, no home |
| `tests/providers/functional.sh`: `functional.py`, `upgrade.py`, `tests/kubernetes` | Terraformer, old releases, Terraform, OpenTofu, plugins, fake services | One container for each case |
| `qualify.py`: schemas | Terraform with one plugin | Container |
| `qualify.py --state`: `TestStateCompatibility` | The plugin, through `statecompat.Start` | Container. `Start` itself refuses any other machine |
| `.github/scripts/terraform-state-compat.sh`: tests in `cmd` and `terraformutils` | Terraform 1.9 to 1.14, OpenTofu, the random plugin | Container. The tests never look for an interpreter in `PATH` |
| `tests/cli/workflow.sh` | Terraformer with a fake AWS service | Container |
| `tests/providers/inventory_capabilities.py` | `tools/inventory-capabilities`, with the AWS SDK, and `tools/aws-gap-inventory` | Container |
| `build/check-review.sh` in CLI regression | Terraformer review commands | `run.py --native` |
| Hosted Go tests on Linux and macOS, benchmarks, race detector | Test binaries. `cmd/canary_test.go` starts itself as CLI and as plugin | `go-test.sh` |
| `terraform-provider-compat.sh` | A test that compares downloaded version lists of the registry | `run.py --native` |
| Python tests in `tests/providers` | Stand-ins and `git` | `run.py --native` |
| `build/check-profiles.sh` | `version` and `import aws list` | `run.py --native` |
| `compare-replay.py`, `smoke-review.py`, native snapshot | `version`, help, `import plan` without an installed plugin, review commands | None: no plugin and no discovery |
| Hosted Go tests on Windows | Command and publication tests | None, see above |

`tests/isolation/test_run.py` puts made-up keys into the environment and the
home of a parent process, opens a socket next to the work folder, and looks for
all of them from inside, through these scripts. It also has the list of files that
can start a process. A new one fails the test until someone decides how it is
isolated.

### Check documented resources against an installed provider

Run **Provider qualification** for one provider, as described below. Its
`state-report` artifact has the exported schema in `schemas/`. Put the file into
your checkout, because the test cannot read other folders. From the Terraformer
repository root, run:

```sh
TERRAFORMER_PROVIDER_SCHEMA="$PWD/schema.json" \
  bash tests/isolation/go-test.sh ./cmd -run '^TestProviderSchemaCompatibility$' -count=1
```

The check runs offline. It audits each provider in the export against the
sources registered in that build and the managed resource names in the
provider's documented lists and service tables. For a selected build, include
the matching provider tags and export only those providers. Check both the
documented minimum version and the latest compatible release. A matching
resource name does not prove import support, field compatibility, or coverage
of undocumented resources.

### Qualify a provider release

`tests/providers/pins.json` records the publisher, release, advertised protocol,
lifecycle constraints and stronger evidence for individual managed types.
Resource names come from provider guides. A legacy entry assigns a type to
another explicit version; it never exempts that resource from the check.

Use the **Provider qualification** workflow. It checks one provider, or all if
you leave out `provider`:

```sh
gh workflow run qualify-providers.yml -R chenrui333/terraformer --ref BRANCH -f provider=google-beta
```

Select a registry type and a `candidate` version before upgrading a pin. It reports
removed types, changed attribute types, lost configuration inputs, nested
shape changes and new requirements. A blank selection checks every pin.
The monthly run exports the resource/version map and the evidence file.
The ordinary command suite checks the local registry and metadata offline.

Interpret evidence per resource family, not as a blanket provider guarantee:
**S** means the advertised managed schema was found at its assigned version;
**I** adds importer, ID and discovery checks; **P** adds real binary refresh
and zero-change plans against a local API; **L** requires a separately
authorized read-only live environment. A pin alone is not evidence of a
successful run. Recheck affected families before carrying forward stronger
claims to another version.

The same run checks generated state and configuration without an API. For each
type it builds states from the schema and passes them through the import code and
the hooks of the services that own the type. It then asks the pinned plugin
whether it can read the state and accepts the configuration.

The check also plans these files. Providers of the old plugin SDK often need a
configured client for this, so each provider gets the synthetic settings from
`tests/providers/offline.json`. It cannot send them anywhere, because it is
[isolated](#isolation). A
provider that signs in before it accepts its settings plans without them.

A plan starts from the state that the provider itself plans for a valid
configuration, so it contains the defaults of the provider. The check then
repeats this with each optional block, and with an empty value in each unset
argument, because providers read unset arguments that way. It reports a change
if another configuration would avoid it:

- `plan`: Terraformer writes files that change the object in the next plan.
- `default`: the provider has a default for an argument, and Terraformer leaves
  out its empty value. Imports write an empty value for every argument in
  `internal/argumentdefaults`, but only with the tested provider
  version or a later patch release of it. Generated files select the same
  releases, so the check also asks the newest patch. The report has a new version
  of these files, which comes only from the answers of the plugins. The run fails
  if the two differ.

A provider can send such an empty value with a later update, and an API can refuse
it. The check does not see that. So each argument in that file needs a review of
the provider source and of the API model. `tests/providers/empty_values.json` has
the result for each one, and a test fails for an argument without one:

1. Read the update function and all functions that it calls. Does the provider
   check the value itself, or use it to decide what to send? Then an empty value
   can stop each update, or leave out a part of it.
2. Does the provider send the value with an update of another argument? It does not
   if it asks whether this argument changed, or if it leaves out empty values.
   Check that for each type. Two types that share a function can use it in
   different ways, and one of them can fill the request always.
3. If it does, does the API accept an empty value? Look for a minimum length, a
   pattern or a list of values.
4. If the provider or the API refuses it, add a `default` exception with the reason
   to `state.json`. Do the same if you cannot tell and the value looks like a fixed
   word, a version, an ARN, a name or an ID. The next plan then shows the default of
   the provider as a change.
5. If a change of the argument needs a new object, make no exception. A refused
   update is better than a plan that replaces the object. A test compares the
   exceptions and the reasons with `internal/upgrade/replacements`.
6. Look at the default, too. An exception puts it into the next plan. So make none
   if the default activates, enables or allows something, shows more than before,
   or makes a cache, a match or a limit wider.
   For example, the default of a status is often `ACTIVE`. A test looks for names of
   such arguments.

No tool can do steps 1 to 3. A provider schema does not name the field of the API,
and only the source shows which requests contain a value.

The check also asks which arguments replace an object, because no schema says it.
It changes one argument at a time between two values that the provider accepts, in
both directions, and removes optional ones. As in Terraform and OpenTofu, an
argument that the provider names as a reason counts only if its planned value is
another one or unknown, or if it is write-only. The list has only arguments that
are themselves the reason. The same configuration must not
replace the object. If the provider plans no value of an argument, for example
because it excludes another one, the check looks for a configuration of its own.
It asks at most 2,500 times for a type. It stops after three crashes, and at a plan
that waits for the API of the provider. The report has a new version of
`internal/upgrade/replacements`, and the run fails if the two differ.
Each file there and in `internal/argumentdefaults` has one provider, and the binary for
one provider contains only that one. Copy the files of the report. After a run with all
providers, delete a generated file that the report does not have.
`upgrade-review` reads this file. An argument that is not in it is unknown.

`internal/upgrade/arns.json` says what the `arn` attribute of an AWS type proves.
Under `identity`, it is the whole resource identity in the provider schema, so equal
ARNs mean one object. Under `argument`, only the user sets it, to the ARN of another object, such
as the function that an event rule calls. The schema check compares the file with the
pinned provider.

`tests/providers/matrix.json` records the result. It has one line per type, which
names the stages that the type does not pass and the reason for each:

| Stage | Meaning |
|---|---|
| `schema` | The pinned provider has the type. |
| `built` | Terraformer writes a configuration and a state. |
| `decoded` | The provider reads that state. |
| `valid` | The provider accepts that configuration. |
| `refreshed` | A functional case reads the type from an API with this provider version. |
| `planned` | The provider plans the files without its API. |
| `unchanged` | That plan changes nothing. |

A type passes a stage only if its files take the same path as in an import, and
the worst result of all blocks and empty values counts. A reason that starts with
`untested:` says that the check proves nothing there, for example because a hook
skips the object or the plugin crashes. `untested` counts the blocks and empty
values that the stages do not prove. The report names them, with the message of
the provider. `excluded` counts those with which a service leaves out the object
on purpose and counts the skip, for example a block for a password. An import
writes no file for such an object, so there is nothing to plan, and they lower no
stage. An error of a hook is no such skip: an import reports the object as failed,
so the variant is untested.

Discovery does not run, but it changes what an import writes. So the check follows
each resource through the source of a service, from its constructor to its last
change, and reads three fields:

- `AllowEmptyValues` and `IgnoreKeys`. If a condition decides about them, the
  check runs once for each result, and a stage has to pass with all of them. The
  same holds for each combination of fields that depend on a condition.
- `AdditionalFields`. If the source shows no constant value, for example for a
  reference to a parent, the check uses the value that the state has. `assumed`
  lists these arguments. Such a row is planned, but the plan can agree only
  because the value came from the state. So the summary and the table count it
  apart and never as proven. Only a functional case proves what discovery writes.

Some fields are no arguments, because only a hook reads them. No value can stand
for them, so the type is untested, and the reason names the fields. If the source
does not show the rules, or has too many conditions, the type is untested, too.
The log of the inventory test names these types.

Blocks that need a write-only value are left out, because a state never has one.
Two lists name empty values that no output can be blamed for:

- `unkept`: no configuration keeps the empty value, with or without the argument.
  The provider plans a change for at least one of them and can refuse the other.
  This lowers no stage.
- `refused`: the provider accepts neither configuration. Nothing shows that the
  empty value is the reason, so it is untested.

`crashes` lists each call that stops the plugin.

#### What the numbers count

Tools and release notes use these words. Do not compare two different ones:

| Word | What is counted once |
|---|---|
| Unique type | A resource type of one provider. `google` and `google-beta` are two providers, so a type of both counts twice. |
| Provider version | One pinned version of one provider. `openstack` and `panos` have two. |
| Matrix row | A type with one provider version. A type that is tested with two versions has two rows. |
| Functional claim | A matrix row with **P** in `pins.json`: a functional case reads the type from a synthetic API and plans no change. The table of [reviewed releases](#reviewed-releases) leaves out the claims in `opt_in` entries of `pins.json`. It counts `panos_address`, which is among the other types but belongs to the `opt_in` version 2.0.15. |
| Executable case | One run of the functional harness. A case can prove several claims, and several cases can test one type. |

On 2026-12-29, before the last changes for 0.24.0, there were 2,033 unique types
(1,949 different names), 46 provider versions, 2,053 matrix rows, 683 functional
claims (652 without the 31 of `opt_in` versions) and 254 executable cases. To count again:

```sh
# Unique types, matrix rows and provider versions. "refreshed" counts the claims.
python3 tests/providers/matrix.py tests/providers/matrix.json tests/providers/matrix.json
# Executable cases
python3 tests/providers/functional.py --select all | wc -l
```

A stage counts rows, not unique types.

`causes` says why a row is not planned. The first one belongs to the reason for
the stage `planned`. The others are the causes that the check saw at other blocks
and values, or with another service. A cause needs evidence, otherwise it is
`unknown`. The reason can have the message of the provider, but the check shortens
some messages, and it leaves out those of an empty value that the provider refuses
in both configurations:

| Cause | Evidence |
|---|---|
| `discovery` | The source sets some arguments by a condition or a value that only discovery knows, or the service reports that it could not read everything. |
| `limit` | The check stopped after a fixed number of calls. |
| `value` | The provider names one argument, and the check found no value for it. |
| `validation` | The provider names other arguments that do not go together with it. |
| `write-only` | The provider names a write-only argument. Terraform never stores its value in a plan or a state. |
| `dynamic` | The provider names an argument without a fixed type. |
| `reference` | The configuration refers to another object, which is missing here. |
| `api` | The provider reports that it cannot connect, or that it is not configured. |
| `crash` | The plugin stopped. |
| `timeout` | The plugin or a hook did not answer. |
| `hook` | A hook of Terraformer crashed. |
| `dropped` | The provider planned a state without the block. |
| `old-sdk` | The old plugin SDK changed the state that it had planned itself. |
| `unstable` | A provider of the plugin framework did so. |
| `excluded` | The service reported that it leaves the object out, for example because of a credential. |
| `refusal` | A hook reported an error, so an import fails for this object. |
| `finding` | The provider refuses or changes the files of Terraformer, or cannot read them. `state.json` says why, unless it is a new fault. |
| `unfinished` | The check has no result for the type. |
| `unknown` | Nothing of this is proven. |

This prints the number of matrix rows by provider: the proven ones, the ones with
values from the state, and the others by their first cause:

```sh
python3 tests/providers/matrix.py tests/providers/matrix.json
```

The run compares its result with this file. It fails if a stage gets worse, if a
plan now replaces or changes an object, if the plugin crashes in a new place, if
more variants are untested or excluded, if a proven row needs values from the
state, or if a state is no longer valid. It also fails if
the file is out of date. Then review `state-report/matrix.json` and commit it. To
compare two files yourself, for example before a provider upgrade:

```sh
python3 tests/providers/matrix.py tests/providers/matrix.json state-report/matrix.json
```

A run with a `candidate` version compares it with the pin in the same way. The
candidate is converted like an import with that version. In another minor version
the recorded defaults do not apply, so the run lists each of them as a change.
They go away when you change the pin and record the defaults again.

A run for all providers uses three runners. The job `state result` combines their
reports and fails if a type has no result or more than one.

`state-report` lists the findings per type, the untested parts, arguments that
exclude each other, arguments whose empty value the provider rejects, and empty
values that no configuration keeps (`unkept`). A finding, a crash and an untested
part all fail the run. Fix the cause, or record why nothing can be done in
`tests/providers/state.json` as `"<check> <path>": "<reason>"`. The type `*` holds a limit that many types of a
provider share. A decision without a finding also fails. The check does not know
what an API returns, so it proves neither discovery nor a refresh. It does not
cover upgrades from an older state version, because Terraformer writes only the
current one.

The `upgrade` job checks [`upgrade-review`](upgrade-review.md) on real files.
It imports the same synthetic objects with released binaries and with
this source. Then it reviews both outputs, also after an object was deleted and
another one changed, and with plans made as the guide says. Every report must be
as in `tests/providers/upgrade_expected.json`. On a development
branch, the job runs the `quick` cases with the oldest release of each. On `main` and
once a month it runs all cases with all releases, and keeps a short report as
`upgrade-report`. Select cases by name or `all` with the `upgrade` option:

```sh
gh workflow run qualify-providers.yml -R chenrui333/terraformer --ref BRANCH -f upgrade=aws_glue,opal
```

If an import changes on purpose, a failed case prints the new reports. Check that
each line is true before you record it. RELEASE.md says how to add a newer release.

Select `functional` in the manual workflow to exercise pinned providers
against synthetic local APIs. Leave `provider` blank for all cases or select
comma-separated registry types or individual `type_family` cases. Each plugin
is installed once per runner, and an `opt_in` version is offered only to its own
cases. Kubernetes and Helm run together as a separate fixture. Terraformer must
discover the expected IDs, read them back and produce a zero-change plan with
both Terraform and OpenTofu.

`tests/providers/shards.py` splits a selection with more than 50 minutes of
cases across four runners, balanced by `case_seconds.json`. Smaller selections
use one. The `functional result` job fails unless every selected case passed
exactly once. A new case needs no entry: it gets the median time. To measure
again, download the `functional-log-*` artifacts of a full run and use
`python3 tests/providers/shards.py times LOG...`.

Each case then loses permission to all of its `discovery` operations, which
must leave the previous generation unchanged. Next it loses each one alone,
with a fresh output path so that the guard against smaller inventories cannot
hide an ignored error. Every import must exit with the ordinary error status,
record the failure in its report and publish nothing. A crash does not count.

Each case also runs with `--strict` and the outcome report. The import must
either publish the same files as without it, or exit 8, publish nothing and give
a reason. It then runs again and accepts these reasons.

List every operation Terraformer uses to find resources, not only
the first. A request the fixture does not model fails the case at any stage,
even if the client ignores the response. Cases can add:

- `check_hcl`: a function given the generated `.tf` files as
  `{relative path: text}`. Raise `RuntimeError` if configuration was lost. Use
  it for arguments that are both optional and computed, because omitting them
  still produces a clean plan.
- `old_states`: `{name: (edit, text)}`. `edit` changes a copy of the output
  folder, for example to state that an older release wrote. The plan of both
  CLIs must then contain the text.
- `deny_individually`: more operations to deny alone, in addition to `discovery`.
- `deny_exempt`: `{operation: reason}` for a discovery operation whose denial
  is deliberately tolerated.
- `denied`: a function that builds the denial for services with their own error
  format.
- `strict_exempt`: `{reason code: reason}` for a code that blocks `--strict` and
  that `--strict-accept` does not take.
- `outcome`: `{(reason code, type): number}` with every skip of the case.
- `missing_filter`: an ID filter that matches nothing. The outcome must report it.
- `optional_probes`: `{"METHOD host operation": reason}` for a request that is
  expected to have no answer.
- `check_changes`: a function that runs after the plans, once for each CLI. It
  can change the synthetic service behind Terraform's back, plan, and apply. Use
  it if a plan without changes proves little, for example because the provider
  does not read a setting. It must work on a copy of `generated`, and restore the
  service.

The runner installs the plugins first, then runs the binaries in a container
with only loopback networking, synthetic credentials and temporary TLS trust.
No live account, cluster or Terraform backend is required. Only `check_changes`
applies anything, and only to the synthetic service.

On main, provider and case changes select affected plugins. Changes to the
harness or to shared import and output code select every case. A `go.mod`
change selects adapters importing the changed module directly. Transitive
module changes still need a manual complete run before a release.
Pull requests run only the harness tests, which also reject a **P** claim
without a fixture for that exact provider and version.
The complete schema job also exercises local publication and recovery on
Linux, macOS and Windows, with Linux race detection. These jobs do not
expand the ordinary pull-request matrix.
