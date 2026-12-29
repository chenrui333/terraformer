# Terraformer

[![tests](https://github.com/chenrui333/terraformer/actions/workflows/test.yml/badge.svg?branch=main)](https://github.com/chenrui333/terraformer/actions/workflows/test.yml)
[![linter](https://github.com/chenrui333/terraformer/actions/workflows/linter.yml/badge.svg?branch=main)](https://github.com/chenrui333/terraformer/actions/workflows/linter.yml)
[![docs](https://github.com/chenrui333/terraformer/actions/workflows/docs.yml/badge.svg?branch=main)](https://github.com/chenrui333/terraformer/actions/workflows/docs.yml)

A CLI tool that generates `tf`/`json` and `tfstate` files based on existing infrastructure
(reverse Terraform).

Documentation is available at [chenrui333.github.io/terraformer](https://chenrui333.github.io/terraformer/).

**Review AWS before importing:** [Follow the walkthrough](docs/getting-started.md)
to save a read-only inventory, check local state for unmanaged or duplicate
resources, compare accounts with explicit mappings, and request review-only
`import` or `moved` blocks. For a move, use [migration review](docs/migration-review.md)
to combine state ownership, destination gaps and [dependency graphs](docs/relationships.md).
Both guides include offline fixtures and `--detailed-exitcode` examples.

**Upgrading Terraformer:** import into a new folder and compare it with the old output
by using [`upgrade-review`](docs/upgrade-review.md) before you use it with existing state.

# Table of Contents
- [Demo GCP](#demo-gcp)
- [Capabilities](#capabilities)
- [Installation](#installation)
- [Supported Providers](/docs)
    * Major Cloud
        * [Google Cloud](/docs/gcp.md)
        * [AWS](/docs/aws.md)
        * [Azure](/docs/azure.md)
        * [IBM Cloud](/docs/ibmcloud.md)
    * Cloud
        * [DigitalOcean](/docs/digitalocean.md)
        * [Fastly](/docs/fastly.md)
        * [Heroku](/docs/heroku.md)
        * [LaunchDarkly](/docs/launchdarkly.md)
        * [Linode](/docs/linode.md)
        * [NS1](/docs/ns1.md)
        * [OpenStack](/docs/openstack.md)
        * [TencentCloud](/docs/tencentcloud.md)
        * [Vultr](/docs/vultr.md)
        * [Yandex Cloud](/docs/yandex.md)
        * [Ionos Cloud](/docs/ionoscloud.md)
    * Infrastructure Software
        * [Helm](/docs/helm.md)
        * [Kafka](/docs/kafka.md)
        * [Kubernetes](/docs/kubernetes.md)
        * [OctopusDeploy](/docs/octopus.md)
        * [RabbitMQ](/docs/rabbitmq.md)
    * Network
        * [Cloudflare](/docs/cloudflare.md)
        * [Myrasec](/docs/myrasec.md)
        * [PAN-OS](/docs/panos.md)
    * VCS
        * [Azure DevOps](/docs/azuredevops.md)
        * [GitHub](/docs/github.md)
        * [Gitlab](/docs/gitlab.md)
    * Monitoring & System Management
        * [Datadog](/docs/datadog.md)
        * [New Relic](/docs/relic.md)
        * [Mackerel](/docs/mackerel.md)
        * [PagerDuty](/docs/pagerduty.md)
        * [Opsgenie](/docs/opsgenie.md)
        * [Honeycomb.io](/docs/honeycombio.md)
        * [Opal](/docs/opal.md)
    * Community
        * [Keycloak](/docs/keycloak.md)
        * [Logz.io](/docs/logz.md)
        * [Commercetools](/docs/commercetools.md)
        * [Mikrotik](/docs/mikrotik.md)
        * [Xen Orchestra](/docs/xen.md)
        * [Grafana](/docs/grafana.md)
        * [Vault](/docs/vault.md)
    * Identity
        * [Okta](/docs/okta.md)
        * [Auth0](/docs/auth0.md)
        * [AzureAD](/docs/azuread.md)
- [Contributing](#contributing)
- [Developing](#developing)
- [Infrastructure](#infrastructure)

## Demo GCP
[![asciicast](https://asciinema.org/a/243961.svg)](https://asciinema.org/a/243961)

## Capabilities

1.  Generate `tf`/`json` + `tfstate` files from existing infrastructure for all
    supported objects by resource.
2.  Remote state can be uploaded to a GCS bucket.
3.  Connect between resources with `terraform_remote_state` (local and bucket).
4.  Save `tf`/`json` files using a custom folder tree pattern.
5.  Import by resource name and type.
6.  Support Terraform CLI 1.9 through 1.14.

Terraformer uses Terraform providers and is designed to easily support newly added resources.
To upgrade resources with new fields, all you need to do is upgrade the relevant Terraform providers.
```
Import current state to Terraform configuration from a provider

Usage:
   import [provider] [flags]
   import [provider] [command]

Available Commands:
  list        List supported resources for a provider

Flags:
  -b, --bucket string         gs://terraform-state
  -c, --connect                (default true)
  -С, --compact                (default false)
  -x, --excludes strings      firewalls,networks
  -f, --filter strings        compute_firewall=id1:id2:id4
  -h, --help                  help for google
  -O, --output string         output format hcl or json (default "hcl")
  -o, --path-output string     (default "generated")
  -p, --path-pattern string   {output}/{provider}/ (default "{output}/{provider}/{service}/")
      --projects strings
  -z, --regions strings       europe-west1, (default [global])
  -r, --resources strings     firewall,networks or * for all services
  -s, --state string          local or bucket (default "local")
  -v, --verbose               verbose mode
  -n, --retry-number          number of retries to perform if refresh fails
  -m, --retry-sleep-ms        time in ms to sleep between retries

Use " import [provider] [command] --help" for more information about a command.
```
#### Permissions

The tool requires read-only permissions to list service resources.

#### Resources

You can use `--resources` parameter to tell resources from what service you want to import.

To import resources from all services, use `--resources="*"` . If you want to exclude certain services, you can combine the parameter with `--excludes` to exclude resources from services you don't want to import e.g. `--resources="*" --excludes="iam"`.

#### Filtering

Filters are a way to choose which resources `terraformer` imports. It's possible to filter resources by its identifiers or attributes. Supported forms are `service=value`, `Name=field`, `Name=field;Value=value`, and `Type=service;Name=field;Value=value`. Multiple filtering values are separated by `:`. If an identifier contains this symbol, value should be wrapped in `'` e.g. `--filter=resource=id1:'project:dataset_id'`. Values may contain `=` without additional escaping. Identifier-based filters will be executed before Terraformer will try to refresh remote state.

Terraformer validates every supplied filter before initializing the provider. A malformed filter, including one with an unbalanced quote or an empty required component, aborts the entire import instead of falling back to an unfiltered import.

Use `Type` when you need to filter only one of several types of resources. The type can have the prefix of the provider or not: `aws_vpc=VPC_ID` and `vpc=VPC_ID` are the same. Multiple filters can be combined when importing different resource types. An example would be importing all AWS security groups from a specific AWS VPC:
```
terraformer import aws -r sg,vpc --filter Type=sg;Name=vpc_id;Value=VPC_ID --filter Type=vpc;Name=id;Value=VPC_ID
```
Notice how the `Name` is different for `sg` than it is for `vpc`.

##### Migration state version
Terraformer writes Terraform 1.x-compatible provider source addresses into generated state.
For state generated by older Terraformer releases, you can use `replace-provider` to migrate state from previous versions.

Example usage:
```
terraform state replace-provider -auto-approve "registry.terraform.io/-/aws" "hashicorp/aws"
```

##### Resource ID

Filtering is based on Terraform resource ID patterns. To find valid ID patterns for your resource, check the import part of the [Terraform documentation][terraform-providers].

[terraform-providers]: https://www.terraform.io/docs/providers/

Example usage:

```
terraformer import aws --resources=vpc,subnet --filter=vpc=myvpcid --regions=eu-west-1
```
Will only import the vpc with id `myvpcid`. This form of filters can help when it's necessary to select resources by its identifiers.

If you repeat a filter for the same type, a resource must match all of them. To select several resources, put their identifiers in one filter.

In Heroku apps, IBM Cloud load balancers, NS1 zones and Tencent Cloud, some resources belong to a parent, such as the listeners of a load balancer. These rules apply there:

* An ID filter for the parent also leaves out what belongs to other parents.
* If a type has a filter of its own, only this filter selects its resources, below any parent that is read. Heroku without `--team` reads only the apps that a filter names.
* A filter for another field of the parent, such as its name, selects only parents.

For example, `--filter=clb_instance=lb-a --filter=clb_listener=lb-b#lbl-1` imports load balancer `lb-a`, only listener `lbl-1` of `lb-b`, and the rules and attachments of this listener.

##### Field name only

It is possible to filter by specific field name only. It can be used e.g. when you want to retrieve resources only with a specific tag key.

Example usage:

```
terraformer import aws --resources=s3 --filter="Name=tags.Abc" --regions=eu-west-1
```
Will only import the s3 resources that have tag `Abc`. This form of filters can help when the field values are not important from filtering perspective.

##### Field with dots

It is possible to filter by a field that contains a dot.

Example usage:

```
terraformer import aws --resources=s3 --filter="Name=tags.Abc.def" --regions=eu-west-1
```
Will only import the s3 resources that have tag `Abc.def`.

#### Planning

The `plan` command generates a planfile that contains all the resources set to be imported. By modifying the planfile before running the `import` command, you can rename or filter the resources you'd like to import.

Use `terraformer import` directly if your provider relies on private bytes or resource identities. Direct imports preserve both in generated state when the provider returns them. Editable planfiles omit both, so `import plan` cannot restore them. Protect state and planfiles as sensitive data.

Generated configuration can also contain credentials that a provider reads from its API. Terraformer writes a warning to standard error with the resource address and the argument names, but not the values. Check these arguments before you commit or share the files. Terraform and OpenTofu hide only the arguments that the provider marks as sensitive. Others, such as AWS Lambda environment variables, appear in plan output. See [which values are left out, warned about or written](docs/credentials.md).

Some CLIs omit resource identities when exporting state. For example, OpenTofu 1.11.14 retains private bytes but omits resource identity from `state pull` output. This command does not change stored state.

Use the same options as `import`, but supply credentials through the environment
rather than command-line flags (which may also appear in shell history).
Keep `plan.json` private: it contains resource state, filters and output paths.
Never replay an untrusted plan. Review the generated provider configuration,
especially broker addresses and authentication endpoints, before running Terraform.

Older plans may contain plaintext credentials, **even when discovery used
environment variables**. Restrict access to old copies and backups, rotate any
credentials that may have been exposed, and regenerate plans in a fresh directory.
Do not copy secrets into the empty argument slots. For `import plan`, keep the
same trusted environment as for discovery:

- Auth0, commercetools, Heroku, Keycloak, Logz.io, Okta and RabbitMQ: use the
  provider's usual environment settings. Discovery secrets are not saved.
  `KEYCLOAK_CACERT` is saved, so use a certificate-only PEM without private keys.
- GitHub: use `GITHUB_TOKEN` or GitHub App authentication. Before replay,
  set `GITHUB_BASE_URL` to the trusted Enterprise API endpoint matching the
  saved `--base-url`. The default is the public GitHub API. For self-managed
  GitLab, set `GITLAB_BASE_URL` for Terraform; replay ignores saved GitLab
  `--base-url` values. Verify the destination before running Terraform.
- Opsgenie: set `OPSGENIE_API_KEY` and the bare regional host in
  `OPSGENIE_API_URL` before discovery. Replay honors the host saved by discovery.
- Datadog: set `DATADOG_API_KEY` and `DATADOG_APP_KEY`. For a non-default site,
  set `DATADOG_HOST` before replay; the saved `--api-url` is ignored.
  Replay does not use the saved `--email` address.
- For other inline credentials, use `GITLAB_TOKEN`, `MACKEREL_API_KEY`,
  `NEW_RELIC_API_KEY`, `OCTOPUS_CLI_API_KEY`, `PAGERDUTY_TOKEN` or `VAULT_TOKEN`.
  For an explicit Octopus `--server`, set `OCTOPUS_CLI_SERVER` to that exact URL
  on replay. Do not embed credentials or query strings in endpoint URLs.
- Kafka: use environment variables for private keys, SASL passwords and AWS
  container credentials. Use certificate-only PEMs for certificate arguments.
  Replay renders the saved public settings without loading local credentials.

```
$ terraformer plan google --resources=networks,firewall --projects=my-project --regions=global
(snip)

Saving planfile to generated/google/my-project/terraformer/global/plan.json
```

After reviewing/customizing the planfile, begin the import by running `import plan`.

```
$ terraformer import plan generated/google/my-project/terraformer/global/plan.json
```

A planfile records the provider version that converted its resources, because
some arguments depend on the defaults of that version. `import plan` writes this
version as the constraint. It stops if another minor version or an earlier patch
of the provider is installed or locked, or if it cannot tell which plugin
Terraform would use. A prerelease has to match exactly. Older planfiles do not have the version. For them
the constraint still comes from the installed provider, or is left out if there
is none.

### Resource structure

Terraformer by default separates each resource into a file, which is put into a given service directory.

The default path for resource files is `{output}/{provider}/{service}/{resource}.tf` and can vary for each provider.

It's possible to adjust the generated structure by:
1. Using `--compact` parameter to group resource files within a single service into one `resources.tf` file
2. Adjusting the `--path-pattern` parameter and passing e.g. `--path-pattern {output}/{provider}/` to generate resources for all services in one directory

It's possible to combine `--compact` `--path-pattern` parameters together.

### Installation

Both Terraformer and a Terraform provider plugin need to be installed.

#### Terraformer

**From releases**
For a smaller install, use a command key such as `google`, `aws` or `azure`
(not `azurerm`). Use `all` for the full CLI. The Linux and macOS example
below uses GitHub CLI and checks the download against the same release's
SHA-256 manifest before installation. Use a fresh directory.

```sh
(
  set -eu
  PROVIDER=github
  OS="$(uname -s | tr '[:upper:]' '[:lower:]')"
  ARCH="$(uname -m | sed -e 's/x86_64/amd64/' -e 's/aarch64/arm64/')"
  repo=chenrui333/terraformer
  tag="$(gh release view -R "$repo" --json tagName --jq .tagName)"
  file="terraformer-${PROVIDER}-${OS}-${ARCH}"
  sums="terraformer_${tag#v}_checksums.txt"
  gh release download "$tag" -R "$repo" -p "$file" -p "$sums"
  if command -v sha256sum >/dev/null; then
    awk -v f="$file" '$2 == f' "$sums" | sha256sum -c -
  else
    awk -v f="$file" '$2 == f' "$sums" | shasum -a 256 -c -
  fi
  sudo install -m 755 "$file" /usr/local/bin/terraformer
)
```

Run `terraformer version` to check the installed version. Starting with
v0.16.0, `terraformer version --commit` prints the source commit, or
`unknown` for builds without commit metadata.

**From source**
1.  Run `git clone <terraformer repo> && cd terraformer/`
2.  Run `go mod download`
3.  Run `CGO_ENABLED=0 go build -tags=disable_grpc_modules,grpcnotrace,validator_novalidatefn` for all
    providers, `go run build/main.go github` for one, or
    `go run build/main.go aws,google` for a comma-separated subset.
    The last example writes `terraformer-aws-google`. Both builders select
    commands at compile time and leave the source unchanged.
    On Apple silicon, omitting `CGO_ENABLED=0` from the all-provider build can
    stop the Go linker with `machorelocsect: size mismatch`.

The release profile omits optional Google Cloud Storage gRPC DirectPath
registrations, gRPC's debug trace pages and a struct validation rule that no
included SDK uses. It retains HTTP bucket operations and Terraform plugin RPCs.

**Opt-in operations profiles**

From the repository root, choose a smaller, local-state-only binary:

| Command | Binary | Providers |
| --- | --- | --- |
| `go run ./build -profile infra` | `terraformer-infra` | AWS, GitHub, Datadog, Cloudflare |
| `go run ./build -profile cluster` | `terraformer-cluster` | Kubernetes, Helm |

For a smaller infrastructure binary, run `go run ./build -profile infra -aws-core`.
`terraformer-infra-core` keeps GitHub, Datadog and Cloudflare unchanged but
limits AWS to common networking, compute, IAM, storage and messaging services.
Run `./terraformer-infra-core import aws list` for the exact catalog. Specify
AWS services explicitly, for example `--resources=vpc,subnet,sg`. A wildcard,
an unavailable service (even in `--excludes`), or a saved plan that requires
an unavailable service is an error. Omit `-aws-core` for the complete catalog.

Either profile accepts `-with vault`, `-with okta` or `-with vault,okta`.
Optional names are sorted in the filename (for example,
`terraformer-infra-okta-vault`). Use `-o FILE` to choose a different path.
These are source builds only, not additional release downloads. Install the
Terraform provider plugins separately as usual.

Both profiles use `tfm_local`, which excludes **GCS publication and recovery**.
Do not use `--state=bucket`, `--bucket` or a saved bucket plan with them.
Use a regular build such as `go run ./build kubernetes,helm` for GCS.
Local output and local recovery remain available. `tfm_local` does not
exclude cloud dependencies required by selected providers. For other
local-only providers, run `go run ./build -local github`, which writes
`terraformer-github-local`.

For repeatable measurements, use the same checkout, Go toolchain and target
architecture and run `bash build/check-profiles.sh`. It prints installed
bytes and SHA-256 for each native profile, compares repeat builds and tests
the compiled import, plan and replay provider sets. The named profiles turn
off cgo, workspace overrides and VCS stamping, trim source paths and strip
debug symbols; `version --commit` reports `unknown`. Release builds and
their GCS support are unchanged.

#### Terraform Providers

Create a working folder and initialize the Terraform provider plugin.  This folder will be where you run Terraformer commands.

Run ```terraform init``` against a ```versions.tf``` file to install the plugins required for your platform. For example, if you need plugins for the google provider, ```versions.tf``` should contain:
```
terraform {
  required_providers {
    google = {
      source = "hashicorp/google"
    }
  }
  required_version = ">= 1.9, < 1.15"
}
```

Or, copy your Terraform provider's plugin(s) from the list below to folder `~/.terraform.d/plugins/`, as appropriate.

Links to download Terraform provider plugins:
* Major Cloud
    * Google Cloud provider >2.11.0 - [here](https://releases.hashicorp.com/terraform-provider-google/)
    * AWS provider >2.25.0 - [here](https://releases.hashicorp.com/terraform-provider-aws/)
    * Azure provider >1.35.0 - [here](https://releases.hashicorp.com/terraform-provider-azurerm/)
* Cloud
    * DigitalOcean provider >1.9.1 - [here](https://releases.hashicorp.com/terraform-provider-digitalocean/)
    * Heroku provider >2.2.1 - [here](https://releases.hashicorp.com/terraform-provider-heroku/)
    * LaunchDarkly provider >=2.28.0 - [here](https://releases.hashicorp.com/terraform-provider-launchdarkly/)
    * Linode provider >1.8.0 - [here](https://releases.hashicorp.com/terraform-provider-linode/)
    * [OpenStack](docs/openstack.md): [3.x](https://registry.terraform.io/providers/terraform-provider-openstack/openstack/latest) for Cinder v3; pin [1.54.1](https://registry.terraform.io/providers/terraform-provider-openstack/openstack/1.54.1) for legacy v1/v2 volumes.
    * TencentCloud provider >1.50.0 - [here](https://releases.hashicorp.com/terraform-provider-tencentcloud/)
    * Vultr provider >=2.16.0 - [Vultr Terraform provider releases](https://github.com/vultr/terraform-provider-vultr/releases)
    * Yandex provider >0.42.0 - [here](https://releases.hashicorp.com/terraform-provider-yandex/)
    * Ionoscloud provider >6.3.3 - [here](https://github.com/ionos-cloud/terraform-provider-ionoscloud/releases)
* Infrastructure Software
    * Helm provider - [here](https://releases.hashicorp.com/terraform-provider-helm/)
    * Kafka provider >=0.13.1 - [here](https://github.com/Mongey/terraform-provider-kafka/releases)
    * Kubernetes provider >=1.9.0 - [here](https://releases.hashicorp.com/terraform-provider-kubernetes/)
    * RabbitMQ provider >=1.1.0 - [here](https://releases.hashicorp.com/terraform-provider-rabbitmq/)
* Network
    * Myrasec provider >1.44 - [here](https://github.com/Myra-Security-GmbH/terraform-provider-myrasec)
    * Cloudflare provider >=5.19.1 - [Cloudflare provider releases](https://github.com/cloudflare/terraform-provider-cloudflare/releases)
    * [Fastly 10.5.0](docs/fastly.md) — [provider releases](https://github.com/fastly/terraform-provider-fastly/releases)
    * NS1 provider >1.8.3 - [here](https://releases.hashicorp.com/terraform-provider-ns1/)
    * [PAN-OS >= 1.8.3, < 2.0.0 (default); 2.0.15 (opt-in objects, security profiles, network configuration and rule subsets)](docs/panos.md)
* VCS
    * GitHub provider >=2.2.1 - [here](https://releases.hashicorp.com/terraform-provider-github/)
* Monitoring & System Management
    * [Datadog >= 4.9.0](docs/datadog.md)
    * New Relic provider >2.0.0 - [here](https://releases.hashicorp.com/terraform-provider-newrelic/)
    * Mackerel provider > 0.0.6 - [here](https://github.com/mackerelio-labs/terraform-provider-mackerel)
    * Pagerduty >=1.9 - [here](https://releases.hashicorp.com/terraform-provider-pagerduty/)
    * Opsgenie >= 0.6.0 [here](https://releases.hashicorp.com/terraform-provider-opsgenie/)
    * [Honeycomb.io >= 0.44.0, < 1.0.0 for flexible boards](docs/honeycombio.md)
    * [Opal 2.0.2 for full support](docs/opal.md)
* Community
    * Keycloak provider >=1.19.0 - [here](https://github.com/mrparkers/terraform-provider-keycloak/)
    * [Logz.io >= 1.19.0](docs/logz.md)
    * Commercetools provider >= 0.21.0 - [here](https://github.com/labd/terraform-provider-commercetools)
    * Mikrotik provider >= 0.2.2 - [here](https://github.com/ddelnano/terraform-provider-mikrotik)
    * [Octopus Deploy 1.22.2](docs/octopus.md)
    * [Xen Orchestra 0.42.0](docs/xen.md) — [provider registry](https://registry.terraform.io/providers/vatesfr/xenorchestra/0.42.0/docs)
    * Vault provider - [here](https://github.com/hashicorp/terraform-provider-vault)
    * Auth0 provider - [Auth0 Terraform provider](https://github.com/auth0/terraform-provider-auth0)
    * AzureAD provider - [here](https://github.com/hashicorp/terraform-provider-azuread)

Information on provider plugins:
https://www.terraform.io/docs/configuration/providers.html


## High-Level steps to add new provider

See [docs/provider-architecture.md](docs/provider-architecture.md) for the
provider lifecycle, wiring checklist, importability model, and close-out
expectations.

 * Register the provider command and factory together in `cmd/provider_cmd_<name>.go` with its matching build constraint.
 * Create a folder under terraformer/providers/ for your provider
 * Create two files under this folder
   * <provide_name>_provider.go
   * <provide_name>_service.go
* Initialize all provider's supported services in <provide_name>_provider.go file
* Create script for each supported service in same folder

## Contributing

If you have improvements or fixes, we would love to have your contributions.
Please read [CONTRIBUTING.md](./CONTRIBUTING.md) for more information on the process we would like
contributors to follow.

## Developing

Terraformer was built so you can easily add new providers of any kind.

Process for generating `tf`/`json` + `tfstate` files:

1.  Call GCP/AWS/other api and get list of resources.
2.  Iterate over resources and take only the ID (we don't need mapping fields!).
3.  Call to provider for readonly fields.
4.  Call to infrastructure and take tf + tfstate.

## Infrastructure

1.  Call to provider using the refresh method and get all data.
2.  Convert refresh data to go struct.
3.  Generate HCL file - `tf`/`json` files.
4.  Generate `tfstate` files.

All mapping of resource is made by providers and Terraform. Upgrades are needed only
for providers.

##### GCP compute resources

For GCP compute resources, use generated code from
`providers/gcp/gcp_compute_code_generator`.

To regenerate code:

```
go run providers/gcp/gcp_compute_code_generator/*.go
```

### Similar projects

#### [terraforming](https://github.com/dtan4/terraforming)

##### Terraformer Benefits

* Simpler to add new providers and resources - already supports AWS, GCP, GitHub, Kubernetes, and Openstack. Terraforming supports only AWS.
* Better support for Terraform 1.x-compatible HCL + tfstate.
* If a provider adds new attributes to a resource, there is no need change Terraformer code - just update the Terraform provider on your laptop.
* Automatically supports connections between resources in HCL files.

##### Comparison

Terraforming gets all attributes from cloud APIs and creates HCL and tfstate files with templating. Each attribute in the API needs to map to attribute in Terraform. Generated files from templating can be broken with illegal syntax. When a provider adds new attributes the terraforming code needs to be updated.

Terraformer instead uses Terraform provider files for mapping attributes, HCL library from Hashicorp, and Terraform code.

Look for S3 support in terraforming here and official S3 support
Terraforming lacks full coverage for resources - as an example you can see that 70% of S3 options are not supported:

* terraforming - https://github.com/dtan4/terraforming/blob/master/lib/terraforming/template/tf/s3.erb
* official S3 support - https://www.terraform.io/docs/providers/aws/r/s3_bucket

## License

Terraformer is primarily licensed under Apache-2.0.
The Terraform compatibility code under `terraformutils/tfcompat` and the HCL
scanner under `internal/hcltoken` include files licensed under MPL-2.0; see
[LICENSE-MPL-2.0](LICENSE-MPL-2.0) and the per-file SPDX headers. Each release
links the tagged source of these files.

See [LICENSE](LICENSE) for the full text.
