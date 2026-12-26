### Use with PAN-OS

By default Terraformer requires the **PaloAltoNetworks/panos v1 plugin** (`>= 1.8.3, < 2.0.0`).
For opt-in v2 objects, security profiles, network configuration and rule subsets, see [PAN-OS v2](#pan-os-v2).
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

V1 output and saved plans belong to one device: the hostname, protocol, port
and `PANOS_TARGET` as well as the vsys. Importing the same vsys from another
firewall into existing output is refused. **V1 output written by v0.15.1 or
earlier is not bound to a device. Back it up, import into a fresh directory,
and compare configuration and state before you replace it.** Regenerate saved
v1 plans too. Reaching the same device by a different hostname also needs a
separate directory.

Unsupported PAN-OS resources are tracked in [providers/panos/unsupported_resources.json](../providers/panos/unsupported_resources.json). BGP auth profile resources are not imported because PAN-OS returns `"(incorrect)"` instead of the real auth secret.

Use `--resources='*'` to select all groups for the connected device: `firewall_*`
for a firewall or `panorama_*` for Panorama. You can omit unwanted groups with
`--excludes`.

If the device refuses a read or does not answer, the import stops and names the
objects it could not read. Give the account read access to them, or omit the
group. Unused categories, and Google Cloud objects on a Panorama without the
GCP plugin, are not errors. An interface deleted during discovery is skipped
and logged.

A `--vsys` that the firewall does not list is an error. If the firewall refuses
to list its virtual systems, for example to an account limited to one of them,
Terraformer logs that it could not verify the name and continues. Check the
name in that case: a mistyped one imports only objects that belong to the whole
device, such as IKE gateways, and nothing from a vsys. `--vsys=shared` skips
zones and all policy rules, which exist only in a vsys.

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
    * NTP authentication keys are left out of the general settings, which does not change them. PAN-OS returns them encrypted, and a later Terraform refresh still reads them into state.
    * General settings with a proxy password are skipped, or rejected if selected by exact ID. The provider reads a placeholder and would store it with the next update.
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

Choose one location per invocation. Each location has its own services:

| Location | Services |
| --- | --- |
| `--vsys=NAME` on a firewall | Policy objects, `zones`, `security_policy_rules`, `nat_policy_rules` |
| `--device-group=NAME` or `shared` on Panorama | Policy objects, Panorama profiles |
| `--ngfw` on a firewall | Network configuration |
| `--template=NAME` or `--template-stack=NAME` on Panorama | Network configuration |

Policy objects:

* `addresses`
    * `panos_address`
* `address_groups`
    * `panos_address_group` (non-empty static groups only)
* `anti_spyware_profiles`
    * `panos_anti_spyware_security_profile`
* `antivirus_profiles`
    * `panos_antivirus_security_profile`
* `application_groups`
    * `panos_application_group` (non-empty groups only)
* `applications`
    * `panos_application`
* `custom_url_categories`
    * `panos_custom_url_category`
* `dynamic_user_groups`
    * `panos_dynamic_user_group`
* `external_dynamic_lists`
    * `panos_external_dynamic_list` (sources without credentials only)
* `file_blocking_profiles`
    * `panos_file_blocking_security_profile`
* `schedules`
    * `panos_schedule`
* `services`
    * `panos_service` (TCP or UDP)
* `service_groups`
    * `panos_service_group` (non-empty groups only)
* `tags`
    * `panos_administrative_tag`

Panorama profiles. Provider 2.0.15 has no `vsys` location for these types:

* `log_forwarding_profiles`
    * `panos_log_forwarding_profile`
* `security_profile_groups`
    * `panos_security_profile_group`
* `url_filtering_profiles`
    * `panos_url_filtering_security_profile` (without HTTP header insertion)
* `vulnerability_profiles`
    * `panos_vulnerability_security_profile`
* `wildfire_profiles`
    * `panos_wildfire_analysis_security_profile`

Network configuration:

* `aggregate_interfaces`
    * `panos_aggregate_interface`
* `ethernet_interfaces`
    * `panos_ethernet_interface`
* `loopback_interfaces`
    * `panos_loopback_interface`
* `static_routes_ipv4`
    * `panos_virtual_router_static_route_ipv4`
* `static_routes_ipv6`
    * `panos_virtual_router_static_route_ipv6`
* `tunnel_interfaces`
    * `panos_tunnel_interface`
* `virtual_routers`
    * `panos_virtual_router`
* `vlan_interfaces`
    * `panos_vlan_interface`
* `vlans`
    * `panos_vlan`

Firewall `--vsys` only:

* `nat_policy_rules` (explicit selection only)
    * `panos_nat_policy_rules` (one ordered subset)
* `security_policy_rules` (explicit selection only)
    * `panos_security_policy_rules` (one ordered subset)
* `zones`
    * `panos_zone`

```sh
terraformer import panos --panos-v2 --resources=addresses,address_groups --vsys=vsys1
terraformer import panos --panos-v2 --resources=address_groups --device-group=branch
terraformer import panos --panos-v2 --resources=addresses --device-group=shared
terraformer import panos --panos-v2 --resources=services,service_groups,tags --vsys=vsys1
terraformer import panos --panos-v2 --resources=zones --vsys=vsys2 --filter='Type=zone;Name=name;Value=DMZ'
terraformer import panos --panos-v2 --resources=ethernet_interfaces,virtual_routers,static_routes_ipv4 --ngfw
terraformer import panos --panos-v2 --resources='*' --template=edge
```

The v2 wildcard selects every service of the location except security and NAT
rules. Typed filters select only the named
types: use `--filter='Type=address;Name=name;Value=Web-01'`,
`--filter='Type=address_group;Name=name;Value=Servers'`,
`--filter='Type=application_group;Name=name;Value=Browser'`,
`--filter='Type=service;Name=name;Value=AppHTTPS'`,
`--filter='Type=service_group;Name=name;Value=Applications'` or
`--filter='Type=administrative_tag;Name=name;Value=blue'`. Combine filters
to select multiple types. Members and tags remain names in provider order,
including nested groups and built-in services. Terraformer does not
automatically import the objects they reference.

Terraformer skips the objects below and logs how many it skipped. If a name or
ID filter requests one of them, the import fails instead. It also fails if a
typed name or ID does not exist. A category without
objects is empty only if the selected vsys or device group exists; a mistyped
location is an error.

Terraformer skips dynamic or mixed address groups, empty groups and blank
members. It imports services with exactly one TCP or UDP protocol and a
destination port, preserving source ports, ranges and timeout overrides.
It skips predefined `service-http` and `service-https` and UDP overrides
without an explicit timeout. Addresses and application groups accept
`disable_override` of `"yes"` or `"no"`; address groups, services, service
groups and tags accept only `"no"` when set.
Application groups retain ordered application and nested group names.
Objects that a device group inherits from another location and application
groups with tags are skipped. The pinned provider accepts only `color1` through `color42`
except `color18` when a tag color is set. Other values are skipped.

[Zones](https://github.com/PaloAltoNetworks/terraform-provider-panos/blob/v2.0.15/internal/provider/zone.go)
use the same v2 `vsys` location and name encoding as addresses. Grant XML API
access to `show system info` and candidate configuration reads (`action=get`)
for the selected virtual system. This includes uncommitted changes. Panorama
templates and template stacks are not selected by `--device-group`. Terraformer
skips the [factory zone names](https://docs.paloaltonetworks.com/ngfw/getting-started/initial-setup-configuration-ngfws/network-access-for-external-services)
`trust` and `untrust` unless a typed zone name or ID filter selects them.
Only select them if you manage those zones. Interface names remain references
to existing interfaces; no interface or security policy is imported with a zone.
A zone must have exactly one network mode, including an empty interface list
or `tunnel = {}`. Missing or conflicting modes fail the import.

The v2 [address](https://github.com/PaloAltoNetworks/terraform-provider-panos/blob/v2.0.15/internal/provider/address.go),
[address group](https://github.com/PaloAltoNetworks/terraform-provider-panos/blob/v2.0.15/internal/provider/address_group.go),
[application group](https://github.com/PaloAltoNetworks/terraform-provider-panos/blob/v2.0.15/internal/provider/application_group.go),
[service](https://github.com/PaloAltoNetworks/terraform-provider-panos/blob/v2.0.15/internal/provider/service.go),
[service group](https://github.com/PaloAltoNetworks/terraform-provider-panos/blob/v2.0.15/internal/provider/service_group.go)
and [administrative tag](https://github.com/PaloAltoNetworks/terraform-provider-panos/blob/v2.0.15/internal/provider/administrative_tag.go)
importers accept standard base64 of JSON containing `name` and one `location`: `vsys`
with `name` and `ngfw_device`, `device_group` with `name` and `panorama_device`
(device `localhost.localdomain`), or `shared = {}`. Terraform state uses
`location` and `name`, not an `id` attribute.

**Fresh import only.** V2 does not accept Terraformer plans or replay, and
never converts v1 IDs, configuration or state. Both versions use
`panos_address_group`, `panos_application_group`, `panos_service_group`,
`panos_administrative_tag` and `panos_zone`, but v1 firewall objects use
`vsys:name`, not a v2 location. V1 groups use `static_addresses`,
`applications` or `services`, not the v2 `static` or `members` lists.
For Panorama application groups, v2 uses `panos_application_group` with
a device group or shared location instead of `panos_panorama_application_group`.
Keep the default separate
`panos/v2/` output tree or use a fresh destination. Back up v1 state and
reconcile ownership before using the new configuration. For all other
families, continue using the v1 plugin and groups above.

##### Values that the provider changes

Some v2 attributes have a schema default, such as `link_speed = "auto"` on an
Ethernet interface. If the device has no value for one, provider 2.0.15 plans
to add the default, and configuration cannot prevent it. Terraformer skips the
object and logs the attribute, or fails if a filter names the object. Set the
value on the device and import again.

##### Credentials and other owners

Terraformer skips objects with values that it cannot export safely:

- External dynamic lists with authentication, or with a user name, query or
  fragment in the source URL. **Terraformer cannot recognize a token in the
  URL path. Review source URLs before you share the output.**
- Ethernet interfaces with a PPPoE password, and interfaces with DDNS vendor
  settings.
- Virtual routers with OSPF, OSPFv3, BGP or RIP authentication profiles.
- URL filtering profiles with HTTP header insertion.
- Predefined and inherited objects, and entries with values from a Panorama
  template. Import those from their own location.

##### Network configuration

The `default` virtual router is skipped while it has no interface or route,
unless a typed filter names it. Interface lists and next hops remain names.

- Static routes are separate resources. Their ID also contains
  `virtual_router`. `panos_virtual_router` does not include the routes.
- Subinterfaces are not imported; the log shows how many each parent has.
  Destroying the parent interface also removes them from the device.
- Ethernet and aggregate interfaces without exactly one mode are skipped. An
  empty mode, such as Layer 2 without settings, is valid.
- In a template, the location of interfaces and virtual routers includes the
  importing `vsys`, or an empty string if no vsys imports the object. An ID
  filter needs the same value.
- With `--ngfw` or `--template-stack`, the provider does not manage which vsys
  imports an interface or virtual router. Check that membership before you
  recreate an object.

##### One explicitly positioned rule group

Use `--resources=security_policy_rules` or `--resources=nat_policy_rules` with
one typed ID per service in the v2 subset importer format for
[security rules](https://github.com/PaloAltoNetworks/terraform-provider-panos/blob/v2.0.15/docs/resources/security_policy_rules.md#import) or
[NAT rules](https://github.com/PaloAltoNetworks/terraform-provider-panos/blob/v2.0.15/docs/resources/nat_policy_rules.md#import).
This example selects only `Z-Web` and `A-Deny`, already adjacent in that
order immediately after `Prefix` and followed by at least one other rule:

```sh
id=$(printf '%s' '{"location":{"vsys":{"name":"vsys2","ngfw_device":"localhost.localdomain"}},"names":["Z-Web","A-Deny"],"position":{"where":"after","pivot":"Prefix","directly":true}}' | base64 | tr -d '\n')
terraformer import panos --panos-v2 --vsys=vsys2 --resources=security_policy_rules \
  --filter="panos_security_policy_rules=$id"
```

Use a fresh output directory for each group. Confirm no policy or other rule
group already owns these rules. Use `where = "before"` or `where = "after"`
to position the group relative to the named pivot, with `directly` set to
`true`. Both neighboring rules must exist and remain outside the group.
Missing, reordered or noncontiguous rules, a changed neighbor, or any required
move fails the import. The provider reads the entire local candidate rule list
to check placement; only the selected group is exported. Do not combine with
`*`, global filters or Panorama. No policy writes or commits are needed for
discovery or refresh.

NAT groups follow the same steps with `panos_nat_policy_rules`. Each NAT rule
must set the NAT type, service and destination interface, and any
`bi-directional`, `distribution` or DNS rewrite `direction` that applies,
because the provider would otherwise add its default. Source and destination
translation, tags, group tags, the disabled flag and the active/active device
binding are preserved. Descriptions and targets are rejected.

Only local, UUID-bearing universal security rules with explicit action, rule type,
source/destination zones and addresses, applications and services are accepted.
Flat user, category, tag, group tag, schedule, log and inspection options are
preserved. Unmodeled fields, freeform descriptions, profile settings, targets,
QoS, default rules and write-only audit comments are not imported. Review
the plan again before applying: later configuration changes can affect order.
