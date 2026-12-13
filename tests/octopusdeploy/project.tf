resource "octopusdeploy_project" "deploymark_api" {
  name             = "Deploymark API"
  description      = "Annotate deployments"
  lifecycle_id     = octopusdeploy_lifecycle.stage_prod.id
  project_group_id = octopusdeploy_project_group.utilities.id
}

resource "octopusdeploy_project_deployment_target_trigger" "web" {
  name       = "Web targets"
  project_id = octopusdeploy_project.deploymark_api.id
  roles      = ["web"]
}
