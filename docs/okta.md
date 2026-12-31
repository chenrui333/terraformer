### Use with Okta

Go callers of `OktaService.Client` must use `github.com/okta/okta-sdk-golang/v9/okta`.
`ClientV6` is no longer provided.

Set `OKTA_API_TOKEN` securely in the environment. For an organization at
`https://dev-12345678.okta.com/`, use:

```sh
export OKTA_ORG_NAME=dev-12345678
export OKTA_BASE_URL=okta.com
terraformer import okta --resources=okta_user,okta_group
terraformer import okta --resources=okta_user --filter=user=USER_ID
```

#### Service selectors

Use the full `okta_` name for `--resources`, not a category like `app` or
`user`. The ID filter uses the Terraform type without `okta_`. The following
selectors each emit the Terraform type of the same name:

* Applications: `okta_app_auto_login`, `okta_app_basic_auth`, `okta_app_bookmark`,
  `okta_app_oauth`, `okta_app_saml`, `okta_app_secure_password_store`,
  `okta_app_signon_policy`, `okta_app_signon_policy_rule`, `okta_app_swa`,
  `okta_app_three_field`
* Authorization: `okta_auth_server_policy`, `okta_auth_server_policy_rule`,
  `okta_auth_server_scope`
* Authentication and identity: `okta_authenticator`, `okta_idp_oidc`,
  `okta_idp_saml`, `okta_idp_social`
* Groups and users: `okta_group`, `okta_group_rule`, `okta_user`, `okta_user_type`
* Policies: `okta_policy_rule_mfa`, `okta_policy_rule_password`,
  `okta_policy_rule_signon`, `okta_policy_signon`
* Other: `okta_event_hook`, `okta_network_zone`, `okta_template_sms`, `okta_trusted_origin`

These selectors can emit different or additional Terraform types:

| Selector | Terraform types |
| --- | --- |
| `okta_app_user_schema` | `okta_app_user_schema_property`, `okta_app_user_base_schema_property` |
| `okta_auth_server` | `okta_auth_server`, `okta_auth_server_default` |
| `okta_auth_server_claim` | `okta_auth_server_claim`, `okta_auth_server_claim_default` |
| `okta_factor` | `okta_factor`, `okta_factor_totp` |
| `okta_policy_mfa` | `okta_policy_mfa`, `okta_policy_mfa_default` |
| `okta_policy_password` | `okta_policy_password`, `okta_policy_password_default` |
| `okta_user_schema` | `okta_user_schema_property`, `okta_user_base_schema_property` |

#### Inactive identity providers

The Okta provider does not read the `status` of `okta_idp_oidc` and
`okta_idp_social`. An import writes `status = ""`, also for an inactive identity
provider. Set the real value, `ACTIVE` or `INACTIVE`, before you change such a
resource. Without the argument, the provider uses its default `ACTIVE`.

#### Hook migration

`okta_inline_hook` previously selected **event hooks**, not inline hooks.
Terraformer now rejects it. The Okta 8.0.0 provider cannot recover inline
hook authentication values or OAuth client secrets from an ID. Manage inline
hooks separately with the original configuration and a secure credential source.

`okta_event_hook` skips hooks with authentication, custom headers, subscription
filters, or endpoints other than HTTPS URLs without user info, query strings
or fragments. Replay of a saved plan checks authentication and headers again.
Check endpoint paths for embedded secrets before importing.

Discard old import plans and regenerate in a clean directory. Back up state
securely and compare event hook IDs across both old selectors before adopting
the new output. Do not rename an event hook to an inline hook, manage the same
event hook twice, or apply a plan that deletes omitted hooks. Rotate credentials
if earlier exports exposed them. See [the evidence](../providers/okta/unsupported_resources.json).

### Stable policy addresses

Addresses of app sign-on policies, their rules, authenticators and factors end
in the Okta ID. In 0.20.0 and earlier the suffix was random, so each import
gave the same object a new address. Use `terraform state mv` when you merge new
output into existing state.
