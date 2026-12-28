package opal

import (
	"context"
	"fmt"

	"github.com/chenrui333/terraformer/terraformutils"
	opalsdk "github.com/opalsecurity/opal-go"
)

type GroupGenerator struct {
	OpalService
}

func (g *GroupGenerator) createResources(groups []opalsdk.Group) ([]terraformutils.Resource, error) {
	resources := []terraformutils.Resource{}

	for _, group := range groups {
		resourceID, err := opalRequiredString("opal_group", "group_id", group.GroupId)
		if err != nil {
			return nil, err
		}
		name := normalizeResourceName(opalResourceDisplayName(group.Name, resourceID))

		resources = append(resources, terraformutils.NewSimpleResource(
			resourceID,
			name,
			"opal_group",
			"opal",
			[]string{},
		))
	}

	return resources, nil
}

func (g *GroupGenerator) InitResources() error {
	client, err := g.newClient()
	if err != nil {
		return fmt.Errorf("unable to list opal groups: %w", err)
	}

	groups, _, err := client.GroupsAPI.GetGroups(context.TODO()).Execute()
	if err != nil {
		return fmt.Errorf("unable to list opal groups: %w", err)
	}

	for {
		resources, err := g.createResources(groups.Results)
		if err != nil {
			return err
		}
		g.Resources = append(g.Resources, resources...)

		if !groups.HasNext() || groups.Next == nil {
			break
		}

		groups, _, err = client.GroupsAPI.GetGroups(context.TODO()).Cursor(*groups.Next).Execute()
		if err != nil {
			return fmt.Errorf("unable to list opal groups: %w", err)
		}
	}

	return nil
}
