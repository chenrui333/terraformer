### Use with Opsgenie

Atlassian [shuts Opsgenie down on December 15, 2027](https://www.atlassian.com/software/opsgenie/migration)
and deletes data that was not moved. New sales ended on June 4, 2025. Atlassian
has a tool that moves accounts to Jira Service Management. Terraformer imports
teams, users and services until the shutdown, but does not convert them.

Set `OPSGENIE_API_KEY` in the environment. The `plan` command requires this
instead of `--api-key` so the key is not saved with the plan.

For EU accounts, set `OPSGENIE_API_URL=api.eu.opsgenie.com` before discovery.
Use the bare host, without a scheme or path. The default is `api.opsgenie.com`;
the SDK also supports `api.sandbox.opsgenie.com`. Discovery, provider refresh,
new saved plans and generated provider configuration use the selected host.

Older plans did not record the host and may contain an API key saved with
`--api-key`. Regenerate them with the correct region and an environment key,
then securely delete the old plan files and any copies. Rotate any key saved
in a plan, especially if the file was shared or a copy cannot be removed.

```
terraformer import opsgenie --resources=team,user,service
```

List of supported Opsgenie services:

*   `service`
    * `opsgenie_service`
*   `team`
    * `opsgenie_team`
*   `user`
    * `opsgenie_user`
