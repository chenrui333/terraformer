### Use with Fastly

Declare the Fastly provider in your working directory's `versions.tf`:

```hcl
terraform {
  required_providers {
    fastly = {
      source  = "fastly/fastly"
      version = "10.5.0"
    }
  }
}
```

Set `FASTLY_API_KEY` and `FASTLY_CUSTOMER_ID` in the environment.
Terraformer uses the customer ID for user discovery, not as a provider argument.

```sh
terraform init
terraformer import fastly -r service_v1,user
terraformer import fastly -r service_v1 --filter='service_acl_entries=SERVICE_ID/ACL_ID'
```

`service_v1` is still the Terraformer CLI group. Use current Terraform resource
names (with or without the `fastly_` prefix) in typed filters.

| CLI group | Terraform resource | Terraform import ID |
| --- | --- | --- |
| `service_v1` | `fastly_service_vcl` | `SERVICE_ID@VERSION` |
| `service_v1` | `fastly_service_compute` | `SERVICE_ID@VERSION` |
| `service_v1` | `fastly_service_dictionary_items` | `SERVICE_ID/DICTIONARY_ID` |
| `service_v1` | `fastly_service_acl_entries` | `SERVICE_ID/ACL_ID` |
| `service_v1` | `fastly_service_dynamic_snippet_content` | `SERVICE_ID/SNIPPET_ID` |
| `tls_subscription` | `fastly_tls_subscription` | `SUBSCRIPTION_ID` |
| `tls_subscription` | `fastly_tls_activation` | `ACTIVATION_ID` (custom certificates only) |
| `user` | `fastly_user` | `USER_ID` |

Terraformer selects the **latest version** once per service, even when a different
version is active. It imports service configuration with `activate = false` and
uses the same version to discover dictionaries and, for VCL, ACLs and dynamic
snippets. The service state ID is the bare service ID. For a manual import,
omitting `@VERSION` selects the active version when available.

Review before applying:

- The Fastly importer enables `manage_items` and `manage_entries`. Applying the
  generated configuration can overwrite changes to these versionless collections.
  Dynamic snippet content follows Fastly's default `manage_snippets = false`.
  Static snippets remain on the VCL service. Write-only dictionary **items**
  cannot be read and are skipped.
- Terraformer skips a service rather than emitting a partial parent if a Compute
  package needs local `filename` or `content`, or if the service uses client
  certificates, credential-backed logging or a logging URL with user info or a
  query string. Manage those parents manually with the original package and
  secure credential inputs. Independently readable children can still be imported.
  Review VCL, snippets, headers and dictionary values for embedded secrets;
  protect generated files and state.
- Fastly manages activations on subscription domains. Use the subscription's
  `configuration_id` rather than declaring a second activation for those domains.

### Migrating legacy state

Follow the [Fastly migration guide](https://github.com/fastly/terraform-provider-fastly/blob/v10.5.0/docs/guides/1.0.0.md).
Back up the state securely and record the IDs before upgrading. Replace
`fastly_service_v1` with `fastly_service_vcl`. Remove the `_v1` suffix from
`fastly_service_acl_entries_v1`, `fastly_service_dictionary_items_v1`,
`fastly_service_dynamic_snippet_content_v1` and `fastly_user_v1`. Update references
and use the full service/child ID for child filters and imports. Generated child
addresses now include the service ID.

For existing managed state, remove only the old address from state, then import
its replacement into the updated configuration. For example:

```sh
(umask 077 && set -C && terraform state pull > "$HOME/fastly-backup.tfstate") &&
terraform state rm 'fastly_service_acl_entries_v1.example' &&
terraform import 'fastly_service_acl_entries.example' 'SERVICE_ID/ACL_ID' &&
terraform plan
```

Do not apply between removal and re-import. If regenerating instead, use a clean
output directory and compare the new plan with the original configuration before
replacing any existing state.
