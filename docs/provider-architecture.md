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
- Provider source mapping in `terraformutils/internal/provideraddr/source.go`.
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

After refresh, Terraformer warns about each generated argument that has a value
and that the provider schema marks as sensitive. The warning has the resource
address and the argument path, not the value. State records the same paths as
Terraform does, so later plans hide these values.

`tests/providers/sensitive.json` records a decision for each of these arguments
in the pinned providers. The provider qualification workflow fails if a
supported resource gets a sensitive argument without a decision.

| Decision | Meaning |
|---|---|
| `cleared` | The importer removes the value, and the next plan is still empty. |
| `skipped` | The importer skips a resource that has this value. IBM toolchain tools can still be imported by exact ID, with a hash as the value. |
| `unread` | The provider does not set it from the API, or sets a mask or placeholder. |
| `not-secret` | The value is marked as sensitive but is not a credential. |
| `documented` | The value is written, and the provider guide says so. |
| `to-fix` | The provider copies what its API returns. Check if the API hides it, then clear or skip it. |

The `unmarked` group has credentials that the provider does not mark. Add them
to `unmarkedCredentials` in `terraformutils/sensitive.go` too, so that an import
warns about them.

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
| A list that you skip on purpose, such as an optional service | `CountUnread` |
| An error | Return it. Add `importreport.WithReason` if the code would be wrong. |

Use `ReasonUnavailable` only if the service itself says that it does not offer
the feature. If the answer could also be a missing permission, use
`ReasonPermission`. Pass the full Terraform type, never a name or an ID.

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

Reviewed on 2026-12-26. All 44 pinned Terraform providers can still be
installed, and none of their source repositories is archived. An old release
alone does not show that a provider is retired. Remove a type when its vendor
API has ended or no provider version can manage it. Otherwise keep it, document
the end date, and leave removal to a maintainer.

