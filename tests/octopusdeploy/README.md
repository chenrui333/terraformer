# Testing the OctopusDeploy provider

Use an isolated Octopus Deploy server and default space, not production. Set
`OCTOPUS_URL` and `OCTOPUS_APIKEY` through your environment. See the
[import guide](../../docs/octopus.md) for the provider version and exclusions.

```sh
terraform init
terraform validate
terraform plan
```

Only apply the fixture in a disposable space where you have permission to
create resources. To read those resources back:

```sh
export OCTOPUS_CLI_SERVER="$OCTOPUS_URL"
export OCTOPUS_CLI_API_KEY="$OCTOPUS_APIKEY"
terraformer import octopusdeploy \
  -r environments,libraryvariablesets,lifecycles,projects,projectgroups,projecttriggers,tagsets
```

Compare `generated/octopusdeploy` with the original files. Validate and plan
the generated configuration, but never apply it alongside the fixture state.
To clean up, run `terraform destroy` in `tests/octopusdeploy` using the fixture's
own state, **not** the generated state. Confirm the plan removes only the fixture.
