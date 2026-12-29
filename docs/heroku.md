### Use with Heroku

This utilizes [terraform-provider-heroku](https://registry.terraform.io/providers/heroku/heroku/latest).

Heroku organizes itself by apps. This importer tool is designed to capture complete apps with all their dependent resources like addons, domains, etc.

#### Apps by ID or Name

An app filter can use the ID (UUID) or the name. Prefer the ID, because names can change. With `--team`, a filter selects only among the apps of this team, and Terraformer sends one more request for each app that it reads. The list of the team does not say whether Heroku manages the certificate of an app; such certificates are not imported. To get an app ID, use Heroku CLI to get the top-level `id` property:

```
heroku apps:info --json --app=<NAME>
```

#### App Config Vars

Terraformer removes config vars from the configuration and the state that it writes, because Heroku does not say which ones are secrets. They stay in the live app, and an import plans no change for them. The Heroku provider still reads them: by default, the next refresh puts all of them into state again, as `all_config_vars`. Protect your state, or set [`set_app_all_config_vars_in_state`](https://registry.terraform.io/providers/heroku/heroku/latest/docs#argument-reference) to `false` in the `customizations` block of the provider.

**Before you add `config_vars` to a configuration, check whether your state already lists config vars in `config_vars`.** The provider does not compare `all_config_vars` with your configuration. Terraformer 0.21.0 and earlier wrote `config_vars` to the configuration. If you applied that configuration, they are in your state, and Terraform treats your list as complete:

| State of the app | `config_vars` in the configuration | Result |
|---|---|---|
| Lists config vars | None | Nothing changes. State keeps its list. |
| Lists config vars | Only some of them, or `{}` | **Terraform removes the others from the live app.** |
| Lists none, for example after a new import | Any | Terraform adds or updates only the ones that you list. |

To manage one config var safely:

1. If state lists config vars, or if you are not sure, remove the app from state with `terraform state rm ADDRESS`, then run `terraform import ADDRESS APP_ID`. This changes nothing in Heroku. If you keep the state instead, list every config var that it has.
2. Add the config var to `config_vars`, or to `sensitive_config_vars` if it is a secret.
3. Read the plan. A line such as `- "NAME" = "value" -> null` removes a config var that you did not list. The plan shows values of `config_vars`, so keep it private.

After you list a config var, Terraform manages it. If you delete it from a list that stays in the configuration, Terraform removes it from the app.

In a new state, `config_vars = {}` changes nothing, because `config_vars` in state is empty. A refresh fills only `all_config_vars`.

To move a config var from `config_vars` to `sensitive_config_vars`, delete it from the first and add it to the second in the same change. If state still has it in `config_vars` and the configuration does not set `config_vars`, the apply stops with `Detected duplicate config vars`.

#### Team Apps

An app of a team gets an `organization` block with the name of the team, `locked` and `personal`:

* `locked` is the setting of the live app. If you change it, Terraform locks or unlocks the app.
* **Do not change `personal`.** Heroku does not return this setting, so it is always `false` after an import. Another value makes Terraform delete the app with its add-ons, such as databases, and create new ones.

#### Builds

The imported configuration cannot build & launch apps in a new place. To launch apps that have been imported with Terraformer, one of the following is required:
* source pushed to the new Heroku apps, `git push heroku master` from each app's repo
* new apps added to an existing Heroku pipelines and promoted to, via the web dashbord or CLI
* new apps connected for GitHub deployments, via the web dashboard
* a [`heroku_build` resource](https://registry.terraform.io/providers/heroku/heroku/latest/docs/resources/build) added to the Terraform configuration.

#### Example

✏️  *Please replace angle-bracketed* `<VALUES>` *with your specific values.*

```
export HEROKU_API_KEY=<token>

# All team's apps
./terraformer import heroku --resources=app --team=<NAME>

# Specific app(s), by UUID
./terraformer import heroku --resources=app --filter=app=<ID>
./terraformer import heroku --resources=app --filter=app=<ID>:<ID2>:<ID3>

# Output directory
./terraformer import heroku --resources=app --filter=app=<ID> --path-pattern='{output}/{provider}/<DIRECTORY NAME>'

# All enabled features of HEROKU_API_KEY's Heroku account
./terraformer import heroku --resources=account_feature
```

Heroku Terraformer resources with the terraform-provider-heroku resources they import:

*   `account_feature`
    * `heroku_account_feature`
*   `app`
    * `heroku_addon`
    * `heroku_addon_attachment` (includes attachments to other apps)
    * `heroku_app`
    * `heroku_app_feature`
    * `heroku_app_webhook`
    * `heroku_domain`
    * `heroku_drain`
        * Requires permission to list the app's log drains. A refusal stops the import.
    * `heroku_formation`
    * `heroku_ssl`
*   `pipeline`
    * `heroku_pipeline`
*   `pipeline_coupling`
    * `heroku_pipeline_coupling`
*   `team_collaborator`
    * `heroku_team_collaborator`
*   `team_member`
    * `heroku_team_member`

