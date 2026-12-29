### Use with TencentCloud

Set `TENCENTCLOUD_SECRET_ID` and `TENCENTCLOUD_SECRET_KEY` securely in the
environment. For temporary credentials, also set `TENCENTCLOUD_SECURITY_TOKEN`
for discovery and Terraform refresh. Supply at least one region:

```sh
terraformer import tencentcloud --resources=cvm,cbs --regions=ap-guangzhou
```

#### Filters

Types work with or without the `tencentcloud_` prefix. An ID filter for a type such
as `route_table` or `clb_instance` also leaves out what belongs to other route tables
or load balancers. If you filter a dependent type, too, for example
`route_table_entry`, all of them are listed first, and each filter then selects only
its own type.

#### Database credentials

`mongodb` and `mysql` omit the optional `password` and `root_password` fields.
Earlier versions supplied invented values. Do not apply old generated files or
reuse saved plans. Regenerate in a clean directory and review the plan for
credential changes before adopting it. If old output was applied, check for
password changes and coordinate rotation with database clients.

The `elasticsearch` and `tcaplus` selectors are no longer available. Provider
1.83.49 requires `password` for `tencentcloud_elasticsearch_instance` and
`tencentcloud_tcaplus_cluster` but does not recover it on read. Preserve existing
state and configuration; manage these resources separately with credentials
from your secret manager. Do not apply a plan that removes them because they
are absent from a new export. See [the evidence](../providers/tencentcloud/unsupported_resources.json).

#### Certificates

Provider 1.83.49 does not read the content of some certificates:

* **`tencentcloud_gaap_certificate` is not imported.** The provider requires its
  `content`, but never reads it and cannot import the type. A new value makes
  Terraform delete the live certificate and create another one. Manage these
  certificates separately. Listeners still have their certificate IDs.
* **Some `tencentcloud_cdn_domain` resources are not imported.** A later change of
  the HTTPS settings sends all of them again, without what the provider could not
  read. This applies to domains that verify clients or have a client certificate,
  and to domains with HTTPS whose server certificate has no ID. Other domains
  keep the ID of their server certificate. A saved plan with such a domain is
  refused, too.
* **Do not add `key` to an imported `tencentcloud_ssl_certificate`.** The provider
  does not read the private key, so Terraform would delete the live certificate and
  create another one. The certificate itself is read. To renew it, create a new
  resource, move its users, and then remove the old one.

Terraformer 0.22.0 and earlier wrote `content = ""` for a GAAP certificate. Do not
fill it in, and do not use that file with a state that has the content: both replace
the certificate. To stop managing it without deleting it, run
`terraform state rm ADDRESS` first, and then remove its block. If you have the
original file and a state that belongs to it, keep both.

See [the evidence](../providers/tencentcloud/unsupported_resources.json).

List of supported TencentCloud services:

*    `acl`
     * `tencentcloud_vpc_acl`
     * `tencentcloud_vpc_acl_attachment`
*    `as`
     * `tencentcloud_as_scaling_config`
     * `tencentcloud_as_scaling_group`
*    `cbs`
     * `tencentcloud_cbs_storage`
     * `tencentcloud_cbs_storage_attachment`
*    `cdn`
     * `tencentcloud_cdn_domain`
     * Domains with private origin keys or URL signature keys are skipped, or rejected if selected by exact name. Tencent Cloud can mask a key, and Terraform would store the mask as the key.
     * Domains with a certificate that the provider cannot read are skipped, too. See [Certificates](#certificates).
*    `cfs`
     * `tencentcloud_cfs_file_system`
*    `clb`
     * `tencentcloud_clb_instance`
     * `tencentcloud_clb_listener`
     * `tencentcloud_clb_listener_rule`
     * `tencentcloud_clb_attachment`
*    `cos`
     * `tencentcloud_cos_bucket`
*    `cvm`
     * `tencentcloud_instance`
*    `dnspod`
     * `tencentcloud_dnspod_domain_instance`
     * `tencentcloud_dnspod_record`
*    `eip`
     * `tencentcloud_eip`
     * `tencentcloud_eip_association`
*    `gaap`
     * `tencentcloud_gaap_proxy`
     * `tencentcloud_gaap_realserver`
     * `tencentcloud_gaap_http_domain`
     * `tencentcloud_gaap_http_rule`
     * `tencentcloud_gaap_layer4_listener`
     * `tencentcloud_gaap_layer7_listener`
     * Certificates are skipped, or rejected if selected by exact ID. See [Certificates](#certificates).
*    `key_pair`
     * `tencentcloud_key_pair`
*    `mongodb`
     * `tencentcloud_mongodb_instance`
*    `mysql`
     * `tencentcloud_mysql_instance`
     * `tencentcloud_mysql_readonly_instance`
*    `nat_gateway`
     * `tencentcloud_nat_gateway`
*    `pts`
     * `tencentcloud_pts_project`
*    `redis`
     * `tencentcloud_redis_instance`
*    `route_table`
     * `tencentcloud_route_table`
     * `tencentcloud_route_table_entry`
*    `scf`
     * `tencentcloud_scf_function`
*    `security_group`
     * `tencentcloud_security_group`
     * `tencentcloud_security_group_lite_rule`
*    `ses`
     * `tencentcloud_ses_domain`
     * `tencentcloud_ses_email_address`
     * `tencentcloud_ses_template`
*    `ssl`
     * `tencentcloud_ssl_certificate`
*    `subnet`
     * `tencentcloud_subnet`
*    `tat`
     * `tencentcloud_tat_command`
     * `tencentcloud_tat_invoker`
*    `vpc`
     * `tencentcloud_vpc`
*    `vpn`
     * `tencentcloud_vpn_gateway`
