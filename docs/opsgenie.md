### Use with Opsgenie

For existing accounts, export configuration before the
[Opsgenie shutdown](https://www.atlassian.com/software/opsgenie/migration).
This does not migrate resources to Jira Service Management. Set
`OPSGENIE_API_KEY` in the environment.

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
