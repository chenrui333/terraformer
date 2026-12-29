### Use with Myra Security

Example using a Myra Security API Key and corresponding Token:

```
export MYRASEC_API_SECRET=[MYRASEC_API_SECRET]
export MYRASEC_API_KEY=[MYRASEC_API_KEY]
./terraformer import myrasec --resources=domain
```

#### Settings

A domain or subdomain inherits each setting that it does not store itself. An import writes only the settings that it stores, also if the value is `false` or `0`. Inherited settings stay out of the configuration. A saved plan with any other setting is refused: add your own settings after the import.

Terraformer 0.22.0 and earlier wrote every unset switch as `false` and every unset number as `0`. Do not apply such files: they would stop the inheritance. If you already use one, compare it with a new import and with the settings in Myra. Remove only the values that you know are invented, such as `false` or `0` for a setting that nobody set.

A new import does not have every setting that you manage. Keep these in your configuration:

* `myra_ssl_certificate` and `myra_ssl_certificate_key`. Provider 1.87.0 reads the certificate only if you already manage it, and never reads the key. If you remove the pair, the provider deletes it from this level, and the certificate of the parent level applies again.
* An empty list that you set yourself. An import writes only an empty `keep_image_metadata`, because the provider treats other empty lists as unset.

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
  * Provider 1.87.0 never reads the private key of a certificate. State of an earlier provider can have it: such settings are skipped, too, and a saved plan with them is refused.
* `waf_rule`
  * `myrasec_waf_rule`
