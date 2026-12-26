### Use with Auth0

Example:

```
$ export AUTH0_DOMAIN=<DOMAIN>
$ export AUTH0_CLIENT_ID=<CLIENT_ID>
$ export AUTH0_CLIENT_SECRET=<CLIENT_SECRET>
$ terraformer import auth0 --resources=auth0_role,auth0_user
```

List of supported Auth0 services:

* `auth0_action`
* `auth0_branding`
* `auth0_client`
* `auth0_client_grant`
* `auth0_custom_domain`
* `auth0_hook`
* `auth0_log_stream`
* `auth0_prompt`
* `auth0_resource_server`
* `auth0_role`
* `auth0_rule`
* `auth0_rule_config`
* `auth0_tenant`
* `auth0_trigger_actions`
* `auth0_user`

#### Hooks and Rules end of life

Auth0 is retiring two extensibility features in favor of Actions:

| Terraformer services | End of life | Vendor notice |
| --- | --- | --- |
| `auth0_hook` | April 30, 2027 | [Migrate from Hooks to Actions](https://auth0.com/docs/customize/actions/migrate/migrate-from-hooks-to-actions) |
| `auth0_rule`, `auth0_rule_config` | January 31, 2028 | [Migrate from Rules to Actions](https://auth0.com/docs/customize/actions/migrate/migrate-from-rules-to-actions) |

Hooks and Rules stop running and are removed after these dates. Auth0 has
already blocked code edits to both, including through Terraform. Use these
services to export existing configuration before the deadline, then convert
the code by following the vendor guides. Renaming a hook or rule in Terraform
state does not turn it into an Action.
