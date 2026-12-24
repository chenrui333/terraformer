### Use with Helm

Terraformer imports Helm releases through the HashiCorp `helm` provider.

Supported resources:

* `release`

Example:

```sh
terraformer import helm --resources=release
```

Helm provider authentication follows the standard Helm and Kubernetes client
configuration. Terraformer uses the same current kubeconfig path, `KUBECONFIG`,
`KUBE_CONFIG_PATH`, or `KUBE_CONFIG_PATHS` setting for discovery and provider
refresh. Choose only one of `KUBE_CONFIG_PATH` and `KUBE_CONFIG_PATHS`.
Terraformer passes resolved settings to the provider subprocess without
changing the calling process environment. When both provider-style `KUBE_*` variables
and Helm/client-go variables are set, the provider-style kubeconfig and context
settings are used for discovery so discovery and refresh target the same
cluster. Provider-style host, token, CA data, client certificate, basic auth,
proxy, and kubeconfig context override environment variables are also applied to
Helm discovery. Terraformer does not write kubeconfig contents or Kubernetes
credentials into generated configuration; use the current kubeconfig context,
`HELM_*` environment variables, or provider configuration supported by the
HashiCorp `helm` provider.

`import` and `plan` require `get` on the `kube-system` Namespace, including
when using SQL storage. Terraformer verifies the UID before discovery and
again before writing. The API server, UID and storage driver distinguish
output owners. Use a separate destination per cluster and SQL store. Back up
older output and regenerate unverified plans in a fresh destination.
`import plan` retains the original scope offline; set the same trusted
provider environment before running Terraform or OpenTofu.

Release discovery reads Helm storage metadata without initializing chart,
registry or plugin actions. The default Secret driver and the ConfigMap driver
page through all accessible namespaces. With `HELM_DRIVER=sql`, supply the
PostgreSQL connection string through `HELM_DRIVER_SQL_CONNECTION_STRING`
using your secret manager. Use a read-only login with `SELECT` on the existing
`releases_v1` table. Discovery does not run migrations. An unreadable record
or a release larger than 64 MiB when decoded stops the import rather than
silently selecting an older revision.

For Secret and ConfigMap storage, Terraformer also checks the latest record
for another owner, such as an owner reference or a GitOps controller writing
its data. Broad discovery logs how many releases it skipped for this reason
without listing their names. If you request one of these releases by exact ID,
the command reports that ID and fails the entire selection rather than
importing an older revision or only the other IDs.
SQL storage has no Kubernetes ownership metadata. Check the release
manager before adoption; do not import chart children separately through
the [Kubernetes provider](kubernetes.md#controller-ownership).
To import a specific release or avoid broad namespace listing, use the provider-compatible
`namespace/name` import ID:

```sh
terraformer import helm --resources=release --filter=release=default/nginx
```

Multiple exact IDs can be supplied with the normal Terraformer filter value
separator:

```sh
terraformer import helm --resources=release --filter=release=default/nginx:kube-system/metrics-server
```

Broad discovery imports a release only when its latest revision is in
`deployed` state; otherwise the release is skipped. Historical or superseded
revisions, uninstalled or uninstalling releases, pending install/upgrade/rollback
releases, failed releases, and unknown states are skipped. Failed releases are
not imported because the provider refresh path is not treated as safe for this
lane.

Generated resources seed only fields that can be recovered safely from Helm
release metadata:

* `name`
* `namespace`
* `chart`, when the chart name is present in release metadata
* `version`, when the chart version is present in release metadata
* `description`, when it is a simple non-sensitive status description

Terraformer does not synthesize `repository` because Helm release metadata does
not reliably preserve the authored repository URL or OCI source. Terraformer
also does not export authored `values`, `set`, `set_list`, `set_sensitive`, or
`set_wo` blocks, rendered manifests, Kubernetes Secret data, Helm repository
credentials, OCI credentials, kubeconfig contents, or Kubernetes credentials.
Provider refresh may recover Helm metadata from the live release; Terraformer
strips value-bearing release metadata before writing generated state.
If a release requires these values for future applies, add them manually after
reviewing the original chart and deployment inputs.
