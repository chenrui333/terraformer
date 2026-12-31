### Use with GCP

In order to access the information from your Google Project, you need to provide authentication credentials
by setting up the environment variable `GOOGLE_APPLICATION_CREDENTIALS` with the file path of the JSON
file that contains your service account key. 

[![asciicast](https://asciinema.org/a/243961.svg)](https://asciinema.org/a/243961)

Example:

```
terraformer import google --resources=forwardingRules,regionBackendServices --connect=true --regions=europe-west1,europe-west4 --projects=aaa,fff
terraformer import google --resources=firewall --filter=compute_firewall=rule1:rule2:rule3 --regions=global --projects=aaa,fff
```

For google-beta provider:

```
terraformer import google --resources=gcs,forwardingRules,httpHealthChecks --regions=europe-west4 --projects=aaa --provider-type beta
```

Each project and region gets a separate service inventory. For multiple
projects or regions, keep `{provider}/{service}` together in `--path-pattern`
so output includes the project and region. Terraformer rejects duplicate or
colliding scopes before starting discovery. To replay a saved
`google-beta` plan with `terraformer import plan`, use a build that includes
Google and the same Terraformer version that created the plan. The provider
name and saved provider type must agree: `google` with no variant or
`google-beta` with `beta`.

List of supported GCP services:

*   `addresses`
    * `google_compute_address`
*   `artifactRegistry` (see [location-scoped services](#location-scoped-services))
    * `google_artifact_registry_repository`
*   `autoscalers`
    * `google_compute_autoscaler`
*   `backendBuckets`
    * `google_compute_backend_bucket`
*   `backendServices`
    * `google_compute_backend_service`
*   `bigQuery`
    * `google_bigquery_dataset`
    * `google_bigquery_table`
*   `cloudFunctions`
    * `google_cloudfunctions_function`
    * `google_cloudfunctions2_function`
*   `cloudRun` (regional, image-based services)
    * `google_cloud_run_v2_service`
*   `cloudbuild`
    * `google_cloudbuild_trigger`
*   `cloudsql`
    * `google_sql_database`
    * `google_sql_database_instance`
*   `cloudtasks`
    * `google_cloud_tasks_queue`
*   `dataProc`
    * `google_dataproc_cluster`
*   `disks`
    * `google_compute_disk`
*   `dns`
    * `google_dns_managed_zone`
    * `google_dns_record_set`
*   `externalVpnGateways`
    * `google_compute_external_vpn_gateway`
*   `firewall`
    * `google_compute_firewall`
*   `forwardingRules`
    * `google_compute_forwarding_rule`
*   `gcs` (see [bucket access migration](#bucket-access-migration))
    * `google_storage_bucket`
    * `google_storage_bucket_iam_member`
    * `google_storage_notification`
*   `gke`
    * `google_container_cluster`
    * `google_container_node_pool`
*   `globalAddresses`
    * `google_compute_global_address`
*   `globalForwardingRules`
    * `google_compute_global_forwarding_rule`
*   `healthChecks`
    * `google_compute_health_check`
*   `httpHealthChecks`
    * `google_compute_http_health_check`
*   `httpsHealthChecks`
    * `google_compute_https_health_check`
*   `iam`
    * `google_project_iam_custom_role`
    * `google_project_iam_member`
    * `google_service_account`
*   `images`
    * `google_compute_image`
*   `instanceGroupManagers`
    * `google_compute_instance_group_manager`
*   `instanceGroups`
    * `google_compute_instance_group`
*   `instanceTemplates`
    * `google_compute_instance_template`
*   `instances`
    * `google_compute_instance`
*   `interconnectAttachments`
    * `google_compute_interconnect_attachment`
*   `kms` (see [location-scoped services](#location-scoped-services))
    * `google_kms_crypto_key`
    * `google_kms_key_ring`
*   `logging`
    * `google_logging_metric`
*   `memoryStore`
    * `google_redis_instance`
*   `monitoring`
    * `google_monitoring_alert_policy`
    * `google_monitoring_group`
    * `google_monitoring_notification_channel`
    * `google_monitoring_uptime_check_config`
    * Uptime checks with request headers other than common ones such as `Host` are skipped, or rejected if selected by exact ID, and so are checks with masked headers, because an update would store the mask. The same applies to a path with a query parameter such as `key` or `token`.
*   `networkEndpointGroups`
    * `google_compute_network_endpoint_group`
*   `networks`
    * `google_compute_network`
*   `nodeGroups`
    * `google_compute_node_group`
*   `nodeTemplates`
    * `google_compute_node_template`
*   `packetMirrorings`
    * `google_compute_packet_mirroring`
*   `project`
    * `google_project`
*   `pubsub`
    * `google_pubsub_subscription`
    * `google_pubsub_topic`
*   `regionAutoscalers`
    * `google_compute_region_autoscaler`
*   `regionBackendServices`
    * `google_compute_region_backend_service`
*   `regionDisks`
    * `google_compute_region_disk`
*   `regionHealthChecks`
    * `google_compute_region_health_check`
*   `regionInstanceGroupManagers` (see [regional instance groups](#regional-instance-groups))
    * `google_compute_region_instance_group_manager`
*   `regionSslCertificates` ([reported, not imported](#regional-ssl-certificates))
*   `regionTargetHttpProxies`
    * `google_compute_region_target_http_proxy`
*   `regionTargetHttpsProxies`
    * `google_compute_region_target_https_proxy`
*   `regionUrlMaps`
    * `google_compute_region_url_map`
*   `reservations`
    * `google_compute_reservation`
*   `resourcePolicies`
    * `google_compute_resource_policy`
*   `routers`
    * `google_compute_router`
    * `google_compute_router_nat`
*   `routes` (static routes)
    * `google_compute_route`
*   `schedulerJobs`
    * `google_cloud_scheduler_job`
    * Jobs are skipped, or rejected if selected by exact ID, if a request header can contain a credential or the URL has a login or a query parameter such as `key` or `token`. Common headers such as `Content-Type`, and forwarding and tracing headers, are fine.
*   `secretManager` (metadata only)
    * `google_secret_manager_secret`
*   `securityPolicies`
    * `google_compute_security_policy`
*   `sslCertificates` (Google-managed certificates)
    * `google_compute_managed_ssl_certificate`
*   `sslPolicies`
    * `google_compute_ssl_policy`
*   `subnetworks`
    * `google_compute_subnetwork`
*   `targetHttpProxies`
    * `google_compute_target_http_proxy`
*   `targetHttpsProxies`
    * `google_compute_target_https_proxy`
*   `targetInstances`
    * `google_compute_target_instance`
*   `targetPools`
    * `google_compute_target_pool`
*   `targetSslProxies`
    * `google_compute_target_ssl_proxy`
*   `targetTcpProxies`
    * `google_compute_target_tcp_proxy`
*   `targetVpnGateways`
    * `google_compute_vpn_gateway`
*   `urlMaps`
    * `google_compute_url_map`
*   `vpnTunnels`
    * `google_compute_vpn_tunnel`

Your `tf` and `tfstate` files are written by default to
`generated/{provider}/{project}/{service}/{region}/`, where `{provider}` is
`google` or `google-beta`.

#### Regions

`--regions` defaults to `global`, which covers global resources. Services of one
region or its zones, such as `instances`, `disks`, `addresses`, `subnetworks`,
`cloudFunctions` and `memoryStore`, need a concrete region, for example
`--regions=global,us-central1`. Without one, the import reads the other services
and reports these as not read. With `--strict` it then stops.

#### Networks, DNS and load balancers

- `routers` imports each router and its Cloud NAT gateways. NAT IDs use
  `PROJECT/REGION/ROUTER/NAT`. A typed filter for one type skips the other.
- `routes` imports static routes. Subnet, peering and Network Connectivity
  Center routes are created by those resources and have no Terraform resource
  of their own.
- `dns` leaves the SOA and zone-apex NS records to Cloud DNS, which creates them
  with the zone. NS records that delegate a subdomain are imported.
- `sslCertificates` skips self-managed certificates because Google does not
  return their private keys.

#### Location-scoped services

`kms` and `artifactRegistry` import the location of each selected region. Use
`--regions=global` for the locations no region covers: `global`,
multi-regions such as `us` and dual-regions such as `nam4`. For example, import
regional and multi-region key rings together:

```
terraformer import google --projects=demo --regions=global,us-central1 --resources=kms
```

`cloudbuild` follows the same rule: `--regions=global` imports the global
triggers and `--regions=us-central1` those of that region. Earlier releases
imported the global triggers in every pass and never a regional one. If you
select only regions and the project has global triggers, the import reports them
as not read. If it cannot check for global triggers, for example because access
is denied, it reports that too, and `--strict` refuses the import. In both cases,
you can select the triggers of the region by ID instead.

Earlier releases listed only the `global` key rings, whichever regions were
selected. Key ring IDs are now
`projects/PROJECT/locations/LOCATION/keyRings/NAME`, matching `key_ring` on the
keys; update saved filters that use the shorter form. The `autokey` ring belongs
to Cloud KMS Autokey and is imported only when its ID is selected.
Repositories that Cloud Functions manages are skipped.

`secretManager` reads secret settings such as replication, rotation, labels and
annotations. It never lists or reads secret versions. Regional secrets
(`google_secret_manager_regional_secret`) use separate endpoints and are not
listed. Import a secret version separately only
if you accept that Terraform stores its payload in state.

#### Cloud SQL, Pub/Sub and project IAM

Use a single `global` pass for these project-wide services. A typed filter
selects just that resource type within its service. To include related types,
supply a filter for each or omit the filters. Examples:

```
terraformer import google --projects=demo --regions=global --resources=cloudsql --filter="sql_database='orders:app'"
terraformer import google --projects=demo --regions=global --resources=pubsub --filter=pubsub_topic=demo/events --filter=pubsub_subscription=worker
terraformer import google --projects=demo --regions=global --resources=iam --filter='Type=project_iam_member;Name=role;Value=roles/pubsub.subscriber'
```

- Cloud SQL instance filters use `INSTANCE`; database filters use
  `INSTANCE:DATABASE` (quote the value to preserve the colon). Terraformer's
  ID is distinct from the manual Terraform import path
  `projects/PROJECT/instances/INSTANCE/databases/DATABASE`. Only runnable
  managed instances are imported: failed, suspended and external instances are
  skipped. Databases are read from active primaries, excluding engine system
  databases. Database labels now separate the instance
  and database with an escaped colon to avoid ambiguous hyphenated pairs.
- Pub/Sub topic IDs are `PROJECT/TOPIC`; subscription IDs are `SUBSCRIPTION`.
  An imported subscription references a topic only when the matching topic
  in the same project was retained. Detached, orphaned and Analytics Hub
  subscriptions are skipped, as are push endpoints containing user
  information, query parameters or fragments. Topics and subscriptions with a
  delivery or ingestion error are imported.
- Service accounts use `projects/PROJECT/serviceAccounts/EMAIL`, custom roles
  use `projects/PROJECT/roles/ROLE_ID`, and project grants are non-authoritative
  members. Member-only discovery reads IAM policy version 3 without listing
  accounts or roles. Project member IDs now use `PROJECT/ROLE/PRINCIPAL`
  with `/TITLE/DESCRIPTION/EXPRESSION` for conditions, rather than concatenating
  the role and principal. Use a field filter for conditions with punctuation.
  Deleted principals are skipped and ambiguous condition titles fail discovery.
  Only accounts under `iam.gserviceaccount.com` are imported, not the App Engine
  and Compute Engine defaults. The roles that Google grants to its own service
  agents are skipped unless a typed filter selects the member; other roles
  granted to those agents are imported.

A name in a typed filter without a project, such as `pubsub_subscription=worker`,
is looked up in every project of `--projects` and may be missing from some of
them. An ID containing the project must exist. An untyped filter lists the
collection instead, since the name can belong to another type.

For existing Cloud SQL database or project IAM member output, regenerate into
a clean directory. Reconcile the changed addresses and member IDs with your
existing state before applying; do not manage a grant twice or alongside
authoritative bindings or policies.

#### Cloud Run services

Select a concrete region, not `global`. Use a Google provider with
`google_cloud_run_v2_service` support (qualification uses v8.12.0):

```
terraformer import google --projects=demo --regions=us-central1 --resources=cloudRun --filter=cloud_run_v2_service=projects/demo/locations/us-central1/services/orders
```

Only ready, regional image-based services are imported. Cloud Functions
backends, managed or source-built services, multi-region services and services
whose latest deployment failed are excluded. Services with inline environment
values, command or argument overrides, annotations, sandboxes or HTTP probes
with headers or query parameters are skipped to avoid exporting credentials.
Secret Manager environment references are retained without fetching secret
values. Review image and service metadata before sharing any output.

#### Skipped and changing objects

For Cloud SQL, Pub/Sub, IAM and Cloud Run, each object that cannot be imported
is logged with the reason. Selecting one by ID or name in a typed filter fails
the import instead. The import also fails while a selected Cloud SQL instance or
Cloud Run service is being created, updated, maintained or deleted. Retry it
later: output without that object would make Terraform plan to destroy it.

Terraformer also skips `gke-` instances and Cloud Composer clusters. Selecting
one by ID or name fails the import. A cluster name that also matches one of your
own clusters imports yours and logs the Composer cluster.

GKE, Cloud Functions, Memorystore and BigQuery imports fail while Google reports
a selected location as unreachable. Retry later.

#### Throttled and failed requests

Terraformer repeats a read if Google limits the request rate, if the service
answers 500, 502, 503 or 504, or if the connection breaks. It tries up to 8
times. The waits grow from about 1 to 32 seconds, or follow the time that Google
asks for. They end after 2 minutes for one request, and after 10 minutes for all
requests of a command. An interrupt ends a wait too.

If the retries do not help, the service fails and the import is incomplete. The
reason is `rate-limit` if Google still limits the requests, or else
`incomplete-discovery`. A denied, invalid or missing request is never repeated.
There is no option for this. To send fewer requests, select fewer services.

#### Names shared across locations

`gke` imports the clusters of each selected region and its zones.
`--regions=global`, the default, imports every location except the regions listed
beside it. A filter that selects only clusters outside all selected regions
fails.

Clusters, instances and zonal instance group managers can share a name across
locations. Terraformer then adds the location to their ID. Filters accept the
name, which selects all of them, or the full ID, such as
`projects/PROJECT/zones/ZONE/instances/NAME`.

An address gets the location only if several objects of that name remain after
filtering. An object that a filter selects alone keeps its plain address. In the
same way, BigQuery datasets or tables that share a friendly name use their IDs
as addresses.

#### Regional SSL certificates

`regionSslCertificates` logs regional certificates but does not import them.
`google_compute_region_ssl_certificate` requires the private key, which Google
does not return, and the provider has no resource for Google-managed regional
certificates. Selecting a certificate by name in a typed filter fails. Earlier
releases generated configuration that Terraform rejects.

#### Regional instance groups

The former `regionInstanceGroups` selector referred to
`google_compute_region_instance_group`, a **data source only** in both
[Google](https://github.com/hashicorp/terraform-provider-google/blob/v8.12.0/google/services/compute/data_source_google_compute_region_instance_group.go#L211)
and [Google Beta](https://github.com/hashicorp/terraform-provider-google-beta/blob/v8.12.0/google-beta/services/compute/data_source_google_compute_region_instance_group.go#L211).
Remove it and its typed filters and regenerate old plans in a clean directory.
Do not rename group state to a manager or a zonal group. Use a Terraform data
source for a lookup, or import the **manager** if you intend to manage it:

```
terraformer import google --resources=regionInstanceGroupManagers --projects=demo --regions=us-central1 --filter=compute_region_instance_group_manager=web
```

Terraformer filters by manager name within the selected project and region.
For manual Terraform import, the full manager ID is
`projects/PROJECT/regions/REGION/instanceGroupManagers/NAME`. The manager's
`instance_group` attribute identifies the underlying group. Zonal
`instanceGroups` and `instanceGroupManagers` remain separate selectors.

#### Bucket access migration

`gcs` now imports **non-authoritative IAM members only** for bucket access.
A member manages one grant; it does not replace a role's members or the entire
policy. Do not combine the generated grants with an authoritative policy for
the same bucket or a binding for the same role. Use a single region (for
example, `global`) for this project-wide inventory.

- Discovery requests IAM policy version 3. Conditional grants retain their
  title, description and expression. Use a provider supporting bucket IAM
  conditions; the ID format below follows [Google v8.12.0](https://github.com/hashicorp/terraform-provider-google/blob/v8.12.0/google/tpgiamresource/resource_iam_member.go).
  Ambiguous condition titles for the same role and principal fail discovery.
- Deleted principals and `roles/storage.legacy*` grants are omitted. Manage
  ACLs separately: bucket ACLs can overlap legacy grants, and neither
  `google_storage_bucket_acl` nor `google_storage_default_object_acl` has an
  importer in that provider version. No ACLs are synthesized for uniform or
  fine-grained buckets.
- A typed bucket filter selects just the bucket. For members, use e.g.
  `--filter="Type=storage_bucket_iam_member;Name=member;Value='user:reader@example.org'"`.
  For exact IDs quote the whole value inside the filter to preserve colons:
  `--filter="storage_bucket_iam_member='b/demo/roles/storage.objectViewer/user:reader@example.org'"`.
  Conditional state IDs append `/TITLE/DESCRIPTION/EXPRESSION`. Terraform's
  manual import argument is instead `b/BUCKET ROLE MEMBER [TITLE]`.

**Upgrading existing output:** Back up the configuration and state, then
regenerate in a clean directory and, for remote state, a new prefix. Do not
apply the new output over old files. Old member addresses used just the
bucket, so a single old address cannot be mapped to every grant. The new labels
use the bucket plus a digest of the full provider state ID. Compare bucket,
role, principal and condition against live IAM and the old state. Move only
verified one-to-one member matches, and import missing members if adopting
them in an existing workspace. Remove superseded policy, binding and ACL
addresses from **state without destroying remote access** and retire their
configuration together. If retaining authoritative management, exclude the
member resources instead. Review `terraform plan` for grants or revocations
before applying. Regenerate old saved plans; Terraformer rejects overlapping
access models and bucket-only member IDs rather than migrating them in place.
