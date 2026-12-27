// SPDX-License-Identifier: Apache-2.0

package octopusdeploy

import (
	"context"
	"fmt"
	"log"
	"strconv"
	"strings"

	"github.com/OctopusDeploy/go-octopusdeploy/v2/pkg/actions"
	"github.com/OctopusDeploy/go-octopusdeploy/v2/pkg/actiontemplates"
	octopusdeploy "github.com/OctopusDeploy/go-octopusdeploy/v2/pkg/client"
	"github.com/OctopusDeploy/go-octopusdeploy/v2/pkg/environments"
	"github.com/OctopusDeploy/go-octopusdeploy/v2/pkg/filters"
	"github.com/OctopusDeploy/go-octopusdeploy/v2/pkg/lifecycles"
	"github.com/OctopusDeploy/go-octopusdeploy/v2/pkg/projects"
	"github.com/OctopusDeploy/go-octopusdeploy/v2/pkg/triggers"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

type GenericGenerator struct {
	OctopusDeployService
	APIService string
}

func (g *GenericGenerator) InitResources() error {
	return g.InitResourcesContext(context.Background())
}

func (g *GenericGenerator) InitResourcesContext(ctx context.Context) error {
	client, err := g.Client(ctx)
	if err != nil {
		return err
	}
	return g.createResources(client)
}

func (g *GenericGenerator) createResources(client *octopusdeploy.Client) error {
	service := strings.ToLower(g.APIService)
	spaceID := client.GetSpaceID()
	// The package-level GetAll methods expand the space literally, without
	// resolving a default. Never request a collection under /api//.
	if spaceID == "" && (service == "environments" || service == "lifecycles" || service == "projecttriggers") {
		return fmt.Errorf("octopusdeploy: no default space for %s", service)
	}
	switch service {
	case "environments":
		resources, err := environments.GetAll(client, spaceID)
		if err != nil {
			return err
		}
		for _, env := range resources {
			// The provider reads these booleans only when prior state isn't null.
			g.addResource(env.ID, env.Name, "octopusdeploy_environment", map[string]string{
				"allow_dynamic_infrastructure": strconv.FormatBool(env.AllowDynamicInfrastructure),
				"use_guided_failure":           strconv.FormatBool(env.UseGuidedFailure),
			})
		}
	case "libraryvariablesets":
		resources, err := client.LibraryVariableSets.GetAll()
		if err != nil {
			return err
		}
		for _, set := range resources {
			// Script modules share the endpoint but not the Terraform resource.
			if set.ContentType != "Variables" || !readableTemplates(set.Templates, false) {
				log.Printf("Skipping Octopus library set %q: not a variable set or has a sensitive template", set.ID)
				reason := importreport.ReasonCredential
				if set.ContentType != "Variables" {
					reason = importreport.ReasonUnsupported
				}
				g.CountSkipped(reason, "octopusdeploy_library_variable_set", set.ID)
				continue
			}
			// MapFromLibraryVariableSet copies space_id from prior state.
			g.addResource(set.ID, set.Name, "octopusdeploy_library_variable_set", map[string]string{"space_id": set.SpaceID})
		}
	case "lifecycles":
		resources, err := lifecycles.GetAll(client, spaceID)
		if err != nil {
			return err
		}
		for _, lifecycle := range resources {
			g.addResource(lifecycle.ID, lifecycle.Name, "octopusdeploy_lifecycle", nil)
		}
	case "projects":
		resources, err := client.Projects.GetAll()
		if err != nil {
			return err
		}
		for _, project := range resources {
			if project.IsVersionControlled || project.LifecycleID == "" || project.ProjectGroupID == "" ||
				(project.PersistenceSettings != nil && project.PersistenceSettings.Type() != projects.PersistenceSettingsTypeDatabase) ||
				!readableTemplates(project.Templates, true) {
				log.Printf("Skipping Octopus project %q: version controlled, missing parent or unreadable template", project.ID)
				g.CountSkipped(importreport.ReasonUnsupported, "octopusdeploy_project", project.ID)
				continue
			}
			// Only a non-null prior block is reconciled with deployment settings.
			var attrs map[string]string
			if project.ConnectivityPolicy != nil {
				attrs = map[string]string{"connectivity_policy.#": "1"}
			}
			// Read returns both channel aliases, which conflict in HCL. Automatic
			// release creation belongs to octopusdeploy_project_auto_create_release.
			g.addResource(project.ID, project.Name, "octopusdeploy_project", attrs, "^discrete_channel_release$", "^auto_create_release$")
		}
	case "projectgroups":
		resources, err := client.ProjectGroups.GetAll()
		if err != nil {
			return err
		}
		for _, group := range resources {
			g.addResource(group.ID, group.Name, "octopusdeploy_project_group", nil)
		}
	case "projecttriggers":
		resources, err := triggers.GetAll(client, spaceID)
		if err != nil {
			return err
		}
		for _, trigger := range resources {
			if !isDeploymentTargetTrigger(trigger) {
				log.Printf("Skipping Octopus project trigger %q: not a supported deployment target trigger", trigger.ID)
				g.CountSkipped(importreport.ReasonUnsupported, "octopusdeploy_project_deployment_target_trigger", trigger.ID)
				continue
			}
			// Names are only unique within a project. Read uses the trigger ID
			// but does not restore the required project_id.
			g.addResource(trigger.ID, trigger.ID, "octopusdeploy_project_deployment_target_trigger", map[string]string{"project_id": trigger.ProjectID})
		}
	case "tagsets":
		resources, err := client.TagSets.GetAll()
		if err != nil {
			return err
		}
		for _, set := range resources {
			g.addResource(set.ID, set.Name, "octopusdeploy_tag_set", nil)
		}
	default:
		return fmt.Errorf("octopusdeploy: unsupported service %q", g.APIService)
	}
	return nil
}

func (g *GenericGenerator) addResource(id, name, resourceType string, attrs map[string]string, ignore ...string) {
	if id == "" || name == "" {
		log.Printf("Skipping %s %q: missing ID or name", resourceType, id)
		g.CountSkipped(importreport.ReasonIncompleteDiscovery, resourceType, id)
		return
	}
	resource := terraformutils.NewResource(id, name, resourceType, g.ProviderName, attrs, nil, nil)
	resource.IgnoreKeys = ignore
	g.Resources = append(g.Resources, resource)
}

func readableTemplates(templates []actiontemplates.ActionTemplateParameter, project bool) bool {
	for _, template := range templates {
		// Project read dereferences DefaultValue; library set read accepts nil.
		if template.Name == "" || (project && template.DefaultValue == nil) ||
			(template.DefaultValue != nil && template.DefaultValue.IsSensitive) {
			return false
		}
	}
	return true
}

func isDeploymentTargetTrigger(trigger *triggers.ProjectTrigger) bool {
	// The provider asserts both concrete types on read, and writes triggers
	// with an empty description and IsDisabled=false on update.
	_, autoDeploy := trigger.Action.(*actions.AutoDeployAction)
	filter, machine := trigger.Filter.(*filters.DeploymentTargetFilter)
	if !autoDeploy || !machine || trigger.IsDisabled || trigger.Description != "" || trigger.ProjectID == "" || trigger.Name == "" {
		return false
	}
	// These are the allowlists in buildProjectDeploymentTargetTriggerResource.
	for _, group := range filter.EventGroups {
		switch group {
		case "Machine", "MachineCritical", "MachineAvailableForDeployment", "MachineUnavailableForDeployment", "MachineHealthChanged":
		default:
			return false
		}
	}
	for _, category := range filter.EventCategories {
		switch category {
		case "MachineCleanupFailed", "MachineAdded", "MachineDeploymentRelatedPropertyWasUpdated", "MachineDisabled", "MachineEnabled",
			"MachineHealthy", "MachineUnavailable", "MachineUnhealthy", "MachineHasWarnings":
		default:
			return false
		}
	}
	return true
}

func (g *GenericGenerator) PostConvertHook() error {
	for _, resource := range g.Resources {
		if resource.InstanceInfo.Type != "octopusdeploy_lifecycle" {
			continue
		}
		trimRetention(resource.Item)
		phases, _ := resource.Item["phase"].([]interface{})
		for _, phase := range phases {
			trimRetention(phase.(map[string]interface{}))
		}
	}
	return nil
}

func trimRetention(item map[string]interface{}) {
	// Read includes computed unit and quantity even when configuration
	// forbids them. Keep those values in state, not in the generated HCL.
	for _, key := range []string{"release_retention_with_strategy", "tentacle_retention_with_strategy"} {
		blocks, _ := item[key].([]interface{})
		for _, block := range blocks {
			retention := block.(map[string]interface{})
			switch retention["strategy"] {
			case "Forever", "Default":
				delete(retention, "quantity_to_keep")
				delete(retention, "unit")
			}
		}
	}
}
