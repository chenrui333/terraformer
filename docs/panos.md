### Use with PAN-OS

By default Terraformer requires the **PaloAltoNetworks/panos v1 plugin** (`>= 1.8.3, < 2.0.0`).
For opt-in v2 addresses and static address groups, see [PAN-OS v2](#pan-os-v2).
In a clean working directory, save the following as `versions.tf`, run
`terraform init`, then run Terraformer from the same directory. Keep this
directory separate from any existing v2 configuration and state.

```hcl
terraform {
  required_providers {
    panos = {
      source  = "PaloAltoNetworks/panos"
      version = ">= 1.8.3, < 2.0.0"
    }
  }
}
```

The v2 provider cannot refresh v1 resources. For example, v1
`panos_address_object` uses `vsys:name` on a firewall or `device_group:name`
on Panorama. V2 uses `panos_address` with a location and a base64-encoded JSON
import ID. There is no automatic state upgrade. To move to v2, back up your
state and follow the [upstream migration guide](https://github.com/PaloAltoNetworks/terraform-provider-panos/blob/v2.0.15/docs/guides/migration-guide.md).

Example (omit `--vsys` to discover all virtual systems):

```
 export PANOS_HOSTNAME=192.168.1.1
 export PANOS_USERNAME=[PANOS_USERNAME]
 export PANOS_PASSWORD=[PANOS_PASSWORD]

 terraformer import panos --vsys=vsys1 --resources=firewall_device_config,firewall_networking,firewall_objects,firewall_policy
```
The list of usable environment variables is the same as the [pango go-client](https://github.com/PaloAltoNetworks/pango):
*  `PANOS_HOSTNAME`
*  `PANOS_USERNAME`
*  `PANOS_PASSWORD`
*  `PANOS_API_KEY`
*  `PANOS_PROTOCOL`
*  `PANOS_PORT`
*  `PANOS_TIMEOUT`
*  `PANOS_TARGET`
*  `PANOS_HEADERS`
*  `PANOS_VERIFY_CERTIFICATE`
*  `PANOS_LOGGING`

Unsupported PAN-OS resources are tracked in [providers/panos/unsupported_resources.json](../providers/panos/unsupported_resources.json). BGP auth profile resources are not imported because PAN-OS returns `"(incorrect)"` instead of the real auth secret.

Use `--resources='*'` to select all groups for the connected device: `firewall_*`
for a firewall or `panorama_*` for Panorama. You can omit unwanted groups with
`--excludes`.

The following are Terraformer resource groups and the v1 resource types they
discover. Terraformer seeds state for provider reads; not every listed type
supports a standalone `terraform import` command.

*   `firewall_device_config`
    * `panos_email_server_profile`
    * `panos_general_settings`
    * `panos_http_server_profile`
    * `panos_snmptrap_server_profile`
    * `panos_syslog_server_profile`
    * `panos_telemetry`
*   `firewall_networking`
    * `panos_aggregate_interface`
    * `panos_bfd_profile`
    * `panos_bgp`
    * `panos_bgp_aggregate`
    * `panos_bgp_aggregate_advertise_filter`
    * `panos_bgp_aggregate_suppress_filter`
    * `panos_bgp_conditional_adv`
    * `panos_bgp_conditional_adv_advertise_filter`
    * `panos_bgp_conditional_adv_non_exist_filter`
    * `panos_bgp_dampening_profile`
    * `panos_bgp_export_rule_group`
    * `panos_bgp_import_rule_group`
    * `panos_bgp_peer`
    * `panos_bgp_peer_group`
    * `panos_bgp_redist_rule`
    * `panos_ethernet_interface`
    * `panos_gre_tunnel`
    * `panos_ike_crypto_profile`
    * `panos_ike_gateway`
    * `panos_ipsec_crypto_profile`
    * `panos_ipsec_tunnel`
    * `panos_ipsec_tunnel_proxy_id_ipv4`
    * `panos_layer2_subinterface`
    * `panos_layer3_subinterface`
    * `panos_loopback_interface`
    * `panos_management_profile`
    * `panos_monitor_profile`
    * `panos_redistribution_profile_ipv4`
    * `panos_static_route_ipv4`
    * `panos_tunnel_interface`
    * `panos_virtual_router`
    * `panos_vlan`
    * `panos_vlan_interface`
    * `panos_zone`
*   `firewall_objects`
    * `panos_address_group`
    * `panos_address_object`
    * `panos_administrative_tag`
    * `panos_anti_spyware_security_profile`
    * `panos_antivirus_security_profile`
    * `panos_application_group`
    * `panos_application_object`
    * `panos_custom_data_pattern_object`
    * `panos_data_filtering_security_profile`
    * `panos_dos_protection_profile`
    * `panos_dynamic_user_group`
    * `panos_edl`
    * `panos_file_blocking_security_profile`
    * `panos_log_forwarding_profile`
    * `panos_service_group`
    * `panos_service_object`
    * `panos_url_filtering_security_profile`
    * `panos_vulnerability_security_profile`
    * `panos_wildfire_analysis_security_profile`
*   `firewall_policy`
    * `panos_nat_rule_group`
    * `panos_pbf_rule_group`
    * `panos_security_rule_group`
*   `panorama_device_config`
    * `panos_device_group_parent`
    * `panos_panorama_device_group`
    * `panos_panorama_email_server_profile`
    * `panos_panorama_http_server_profile`
    * `panos_panorama_snmptrap_server_profile`
    * `panos_panorama_syslog_server_profile`
    * `panos_panorama_template`
    * `panos_panorama_template_stack`
    * `panos_panorama_template_variable`
*   `panorama_networking`
    * `panos_panorama_aggregate_interface`
    * `panos_panorama_bfd_profile`
    * `panos_panorama_bgp`
    * `panos_panorama_bgp_aggregate`
    * `panos_panorama_bgp_aggregate_advertise_filter`
    * `panos_panorama_bgp_aggregate_suppress_filter`
    * `panos_panorama_bgp_conditional_adv`
    * `panos_panorama_bgp_conditional_adv_advertise_filter`
    * `panos_panorama_bgp_conditional_adv_non_exist_filter`
    * `panos_panorama_bgp_dampening_profile`
    * `panos_panorama_bgp_export_rule_group`
    * `panos_panorama_bgp_import_rule_group`
    * `panos_panorama_bgp_peer`
    * `panos_panorama_bgp_peer_group`
    * `panos_panorama_bgp_redist_rule`
    * `panos_panorama_ethernet_interface`
    * `panos_panorama_gre_tunnel`
    * `panos_panorama_ike_crypto_profile`
    * `panos_panorama_ike_gateway`
    * `panos_panorama_ipsec_crypto_profile`
    * `panos_panorama_ipsec_tunnel`
    * `panos_panorama_ipsec_tunnel_proxy_id_ipv4`
    * `panos_panorama_layer2_subinterface`
    * `panos_panorama_layer3_subinterface`
    * `panos_panorama_loopback_interface`
    * `panos_panorama_management_profile`
    * `panos_panorama_monitor_profile`
    * `panos_panorama_redistribution_profile_ipv4`
    * `panos_panorama_static_route_ipv4`
    * `panos_panorama_tunnel_interface`
    * `panos_panorama_virtual_router`
    * `panos_panorama_vlan`
    * `panos_panorama_vlan_interface`
    * `panos_panorama_zone`
*   `panorama_objects`
    * `panos_address_object`
    * `panos_anti_spyware_security_profile`
    * `panos_antivirus_security_profile`
    * `panos_custom_data_pattern_object`
    * `panos_data_filtering_security_profile`
    * `panos_dos_protection_profile`
    * `panos_dynamic_user_group`
    * `panos_file_blocking_security_profile`
    * `panos_panorama_address_group`
    * `panos_panorama_administrative_tag`
    * `panos_panorama_application_group`
    * `panos_panorama_application_object`
    * `panos_panorama_edl`
    * `panos_panorama_log_forwarding_profile`
    * `panos_panorama_service_group`
    * `panos_panorama_service_object`
    * `panos_url_filtering_security_profile`
    * `panos_vulnerability_security_profile`
    * `panos_wildfire_analysis_security_profile`
*   `panorama_plugins`
    * `panos_panorama_gcp_account`
    * `panos_panorama_gke_cluster`
    * `panos_panorama_gke_cluster_group`
*   `panorama_policy`
    * `panos_panorama_nat_rule_group`
    * `panos_panorama_pbf_rule_group`
    * `panos_panorama_security_rule_group`

#### PAN-OS v2

Use `--panos-v2` with **PaloAltoNetworks/panos 2.0.15** only. In a new
working directory use the `versions.tf` above with `version = "= 2.0.15"`,
then run `terraform init`. Set `PANOS_HOSTNAME` and `PANOS_API_KEY` or
`PANOS_USERNAME` and `PANOS_PASSWORD` in the environment. Use a trusted TLS
certificate; v2 discovery checks certificates by default. Never put credentials
in the CLI arguments or generated files.

* `addresses`
    * `panos_address`
* `address_groups`
    * `panos_address_group` (non-empty static groups only)

Choose one explicit location per invocation. Use the first command for a
firewall, or either of the other commands on Panorama:

```sh
terraformer import panos --panos-v2 --resources=addresses,address_groups --vsys=vsys1
terraformer import panos --panos-v2 --resources=address_groups --device-group=branch
terraformer import panos --panos-v2 --resources=addresses --device-group=shared
```

The v2 wildcard selects both services. Typed filters select only the named
types: use `--filter='Type=address;Name=name;Value=Web-01'` or
`--filter='Type=address_group;Name=name;Value=Servers'`, or pass both.
Static members remain names in provider order, including references to other
groups. Terraformer does not automatically import members. Dynamic groups,
empty or mixed memberships, and groups with `disable_override` other than
`"no"` are skipped. The pinned provider cannot validate other override values.

The v2 [address](https://github.com/PaloAltoNetworks/terraform-provider-panos/blob/v2.0.15/internal/provider/address.go)
and [group](https://github.com/PaloAltoNetworks/terraform-provider-panos/blob/v2.0.15/internal/provider/address_group.go)
importers accept standard base64 of JSON containing `name` and one `location`: `vsys`
with `name` and `ngfw_device`, `device_group` with `name` and `panorama_device`
(device `localhost.localdomain`), or `shared = {}`. Terraform state uses
`location` and `name`, not an `id` attribute.

**Fresh import only.** V2 does not accept Terraformer plans or replay, and
never converts v1 IDs, configuration or state. Although both versions use
`panos_address_group`, v1 firewall groups use `vsys:name` and `static_addresses`,
not a v2 location and `static` list. Keep the default separate
`panos/v2/` output tree or use a fresh destination. Back up v1 state and
reconcile ownership before using the new configuration. For all other
families, continue using the v1 plugin and groups above.
