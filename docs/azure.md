# Use with Azure

## Authentication

### Supported Methods

- [Azure CLI](https://registry.terraform.io/providers/hashicorp/azurerm/latest/docs/guides/azure_cli)
- [managed identities for Azure resources](https://registry.terraform.io/providers/hashicorp/azurerm/latest/docs/guides/managed_service_identity)
- [Service Principal with Client Certificate](https://registry.terraform.io/providers/hashicorp/azurerm/latest/docs/guides/service_principal_client_certificate)
- [Service Principal with Client Secret](https://registry.terraform.io/providers/hashicorp/azurerm/latest/docs/guides/service_principal_client_secret)
- [Service Principal with Open ID Connect](https://registry.terraform.io/providers/hashicorp/azurerm/latest/docs/guides/service_principal_oidc)

### Examples

``` sh
# Using Azure CLI (az login)
export ARM_SUBSCRIPTION_ID=[SUBSCRIPTION_ID]

# Using Managed identities for Azure resources
export ARM_SUBSCRIPTION_ID=[SUBSCRIPTION_ID]
export ARM_CLIENT_ID=[CLIENT_ID]  # only necessary for user assigned identity
export ARM_TENANT_ID=[TENANT_ID]
export ARM_USE_MSI=true
export ARM_MSI_ENDPOINT=[ARM_MSI_ENDPOINT] # only necessary when the msi endpoint is different than the well-known one

# Using Service Principal with Client Certificate
export ARM_SUBSCRIPTION_ID=[SUBSCRIPTION_ID]
export ARM_CLIENT_ID=[CLIENT_ID] # only necessary for user assigned identity
export ARM_TENANT_ID=[TENANT_ID]
export ARM_CLIENT_CERTIFICATE_PATH="/path/to/my/client/certificate.pfx"
export ARM_CLIENT_CERTIFICATE_PASSWORD=[CLIENT_CERTIFICATE_PASSWORD]

# Using Service Principal with Client Secret
export ARM_SUBSCRIPTION_ID=[SUBSCRIPTION_ID]
export ARM_CLIENT_ID=[CLIENT_ID]
export ARM_TENANT_ID=[TENANT_ID]
export ARM_CLIENT_SECRET=[CLIENT_SECRET]

# Using Service Principal with Open ID Connect
export ARM_SUBSCRIPTION_ID=[SUBSCRIPTION_ID]
export ARM_CLIENT_ID=[CLIENT_ID]
export ARM_TENANT_ID=[TENANT_ID]
export ARM_USE_OIDC=true

./terraformer import azure -r resource_group
./terraformer import azure -R my_resource_group -r virtual_network,resource_group
./terraformer import azure -r resource_group --filter=resource_group=/subscriptions/<Subscription id>/resourceGroups/<RGNAME>
```

## List of supported Azure resources

The top-level names are `-r` selectors. The indented entries are Terraform types for [AzureRM 5.16.0](https://registry.terraform.io/providers/hashicorp/azurerm/5.16.0/docs). Use a type (with or without `azurerm_`) for typed filters, not a selector that groups multiple types.

*   `aks`
    * `azurerm_kubernetes_cluster_node_pool`
*   `analysis`
    * `azurerm_analysis_services_server`
*   `app_service`
    * `azurerm_linux_web_app`
    * `azurerm_windows_web_app`
*   `application_gateway`
    * `azurerm_application_gateway`
*   `container`
    * `azurerm_container_group`
    * `azurerm_container_registry`
    * `azurerm_container_registry_webhook`
*   `cosmosdb`
    * `azurerm_cosmosdb_account`
    * `azurerm_cosmosdb_sql_container`
    * `azurerm_cosmosdb_sql_database`
    * `azurerm_cosmosdb_table`
*   `data_factory`
    * `azurerm_data_factory`
    * `azurerm_data_factory_custom_dataset`
    * `azurerm_data_factory_data_flow`
    * `azurerm_data_factory_dataset_azure_blob`
    * `azurerm_data_factory_dataset_binary`
    * `azurerm_data_factory_dataset_cosmosdb_sqlapi`
    * `azurerm_data_factory_dataset_delimited_text`
    * `azurerm_data_factory_dataset_http`
    * `azurerm_data_factory_dataset_json`
    * `azurerm_data_factory_dataset_mysql`
    * `azurerm_data_factory_dataset_parquet`
    * `azurerm_data_factory_dataset_postgresql`
    * `azurerm_data_factory_dataset_snowflake`
    * `azurerm_data_factory_dataset_sql_server_table`
    * `azurerm_data_factory_integration_runtime_azure`
    * `azurerm_data_factory_integration_runtime_azure_ssis`
    * `azurerm_data_factory_integration_runtime_self_hosted`
    * `azurerm_data_factory_linked_custom_service`
    * `azurerm_data_factory_linked_service_azure_blob_storage`
    * `azurerm_data_factory_linked_service_azure_databricks`
    * `azurerm_data_factory_linked_service_azure_file_storage`
    * `azurerm_data_factory_linked_service_azure_function`
    * `azurerm_data_factory_linked_service_azure_search`
    * `azurerm_data_factory_linked_service_azure_sql_database`
    * `azurerm_data_factory_linked_service_azure_table_storage`
    * `azurerm_data_factory_linked_service_cosmosdb`
    * `azurerm_data_factory_linked_service_data_lake_storage_gen2`
    * `azurerm_data_factory_linked_service_key_vault`
    * `azurerm_data_factory_linked_service_kusto`
    * `azurerm_data_factory_linked_service_mysql`
    * `azurerm_data_factory_linked_service_odata`
    * `azurerm_data_factory_linked_service_postgresql`
    * `azurerm_data_factory_linked_service_sftp`
    * `azurerm_data_factory_linked_service_snowflake`
    * `azurerm_data_factory_linked_service_sql_server`
    * `azurerm_data_factory_linked_service_synapse`
    * `azurerm_data_factory_linked_service_web`
    * `azurerm_data_factory_pipeline`
    * `azurerm_data_factory_trigger_blob_event`
    * `azurerm_data_factory_trigger_schedule`
    * `azurerm_data_factory_trigger_tumbling_window`
    * Snowflake, SQL Server and Synapse linked services that sign in with a password outside Key Vault are skipped, or rejected if selected by exact ID. Data Factory does not return the password, and an update without it would remove it. The same applies if the whole connection string is a `SecureString`, and to Blob storage linked services that use a connection string.
*   `database`
    * `azurerm_mssql_database`
    * `azurerm_mssql_elasticpool`
    * `azurerm_mssql_failover_group`
    * `azurerm_mssql_firewall_rule`
    * `azurerm_mssql_server`
    * `azurerm_mssql_virtual_network_rule`
*   `databricks`
    * `azurerm_databricks_workspace`
*   `disk`
    * `azurerm_managed_disk`
*   `dns`
    * `azurerm_dns_a_record`
    * `azurerm_dns_aaaa_record`
    * `azurerm_dns_caa_record`
    * `azurerm_dns_cname_record`
    * `azurerm_dns_mx_record`
    * `azurerm_dns_ns_record`
    * `azurerm_dns_ptr_record`
    * `azurerm_dns_srv_record`
    * `azurerm_dns_txt_record`
    * `azurerm_dns_zone`
*   `eventhub`
    * `azurerm_eventhub`
    * `azurerm_eventhub_consumer_group`
    * `azurerm_eventhub_namespace`
    * `azurerm_eventhub_namespace_authorization_rule`
*   `keyvault`
    * `azurerm_key_vault`
*   `load_balancer`
    * `azurerm_lb`
    * `azurerm_lb_backend_address_pool`
    * `azurerm_lb_nat_rule`
    * `azurerm_lb_outbound_rule`
    * `azurerm_lb_probe`
    * `azurerm_lb_rule`
*   `log_analytics`
    * `azurerm_log_analytics_workspace`
*   `managed_identity`
    * `azurerm_federated_identity_credential`
    * `azurerm_user_assigned_identity`
*   `management_lock`
    * `azurerm_management_lock`
*   `network_interface`
    * `azurerm_network_interface`
*   `network_security_group`
    * `azurerm_network_security_group`
    * `azurerm_network_security_rule`
*   `network_watcher`
    * `azurerm_network_watcher`
    * `azurerm_network_watcher_flow_log`
    * This type covers flow logs of virtual networks and of network security groups. Azure [stops the second kind on September 30, 2027](https://learn.microsoft.com/en-us/azure/network-watcher/nsg-flow-logs-overview). Move them to virtual network flow logs, then import again.
        * Azure [deletes flow logs of network security groups](https://learn.microsoft.com/en-us/azure/network-watcher/nsg-flow-logs-overview) on September 30, 2027. Move them to virtual network flow logs, which use the same type.
    * `azurerm_virtual_machine_packet_capture`
    * `azurerm_virtual_machine_scale_set_packet_capture`
*   `postgresql_flexible`
    * `azurerm_postgresql_flexible_server_database`
    * `azurerm_postgresql_flexible_server_firewall_rule`
*   `private_dns`
    * `azurerm_private_dns_a_record`
    * `azurerm_private_dns_aaaa_record`
    * `azurerm_private_dns_cname_record`
    * `azurerm_private_dns_mx_record`
    * `azurerm_private_dns_ptr_record`
    * `azurerm_private_dns_srv_record`
    * `azurerm_private_dns_txt_record`
    * `azurerm_private_dns_zone`
    * `azurerm_private_dns_zone_virtual_network_link`
*   `private_endpoint`
    * `azurerm_private_endpoint`
    * `azurerm_private_link_service`
*   `public_ip`
    * `azurerm_public_ip`
    * `azurerm_public_ip_prefix`
*   `purview`
    * `azurerm_purview_account`
*   `redis`
    * `azurerm_redis_cache`
        * [Azure Cache for Redis ends](https://learn.microsoft.com/en-us/azure/azure-cache-for-redis/retirement-faq) on September 30, 2028. Import works until then. Terraformer does not import its replacement, Azure Managed Redis (`azurerm_managed_redis`).
*   `resource_group`
    * `azurerm_resource_group`
*   `role_assignment`
    * `azurerm_role_assignment`
*   `route_table`
    * `azurerm_route`
    * `azurerm_route_filter`
    * `azurerm_route_table`
*   `scaleset`
    * `azurerm_virtual_machine_scale_set`
*   `security_center_contact`
    * `azurerm_security_center_contact`
*   `security_center_subscription_pricing`
    * `azurerm_security_center_subscription_pricing`
*   `ssh_public_key`
    * `azurerm_ssh_public_key`
*   `storage_account`
    * `azurerm_storage_account`
*   `storage_blob`
    * `azurerm_storage_blob`
*   `storage_container`
    * `azurerm_storage_container`
*   `subnet`
    * `azurerm_subnet`
    * `azurerm_subnet_nat_gateway_association`
    * `azurerm_subnet_network_security_group_association`
    * `azurerm_subnet_route_table_association`
    * `azurerm_subnet_service_endpoint_storage_policy`
*   `synapse`
    * `azurerm_synapse_firewall_rule`
    * `azurerm_synapse_managed_private_endpoint`
    * `azurerm_synapse_private_link_hub`
    * `azurerm_synapse_spark_pool`
    * `azurerm_synapse_sql_pool`
    * `azurerm_synapse_workspace`
*   `virtual_machine`
    * `azurerm_linux_virtual_machine`
    * `azurerm_windows_virtual_machine`
*   `virtual_network`
    * `azurerm_virtual_network`

## Notes

### Migrating older AzureRM imports

Keep old plans and regenerate in a new output directory using current types. The following resources retain their full ARM IDs, but their Terraform types and schemas have changed. Reconcile existing state separately rather than just renaming resources.

- `app_service` discovers Web Apps using the operating system of their App Service plan. Grant read access to that plan, including when it is in another resource group. Function Apps, workflow apps and unrecognized site kinds are not imported. Restore application settings, legacy auth settings, backups, connections, logging, storage mounts and private registry credentials from a trusted source **before applying**: Terraformer omits these potentially secret-bearing settings and publishing credentials.
- `network_watcher` distinguishes VM and scale set packet captures by target. It omits continuous captures, unsupported or ambiguous targets, incomplete capture limits and unsuccessful provisioning states. Captures require a `.cap` file path or storage account ID that AzureRM can read.
- `data_factory` already distinguishes managed Azure and Azure-SSIS runtimes. There is no separate managed runtime type to select.

### Azure Germany

`ARM_ENVIRONMENT=german` is no longer accepted. Microsoft [closed this cloud on October 29, 2021](https://learn.microsoft.com/en-us/previous-versions/azure/germany/germany-welcome), and AzureRM has no such environment. The regions Germany West Central and Germany North belong to the public cloud, which is the default.

### Synapse managed private endpoints

Only the workspace itself lists `azurerm_synapse_managed_private_endpoint`, at `https://WORKSPACE.dev.azuresynapse.net`. Allow Terraformer through the workspace firewall and grant a Synapse role that can read managed private endpoints. Without access the import stops. To leave them out, filter another type, for example `--filter="Type=synapse_workspace;Name=id;Value=ID"`. Endpoints that Azure creates with the workspace are not imported.

### Access keys and passwords

AzureRM reads account keys, connection strings and the container registry admin password together with a resource. Terraformer removes these computed values from its state. Terraform fetches them again on its next refresh, so protect your own state as usual. This covers Container Registry, Cosmos DB, Event Hubs, Log Analytics, Purview, Redis, Storage and self-hosted integration runtimes.

Container registry webhooks with custom headers, or with credentials or a query string in their callback URL, are skipped because AzureRM would store those values in plain text.

### Resources that Azure manages

Without `-R`, Terraformer skips resource groups that another Azure resource manages, such as the `MC_` group of an AKS cluster, and everything in them. A group counts as managed when its `managedBy` value is an Azure resource ID. Groups where you set `managed_by` to other text, such as a team name, are imported. This needs permission to list resource groups, and the import fails if an object's group is missing from that list. Use `-R`, or an exact ID filter for anything but a role assignment, to import from such a group. These objects are skipped as well:

- network interfaces that belong to a private endpoint or private link service
- load balancer NAT rules that a scale set's NAT pool creates
- DNS records that a virtual network link registers automatically, and the name server records at the top of a public zone
- the `$Default` consumer group of each event hub
- `DefaultWorkspace-<subscription>-<region>` Log Analytics workspaces, unless you select the exact ID
- role assignments inherited from a management group or, with `-R`, from the subscription; selecting one of these by ID is an error

### Resource names

Two objects of one type can share a name, such as `www` in two DNS zones or one probe name on two load balancers. Terraformer then adds a hash of the resource ID to both labels. Earlier releases stopped with a conflicting address. Labels that are unique within the import are unchanged, so keep the same `-R` and filters when you regenerate output that you already use.

### AKS and managed identities

`-r aks` lists successfully provisioned AKS clusters and imports only successfully provisioned **User** pools backed by virtual machine scale sets. System pools may be the cluster's inline default pool. Clusters and pools whose last operation failed or was canceled are skipped. The cluster itself is not imported and Terraformer does not request Kubernetes credentials. Use `-R` to limit discovery to one resource group.

For AKS pools and PostgreSQL Flexible Server children, an exact typed ARM ID reads the parent and child directly. If another selected type needs broader discovery, Terraformer still lists the parents for that type.

For both selectors, each object that cannot be imported is logged with the reason, and selecting it by exact ID fails the import. The import also fails while a cluster, pool or server is being created, updated, started, stopped or deleted. Retry it later: output without that object would make Terraform plan to destroy it.

`-r managed_identity` requires an exact typed ARM ID for each identity or federation to import, even with `-r '*'`. This prevents taking ownership of identities created by Azure services. Set `ARM_TENANT_ID` to the identity's tenant GUID. The subscription and optional resource group must match. A child-only filter verifies its parent without importing it. Federation requires an HTTPS issuer without credentials or query parameters, one audience and a subject; claims-expression variants are not imported.

```sh
identity="/subscriptions/$ARM_SUBSCRIPTION_ID/resourceGroups/apps/providers/Microsoft.ManagedIdentity/userAssignedIdentities/orders"
terraformer import azure -R apps -r managed_identity \
  --filter="user_assigned_identity=$identity" \
  --filter="federated_identity_credential=$identity/federatedIdentityCredentials/orders-worker"
```

### Database discovery

`-r database` discovers Azure SQL servers and their children. After the [AzureRM 4.0 removals](https://github.com/hashicorp/terraform-provider-azurerm/blob/v5.16.0/website/docs/guides/4.0-upgrade-guide.html.markdown), use `mssql_elasticpool`, `mssql_failover_group` and `mssql_virtual_network_rule` filters rather than the old `sql_` names. Only primary failover groups are imported. The system `master` database is excluded. The server owns its Microsoft Entra administrator inline; there is no separate administrator resource. Supply SQL authentication passwords securely before applying if required; Azure does not return them.

Microsoft retired [Azure Database for MySQL Single Server](https://learn.microsoft.com/en-us/lifecycle/products/azure-database-for-mysql-single-server) in September 2024, [PostgreSQL Single Server](https://learn.microsoft.com/en-us/azure/backup/backup-azure-database-postgresql-overview#changes-to-vaulted-backups-for-postgresql-single-servers) in March 2025, and [Azure Database for MariaDB](https://learn.microsoft.com/en-us/lifecycle/products/azure-database-for-mariadb) in September 2025. Terraformer no longer discovers those servers or their databases, configurations, firewall rules, and virtual network rules. MySQL and PostgreSQL Flexible Server are separate services that this selector does not discover. Data Factory connections and datasets are unaffected.

Terraformer cannot replay or overwrite a saved plan containing retired resources or filters for those types. Keep the old plan as a backup, omit retired filters, and regenerate in a **new directory** with your original resource selections. For example, if `./fresh-output` is unused:

```sh
terraformer plan azure -r database --path-output ./fresh-output
```

If your custom `--path-pattern` omits `{output}`, change the pattern to point to a new directory instead. You can keep `database` for Azure SQL. Regenerating a plan does not migrate databases or convert old resource IDs to Flexible Server IDs.

`-r postgresql_flexible` imports user databases on ready PostgreSQL Flexible Servers and IPv4 firewall rules where public network access is enabled. System databases (`postgres`, `azure_sys`, `azure_maintenance`, `template0`, `template1`), names unsupported by AzureRM and databases without charset or collation are skipped, as are stopped, disabled and inaccessible servers. The server and administrator credentials are not imported. A typed database or firewall rule filter selects only that child type.

### Virtual networks and subnets

Use `-r virtual_network,subnet,network_security_group,route_table` to import a network, its subnets and associations, security rules and routes. Terraformer generates standalone subnets, security rules and routes rather than managing them a second time inside their parents. Subnet associations use the full subnet ID.

### Storage containers and blobs

Use `-r storage_container` for ARM containers. AzureRM 5.16.0 uses the full ARM ID ending in `/storageAccounts/<account>/blobServices/default/containers/<container>`, not a container URL. Terraformer skips FileStorage accounts and service-managed `$` containers. To import a customer-created `$root` container or one of its blobs, select its exact ARM ID or blob URL respectively. Escape `$` when using double quotes in the shell.

`-r '*'` excludes blob inventory. To list current blob metadata, grant **Storage Blob Data Reader** in addition to ARM read access, set `ARM_STORAGE_USE_AZUREAD=true` for AzureRM refresh, and explicitly select `storage_blob` (alone or alongside `*`). Terraformer uses Microsoft Entra ID, not account keys. Limit the scan with `-R` or an exact ID; keep the inner single quotes around the HTTPS URL:

```sh
export ARM_STORAGE_USE_AZUREAD=true
terraformer import azure -R my_resource_group -r storage_blob \
  --filter="storage_blob='https://myaccount.blob.core.windows.net/assets/images/logo.png'"
```

Blob IDs use the account's primary blob endpoint and a URL-escaped path. AzureRM 5.16.0 [checks the storage domain suffix](https://github.com/hashicorp/terraform-provider-azurerm/blob/v5.16.0/internal/services/storage/client/client.go#L44). Set `ARM_ENVIRONMENT` to `public` (default), `china` or `usgovernment` and leave `ARM_METADATA_HOSTNAME` unset. Blob discovery requires standard endpoints and rejects custom metadata hosts. DNS-zone endpoints such as `<account>.z13.blob.storage.azure.net` cannot refresh with the public cloud's `core.windows.net` suffix. Discovery reports an error rather than publishing incomplete results.

Snapshots, old versions and deleted blobs are not separate resources. Terraformer does not download contents or retain copy-source URLs, which may contain access tokens. Review any required source configuration before applying changes.

Regenerate old storage plans in a new output directory. Container labels now include the account; blob labels include a hash of the complete URL. Reconcile existing Terraform addresses and IDs before using the new output; this does not migrate existing state.
