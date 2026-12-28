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
  * Applications with an add-on credential are skipped, or rejected if selected by exact ID. Auth0 returns it in plain text.
  * The global application, which Auth0 creates for the tenant, is not imported. If older output has it, import into a new directory.
* `auth0_client_grant`
* `auth0_custom_domain`
* `auth0_hook`
* `auth0_log_stream`
  * Streams with a Datadog key, Segment key, Splunk token, Sumo Logic source address, HTTP authorization value or custom HTTP headers such as `X-Api-Key` are skipped, or rejected if selected by exact ID.
* `auth0_prompt`
* `auth0_resource_server`
  * The HS256 signing secret is left out, which does not change it. A later Terraform refresh still reads it into state, so protect it.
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

Both still run until these dates, then Auth0 removes them. Their code has been
read-only since November 18, 2024, including through Terraform.

Terraformer keeps importing all three services until Auth0 removes them. Use
them to export existing configuration, then convert the code by following the
vendor guides. Import the new Actions with `auth0_action` and
`auth0_trigger_actions`. Renaming a hook or rule in Terraform state does not
turn it into an Action.
