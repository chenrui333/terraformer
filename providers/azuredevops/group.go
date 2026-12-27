package azuredevops

import (
	"context"
	"errors"

	"github.com/microsoft/azure-devops-go-api/azuredevops/graph"
)

type GroupGenerator struct {
	AzureDevOpsService
}

func (az *GroupGenerator) listResources() ([]graph.GraphGroup, error) {
	client, fail := az.getGraphClient()
	if fail != nil {
		return nil, fail
	}
	ctx := context.Background()
	var resources []graph.GraphGroup
	err := forEachContinuation(func(token *string) (string, error) {
		page, err := client.ListGroups(ctx, graph.ListGroupsArgs{ContinuationToken: token})
		if err != nil {
			return "", err
		}
		resources = append(resources, *page.GraphGroups...)
		// The last page has an empty token, not a missing one.
		if page.ContinuationToken == nil || len(*page.ContinuationToken) == 0 {
			return "", nil
		}
		return (*page.ContinuationToken)[0], nil
	})
	return resources, err
}

func (az *GroupGenerator) appendResource(resource *graph.GraphGroup) error {
	if resource.Descriptor == nil || *resource.Descriptor == "" {
		return errors.New("azuredevops_group resource is missing descriptor")
	}
	name := firstNonEmpty(resource.DisplayName, resource.MailAddress, resource.OriginId)
	az.appendSimpleResource(*resource.Descriptor, azureDevOpsResourceName(name, *resource.Descriptor), "azuredevops_group")
	return nil
}

func (az *GroupGenerator) InitResources() error {
	resources, err := az.listResources()
	if err != nil {
		return err
	}
	for _, resource := range resources {
		if err := az.appendResource(&resource); err != nil {
			return err
		}
	}
	return nil
}

func (az *GroupGenerator) GetResourceConnections() map[string][]string {
	return map[string][]string{
		"project": {"scope", "id"},
	}
}