| Provider or type | Status | Decision |
| --- | --- | --- |
| `cloudflare_filter`, `cloudflare_firewall_rule`, `cloudflare_rate_limit` | [Unsupported since 2025-06-15](https://developers.cloudflare.com/waf/reference/legacy/firewall-rules-upgrade/) | Removed; import `cloudflare_ruleset` |
| `auth0_hook` | [Ends 2027-04-30](https://auth0.com/docs/troubleshoot/product-lifecycle/deprecations-and-migrations) | Remove after the end date |
| `newrelic_alert_channel` | [REST API v2 ends 2027-07-31](https://docs.newrelic.com/eol/2026/07/eol-07-31-26-rest-api-v2/) | Remove after the end date |
| `opsgenie` | [Shuts down 2027-12-15](https://www.atlassian.com/software/opsgenie/migration) | Remove after the shutdown |
| `auth0_rule`, `auth0_rule_config` | [End 2028-01-31](https://auth0.com/docs/troubleshoot/product-lifecycle/deprecations-and-migrations) | Remove after the end date |
| `pagerduty_ruleset`, `pagerduty_ruleset_rule` | [Ended in the web app on 2025-01-31, API still works](https://support.pagerduty.com/main/docs/rulesets) | Keep for export |
| `digitalocean_floating_ip` | [Renamed to reserved IP in 2022, API still documented](https://docs.digitalocean.com/reference/api/reference/floating-ips/) | Keep; add `digitalocean_reserved_ip` |
| `mikrotik` | [Last provider release 2024-07-02](https://registry.terraform.io/providers/ddelnano/mikrotik/latest), one importable type | Candidate for removal |
| `rabbitmq` | [Provider supports RabbitMQ 3.10 to 3.13](https://github.com/cyrilgdn/terraform-provider-rabbitmq#readme), last release 2025-09-05 | Keep; 4.x is not supported upstream |
| `opal` | Provider 3.x cannot read back owner members | Keep on 2.0.2 |
| `panos` | The default importer uses the 1.x provider and a 2023 SDK | Keep; prefer `--panos-v2` for new imports |
| `xenorchestra` | Provider is active, but discovery uses a 2021 client | Keep; move to `vatesfr/xenorchestra-go-sdk` |

## Provider cost

[Run 51998532011](https://github.com/chenrui333/terraformer/actions/runs/51998532011)
linked the full Linux/amd64 binary once without each provider. The smallest
single-provider binary is about 21.4 MiB, almost all of it shared code. Adding
a provider to the full binary costs much less:

| Providers | Added to the full binary |
| --- | ---: |
| `aws` | 60.2 MiB |
| `azure`, `cloudflare`, `datadog`, `okta` | 8.5 to 14.9 MiB each |
| `google`, `auth0`, `launchdarkly`, `ibm`, `panos`, `yandex`, `pagerduty` | 2.3 to 5.0 MiB each |
| `tencentcloud`, `commercetools`, `octopusdeploy`, `gitlab`, `helm`, `kafka`, `ionoscloud`, `digitalocean`, `github` | 1.0 to 1.8 MiB each |
| The other 22 | 0.8 MiB or less each, 5.7 MiB in total |

Kubernetes and Helm share their API types, so removing only one saves little.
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

**Interrupts.** The import command passes its context to services that
implement `InitResourcesContext`. Only Myra Security, Octopus Deploy and two
IBM services do. Every other service finishes its current discovery after the
first interrupt, and a second interrupt ends the process. Implement the method
in new services and pass the context to every request, instead of calling
`context.Background()`.

**Concurrency.** Limit parallel requests by a constant, not by the number of
objects in the account. Return results in listing order, cancel the remaining
reads on the first error, and do not return while a read is running. `readEach`
in `providers/ibm` does this.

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

### Check documented resources against an installed provider

In an initialized Terraform directory using the publisher and version under
review, export the schema with `terraform providers schema -json > schema.json`.
From the Terraformer repository root, run:

```sh
TERRAFORMER_PROVIDER_SCHEMA=/absolute/path/to/schema.json \
  go test ./cmd -run '^TestProviderSchemaCompatibility$' -count=1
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

```sh
# Use a clean checkout. Export refuses to replace an existing inventory.json.
TERRAFORMER_EXPORT_INVENTORY=1 go test -tags=disable_grpc_modules,grpcnotrace,validator_novalidatefn ./cmd -run '^TestProviderQualificationInventory$' -count=1
python3 tests/providers/qualify.py inventory.json --provider google-beta
```

Use the **Provider qualification** workflow for a clean runner. Select a
registry type and `candidate` version before upgrading a pin. It reports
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

Select `functional` in the manual workflow to exercise pinned providers
against synthetic local APIs. Leave `provider` blank for all cases or select
comma-separated registry types or individual `type_family` cases. Each plugin
is installed once. Kubernetes and Helm run together as a
separate fixture. Terraformer must discover the expected IDs, read them back
and produce a zero-change plan with both Terraform and OpenTofu.

Each case then loses permission to all of its `discovery` operations, which
must leave the previous generation unchanged. Next it loses each one alone,
with a fresh output path so that the guard against smaller inventories cannot
hide an ignored error. Every import must exit with the ordinary error status,
record the failure in its report and publish nothing. A crash does not count.
List every operation Terraformer uses to find resources, not only
the first. A request the fixture does not model fails the case at any stage,
even if the client ignores the response. Cases can add:

- `check_hcl`: a function given the generated `.tf` files as
  `{relative path: text}`. Raise `RuntimeError` if configuration was lost. Use
  it for arguments that are both optional and computed, because omitting them
  still produces a clean plan.
- `deny_individually`: more operations to deny alone, in addition to `discovery`.
- `deny_exempt`: `{operation: reason}` for a discovery operation whose denial
  is deliberately tolerated.
- `denied`: a function that builds the denial for services with their own error
  format.
- `optional_probes`: `{"METHOD host operation": reason}` for a request that is
  expected to have no answer.

The runner installs the plugins first, then runs the binaries in a container
with only loopback networking, synthetic credentials and temporary TLS trust.
No live account, cluster, Terraform backend or apply is required.

On main, provider and case changes select affected plugins. Changes to the
harness or to shared import and output code select every case. A `go.mod`
change selects adapters importing the changed module directly. Transitive
module changes still need a manual complete run before a release.
Pull requests run only the harness tests, which also reject a **P** claim
without a fixture for that exact provider and version.
The complete schema job also exercises local publication and recovery on
Linux, macOS and Windows, with Linux race detection. These jobs do not
expand the ordinary pull-request matrix.
