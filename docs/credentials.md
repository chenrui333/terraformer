# Credentials in generated files

Terraformer leaves out the credentials that it recognizes. It cannot recognize
all of them, so review generated files before you commit or share them.

| What Terraformer does | When |
|---|---|
| Removes the value | The next plan is still empty without it. This covers most passwords and keys that a provider computes. |
| Skips the resource with a message | The resource cannot be managed safely without the credential. If you selected it by its exact ID, the import stops. |
| Writes the value with a warning | The argument can have a credential, but the value is not recognized as one. The warning names the argument, not the value. |

The same rules apply to a saved plan when you replay it.

Two selections write a credential on request. A Kubernetes Secret with data and
an IBM Cloud toolchain tool are imported if you select them by exact ID.

A refresh by Terraform or OpenTofu reads removed values into state again.
Protect your state. Do not put credentials in filters: plans store filters, and
Terraformer refuses only the ones that it recognizes.

## Values written with a warning

- `aws_appconfig_configuration_profile` validators and
  `aws_appconfig_hosted_configuration_version` content
- `aws_dms_certificate` certificates
- `aws_glue_connection` properties without a login
- `aws_mwaa_environment` options without a known credential name
- `aws_ssm_maintenance_window_task` Lambda payloads and Step Functions input
- `aws_ssm_parameter` values of type `String` and `StringList`
- `cloudflare_pages_project` plain text variables
- `datadog_synthetics_global_variable` values that are not secure
- `github_organization_webhook` and `github_repository_webhook` URLs
- `newrelic_synthetics_script_monitor` scripts
- connection strings of `azurerm_data_factory_linked_service_*` without a password

Terraformer still skips the resource if one of these values has a private key or
a URL with a password.

## Values written without a warning

Providers do not mark these, and Terraformer does not check them:

- environment variables of services and jobs, such as AWS Lambda, App Runner,
  Batch and Google Cloud Functions
- AWS ECS container definitions, including their environment variables
- AWS CodeBuild environment variables
- user data and startup scripts of virtual machines
- AWS API Gateway mapping templates and EventBridge target input
- GitHub Actions variables
- Fastly VCL, snippets and dictionaries
- Google Cloud Run metadata
- fields inside `kubernetes_manifest`
- URLs, unless a check above covers them
- tags, descriptions and other free text

Terraform and OpenTofu show these values in plan output.
