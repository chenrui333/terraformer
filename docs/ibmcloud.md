### Use with IBM Cloud

Install the [IBM-Cloud/ibm provider](https://registry.terraform.io/providers/IBM-Cloud/ibm/2.11.0/docs)
and supply the IBM Cloud API key through `IC_API_KEY`. Do not put the key in
your Terraform configuration or command history.

```sh
terraformer import ibm list
terraformer import ibm --resources=ibm_cos,ibm_iam
terraformer import ibm --resources=ibm_is_vpc --resource_group=default
terraformer import ibm --resources=ibm_cloudant,ibm_database_elasticsearch --region=us-south
terraformer import ibm --resources=ibm_satellite_data_plane --vpc=vpc01
```

`--region` defaults to `us-south`. `--resource_group` scopes VPC discovery;
it is not a global account filter. Satellite data-plane discovery requires a
VPC name. Avoid importing its resources again through individual VPC selectors.
Set `IBM_CD_TOOLCHAIN_TARGET` to a toolchain GUID to narrow toolchain discovery.

`--region` selects the region of the VPC services (`ibm_is_*`, `ibm_vpe_gateway`
and `ibm_satellite_data_plane`), clusters, databases, Cloudant, Code Engine,
Continuous Delivery, toolchains, Key Protect, monitoring and Watson. It does not
limit `ibm_iam`, `ibm_cis`, `ibm_private_dns`, `ibm_direct_link`,
`ibm_transit_gateway`, `ibm_cos`, `ibm_secrets_manager` and
`ibm_satellite_control_plane`, which list the account.

#### Service endpoints

Discovery reads the [endpoint variables of the IBM provider](https://github.com/IBM-Cloud/terraform-provider-ibm/blob/v2.11.0/website/docs/guides/custom-service-endpoints.html.md),
such as `IBMCLOUD_IS_NG_API_ENDPOINT` for VPC and `IBMCLOUD_IAM_API_ENDPOINT` for
IAM. The provider plugin then refreshes the resources from the same endpoint. Write
the URLs without a slash at the end. For IAM, the Resource Controller and others,
the path is added as it is, and the URL would have a double slash.

If Terraformer does not know the region of a toolchain, set
`IBMCLOUD_TOOLCHAIN_ENDPOINT` and `IBMCLOUD_TEKTON_PIPELINE_ENDPOINT`. This helps
only if the provider plugin knows the region. Otherwise its refresh fails, also
with these variables.

The provider does not read `IBMCLOUD_IS_API_ENDPOINT`, `IBMCLOUD_IAMPAP_API_ENDPOINT`,
`CD_TOOLCHAIN_URL` and `CD_TEKTON_PIPELINE_URL`. Earlier versions of Terraformer
used them for discovery only. Now the import stops and names the right variable.
Private endpoints (`IC_VISIBILITY`) and an endpoints file do not apply to every
request of the discovery. Use the variables instead.

Cloudant and the `ibm_database_*` selectors include only instances in the
selected region whose Resource Controller state is `active`. Disabled
(`inactive`), provisioning and pending-reclamation instances are excluded and counted as skipped.

#### Changes for existing imports

**If you imported with v0.19.0**, a successful run could still omit resources
after the first page or skip children of later parents. A malformed continuation
could look like the end of the list, and a repeated cursor could stall discovery.
This affected paginated inventories including VPC resources, IAM, CIS, Private
DNS, Direct Link, Transit Gateway, Satellite data-plane resources and toolchains.

Regenerate the import into a **fresh directory** with the same account, region,
resource group and filters. Compare resource IDs and addresses with the previous
output, then review `terraform plan` before replacing configuration or applying
anything. Check newly discovered endpoint gateway IPs for overlap with inline
`ips` blocks. Reconcile any address changes with existing state first.

Unique, stable resource labels are retained. Where names collide after
normalization, labels now include identity information; previously random
suffixes can also change. Terraform import IDs are not renamed to resolve a
label collision. Discovery now fails on invalid continuations, overlapping
pages or incomplete reported totals. Discard output from a failed run and
retry after correcting the API or access error.

- Use `ibm_is_vpc_routing_table` instead of `ibm_is_vpc_route`. A legacy
  `vpc/route` ID lacks the table required by `vpc/table/route`. Discovery
  includes stable user routes on default tables, not the default tables
  themselves, learned routes or service-created routes.
- The IBM 2.11 provider no longer has Certificate Manager import/order resources.
  `ibm_certificate_manager` and its `--cis` option are removed. `ibm_cis` is
  separate; `ibm_secrets_manager` discovers instances, not certificates.
- IBM retired [Cloud Functions](https://cloud.ibm.com/docs/cloud-object-storage?topic=cloud-object-storage-updates)
  and [Log Analysis and Activity Tracker hosted event search](https://cloud.ibm.com/docs/atracker?topic=atracker-atracker-release-notes).
  `ibm_function`, `ibm_cloud_logdna` and `ibm_cloud_atracker` are removed.
  Code Engine and Activity Tracker Event Routing are not aliases.
- VPN connections require a pre-shared key. `ibm_is_vpn_gateway` now discovers
  gateways only. Treat old plans, state and output as sensitive and rotate any
  exposed keys. Instance actions and transit gateway route reports are operations
  or snapshots, not durable configuration. Instance discovery includes attached
  data volumes only; the boot volume stays with the instance.
- COS bucket IDs include the public endpoint suffix. Discovery skips unsupported
  location formats and sets `force_delete` to false. Satellite clusters use IDs
  instead of names. Database and Cloudant addresses include the instance GUID;
  database discovery resolves the plan before refresh to distinguish Gen 2.
- `ibm_kp` imports the Key Protect instances of the region in `--region` only.
  Run the import once for each region. Before, one instance in another region
  made the import fail.
- `ibm_is_instance_group` reads the region in `--region`. Before, it always read
  `us-south`. If you used another region, import the instance groups again into a
  new directory.
- `ibm_is_image` leaves out IBM's public images, which an account cannot change.
  If older output has them, import into a new directory.
- COS discovery uses [COS SDK v2](https://github.com/IBM/ibm-cos-sdk-go-v2)
  with `IC_API_KEY`. It lists buckets across locations for each service instance
  through the public `us-south` endpoint. `--region` does not limit that list.
- Satellite control-plane discovery lists locations and clusters account-wide
  and infrastructure hosts per location. `IBMCLOUD_SATELLITE_API_ENDPOINT`
  overrides the default base URL `https://containers.cloud.ibm.com/global`.
  The [Container Services SDK](https://github.com/IBM-Cloud/container-services-go-sdk)
  was archived, not the Satellite service.

#### CIS rules and console changes

The IBM provider keeps the rules of your last import or apply in state. It does
not compare them with CIS. **"No changes" in a plan does not mean that nobody
changed the rules.** Every import that contains rules logs a warning about this.

| | `ibm_cis_ruleset_entrypoint_version` | `ibm_cis_ruleset` | `ibm_cis_ruleset_rule` |
| --- | --- | --- | --- |
| What a refresh reads | The rules, but only into the computed `rulesets_response` | Only that the ruleset exists | Nothing, not even that somebody deleted the rule |
| `terraform plan` after a console change | No changes | No changes | No changes |
| `terraform plan -refresh-only` after a console change | Shows it in `rulesets_response` | No changes | No changes |
| What an edit sends | The description and every rule in your configuration | The description and every rule in your configuration | The settings of this one rule in your configuration |
| What an edit undoes | Every console change to the entry point. Rules that someone added are deleted | Every console change to the ruleset. Rules that someone added are deleted | Console changes to these settings. Other rules stay |

This is true for any edit, also if you change only a description. The plan lists
your edit, but not what it undoes. An apply without an edit sends nothing. If you
lose the state of an entry point, the next apply also replaces all its rules,
because the provider creates and updates it with the same request.

The version in the name `ibm_cis_ruleset_entrypoint_version` is not a setting.
The resource always uses the current version of the entry point, and a plan does
not show that somebody made a new one.

To edit rules safely:

1. Ask everybody to stop changing the rules in the console.
2. Import again into an **empty** directory, directly before the edit.
3. Compare the rules with your configuration, and copy what is missing. With
   your old state, the plan then shows the copied rules as changes. That is
   expected.
4. Make your edit, review the plan and apply it without delay.

`terraform plan -refresh-only` is a quick check for entry points only. Do not
use it as proof for the other two types.

This describes the provider version that Terraformer is tested with, 2.11.0: the
[entry point](https://github.com/IBM-Cloud/terraform-provider-ibm/blob/v2.11.0/ibm/service/cis/resource_ibm_cis_ruleset_entrypoint_version.go#L14-L165),
the [ruleset](https://github.com/IBM-Cloud/terraform-provider-ibm/blob/v2.11.0/ibm/service/cis/resource_ibm_cis_ruleset.go#L312-L434)
and the [rule](https://github.com/IBM-Cloud/terraform-provider-ibm/blob/v2.11.0/ibm/service/cis/resource_ibm_cis_ruleset_rule.go#L543-L684).
IBM calls the requests for the first two
[replace operations](https://cloud.ibm.com/docs/cis?topic=cis-at_iam_CIS).
The [test](../tests/providers/ibm_cis_case.py) runs that provider with Terraform
and OpenTofu against a synthetic CIS service, not against a live account.

#### Supported IBM Cloud resources

Top-level entries are `--resources` selectors. Nested entries are Terraform
resource types, not additional selectors.

*   `ibm_cis`
    * `ibm_cis`
    * `ibm_cis_cache_settings`
    * `ibm_cis_certificate_order`
    * `ibm_cis_custom_page`
    * `ibm_cis_dns_record`
    * `ibm_cis_domain`
    * `ibm_cis_domain_settings`
    * `ibm_cis_edge_functions_action`
    * `ibm_cis_edge_functions_trigger`
    * `ibm_cis_filter`
    * `ibm_cis_firewall`
    * `ibm_cis_global_load_balancer`
    * `ibm_cis_healthcheck`
    * `ibm_cis_origin_pool`
    * `ibm_cis_page_rule`
    * `ibm_cis_range_app`
    * `ibm_cis_rate_limit`
    * `ibm_cis_routing`
        * CIS answers the same way when the plan lacks range applications, rate limits or smart routing and when the API key lacks permission. Terraformer logs and skips those three types. Select one with a filter to make a refusal stop the import.
    * `ibm_cis_ruleset`
    * `ibm_cis_ruleset_entrypoint_version`
    * `ibm_cis_ruleset_rule`
        * Each rule has one owner. Entry points, for example the custom rules or the managed rules of a domain, use `ibm_cis_ruleset_entrypoint_version`. Other rulesets of yours use `ibm_cis_ruleset`. If a ruleset has rules that neither type can hold, such as rate limits, Terraformer writes one `ibm_cis_ruleset_rule` for each rule instead.
        * A plan does not show rules that someone changes in the console, and your next edit can undo those changes. Read [CIS rules and console changes](#cis-rules-and-console-changes) before you edit rules.
        * If you destroy `ibm_cis_ruleset` or `ibm_cis_ruleset_rule`, the rules are deleted. If you destroy an entry point, they stay.
        * The provider would lose some settings in an update, for example a skip rule without logs, a sensitivity level, or an override without `enabled`. Terraformer skips such rules and counts them as `unsupported`. Rulesets that IBM manages are skipped.
        * The provider [cannot create an `ibm_cis_ruleset`](https://github.com/IBM-Cloud/terraform-provider-ibm/blob/v2.11.0/ibm/service/cis/resource_ibm_cis_ruleset.go#L253-L258). After a destroy, or if you lose the state, the configuration cannot rebuild the ruleset. Create it in CIS, then import it again.
        * CIS upgraded the old rate limits to rules. If a domain has rate limit rules that Terraformer can import, it imports these and skips every `ibm_cis_rate_limit` of the domain as `duplicate`. To keep the old form, select an `ibm_cis_rate_limit` by ID. Terraformer then leaves the rate limit rules of the domain out of the ruleset types.
    * `ibm_cis_tls_settings`
    * `ibm_cis_waf_group`
    * `ibm_cis_waf_package`
        * IBM replaced [filters and firewall rules](https://github.com/ibm-cloud-docs/cis/blob/master/migration-custom-rules.md) with custom rules, and does not support the Filters API after July 30, 2025. The provider deprecates both WAF types. If CIS refuses to list filters, WAF packages or rulesets, Terraformer skips only that type and reports the reason. Select the type with a filter to make a refusal stop the import.
        * CIS returns a filter for each custom rule. Terraformer imports the custom rule and skips a filter with the same expression. To keep a filter, select it by ID. Terraformer then leaves its rule out of the ruleset types.
*   `ibm_cloud_sysdig_monitor`
    * `ibm_resource_instance`
*   `ibm_cloud_watson_machine_learning`
    * `ibm_resource_instance`
*   `ibm_cloud_watson_studio`
    * `ibm_resource_instance`
*   `ibm_cloudant`
    * `ibm_cloudant`
*   `ibm_code_engine`
    * `ibm_resource_instance`
*   `ibm_container_cluster`
    * `ibm_container_cluster`
    * `ibm_container_nlb_dns`
    * `ibm_container_worker_pool`
    * `ibm_container_worker_pool_zone_attachment`
*   `ibm_container_vpc_cluster`
    * `ibm_container_vpc_cluster`
    * `ibm_container_vpc_worker_pool`
*   `ibm_continuous_delivery`
    * `ibm_resource_instance`
*   `ibm_cd_toolchain`
    * `ibm_cd_toolchain`
    * `ibm_cd_tekton_pipeline`
    * `ibm_cd_tekton_pipeline_definition`
    * `ibm_cd_tekton_pipeline_property`
        * Secure properties are skipped, or rejected if selected by exact ID, unless they use a secret reference. IBM Cloud returns a hash, and any update would store it. The same applies to trigger properties.
    * `ibm_cd_tekton_pipeline_trigger`
        * Generic webhooks with a secret are skipped in the same way, together with their properties. Properties are also skipped if a filter leaves out their trigger.
    * `ibm_cd_tekton_pipeline_trigger_property`
    * `ibm_cd_toolchain_tool_appconfig`
    * `ibm_cd_toolchain_tool_artifactory`
    * `ibm_cd_toolchain_tool_bitbucketgit`
    * `ibm_cd_toolchain_tool_custom`
    * `ibm_cd_toolchain_tool_devopsinsights`
    * `ibm_cd_toolchain_tool_eventnotifications`
    * `ibm_cd_toolchain_tool_githubconsolidated`
    * `ibm_cd_toolchain_tool_gitlab`
    * `ibm_cd_toolchain_tool_hashicorpvault`
    * `ibm_cd_toolchain_tool_hostedgit`
    * `ibm_cd_toolchain_tool_jenkins`
    * `ibm_cd_toolchain_tool_jira`
    * `ibm_cd_toolchain_tool_keyprotect`
    * `ibm_cd_toolchain_tool_nexus`
    * `ibm_cd_toolchain_tool_pagerduty`
    * `ibm_cd_toolchain_tool_pipeline`
    * `ibm_cd_toolchain_tool_privateworker`
    * `ibm_cd_toolchain_tool_saucelabs`
    * `ibm_cd_toolchain_tool_secretsmanager`
    * `ibm_cd_toolchain_tool_securitycompliance`
    * `ibm_cd_toolchain_tool_slack`
    * `ibm_cd_toolchain_tool_sonarqube`
        * Tools with a credential are skipped, because IBM Cloud returns only its hash and Terraform would store the hash when it recreates the tool. Select a tool by exact ID to import it, then replace the hash in the configuration with the credential. Tools that use a [secret reference](https://cloud.ibm.com/docs/ContinuousDelivery?topic=ContinuousDelivery-cd_data_security#cd_secure_credentials) are imported. The Jenkins webhook URL is left out.
*   `ibm_cos`
    * `ibm_cos_bucket`
    * `ibm_resource_instance`
*   `ibm_database_elasticsearch`
    * `ibm_database`
*   `ibm_database_etcd`
    * `ibm_database`
*   `ibm_database_mongo`
    * `ibm_database`
*   `ibm_database_postgresql`
    * `ibm_database`
*   `ibm_database_rabbitmq`
    * `ibm_database`
*   `ibm_database_redis`
    * `ibm_database`
*   `ibm_direct_link`
    * `ibm_dl_gateway`
    * `ibm_dl_provider_gateway`
    * `ibm_dl_virtual_connection`
*   `ibm_iam`
    * `ibm_iam_access_group`
    * `ibm_iam_access_group_dynamic_rule`
    * `ibm_iam_access_group_members`
    * `ibm_iam_access_group_policy`
    * `ibm_iam_authorization_policy`
    * `ibm_iam_custom_role`
    * `ibm_iam_service_id`
    * `ibm_iam_service_policy`
    * `ibm_iam_user_policy`
*   `ibm_is_floating_ip`
    * `ibm_is_floating_ip`
*   `ibm_is_flow_log`
    * `ibm_is_flow_log`
*   `ibm_is_ike_policy`
    * `ibm_is_ike_policy`
*   `ibm_is_image`
    * `ibm_is_image`
*   `ibm_is_instance`
    * `ibm_is_instance`
    * `ibm_is_instance_volume_attachment`
*   `ibm_is_instance_group`
    * `ibm_is_instance_group`
    * `ibm_is_instance_group_manager`
    * `ibm_is_instance_group_manager_policy`
*   `ibm_is_instance_template`
    * `ibm_is_instance_template`
*   `ibm_is_ipsec_policy`
    * `ibm_is_ipsec_policy`
*   `ibm_is_lb`
    * `ibm_is_lb`
    * `ibm_is_lb_listener`
    * `ibm_is_lb_listener_policy`
    * `ibm_is_lb_listener_policy_rule`
    * `ibm_is_lb_pool`
    * `ibm_is_lb_pool_member`
*   `ibm_is_network_acl`
    * `ibm_is_network_acl`
*   `ibm_is_public_gateway`
    * `ibm_is_public_gateway`
*   `ibm_is_security_group`
    * `ibm_is_security_group`
    * `ibm_is_security_group_rule`
*   `ibm_is_ssh_key`
    * `ibm_is_ssh_key`
*   `ibm_is_subnet`
    * `ibm_is_subnet`
*   `ibm_is_volume`
    * `ibm_is_volume`
*   `ibm_is_vpc`
    * `ibm_is_vpc`
*   `ibm_is_vpc_address_prefix`
    * `ibm_is_vpc_address_prefix`
*   `ibm_is_vpc_routing_table`
    * `ibm_is_vpc_routing_table`
    * `ibm_is_vpc_routing_table_route`
*   `ibm_is_vpn_gateway`
    * `ibm_is_vpn_gateway`
*   `ibm_kp`
    * `ibm_kms_key`
    * `ibm_kms_key_alias`
    * `ibm_kms_key_policies`
    * `ibm_resource_instance`
*   `ibm_private_dns`
    * `ibm_dns_glb`
    * `ibm_dns_glb_monitor`
    * `ibm_dns_glb_pool`
    * `ibm_dns_permitted_network`
    * `ibm_dns_resource_record`
    * `ibm_dns_zone`
    * `ibm_resource_instance`
*   `ibm_satellite_control_plane`
    * `ibm_satellite_cluster`
    * `ibm_satellite_host`
    * `ibm_satellite_location`
*   `ibm_satellite_data_plane`
    * `ibm_is_floating_ip`
    * `ibm_is_instance`
    * `ibm_is_security_group`
    * `ibm_is_security_group_rule`
    * `ibm_is_ssh_key`
    * `ibm_is_subnet`
    * `ibm_is_vpc`
*   `ibm_secrets_manager`
    * `ibm_resource_instance`
*   `ibm_transit_gateway`
    * `ibm_tg_connection`
    * `ibm_tg_gateway`
*   `ibm_vpe_gateway`
    * `ibm_is_virtual_endpoint_gateway`
    * `ibm_is_virtual_endpoint_gateway_ip`
