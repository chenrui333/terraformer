### Use with Myra Security

Example using a Myra Security API Key and corresponding Token:

```
export MYRASEC_API_SECRET=[MYRASEC_API_SECRET]
export MYRASEC_API_KEY=[MYRASEC_API_KEY]
./terraformer import myrasec --resources=domain
```

#### Settings

A domain or subdomain inherits each setting that it does not store itself. An import writes only the settings that it stores, also if the value is `false`, `0` or an empty list. Inherited settings stay out of the configuration.

Terraformer 0.22.0 and earlier wrote every unset switch as `false` and every unset number as `0`. Do not apply such files: they would stop the inheritance. If you already use one, compare it with a new import and remove the settings that the new files do not have.

List of supported Myra Security services:

* `cache_setting`
  * `myrasec_cache_setting`
* `dns_record`
  * `myrasec_dns_record`
* `domain`
  * `myrasec_domain`
* `error_page`
  * `myrasec_error_page`
* `ip_filter`
  * `myrasec_ip_filter`
* `maintenance`
  * `myrasec_maintenance`
* `redirect`
  * `myrasec_redirect`
* `settings`
  * `myrasec_settings`
  * Settings with a CSP nonce key are skipped, or rejected if selected by exact ID, because Myra returns the key.
* `waf_rule`
  * `myrasec_waf_rule`
