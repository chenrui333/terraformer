// SPDX-License-Identifier: Apache-2.0

//nolint:revive // lint triage: legacy provider/API/security baseline is tracked in #175.
package azuredevops

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/microsoft/azure-devops-go-api/azuredevops"
	"github.com/microsoft/azure-devops-go-api/azuredevops/core"
	"github.com/microsoft/azure-devops-go-api/azuredevops/git"
	"github.com/microsoft/azure-devops-go-api/azuredevops/graph"

	"github.com/chenrui333/terraformer/terraformutils"
)

type AzureDevOpsServiceGenerator interface {
	terraformutils.ServiceGenerator
	GetResourceConnections() map[string][]string
}

type AzureDevOpsService struct { //nolint
	terraformutils.Service
}

func (az *AzureDevOpsService) GetResourceConnections() map[string][]string {
	return nil
}

func (az *AzureDevOpsService) getConnection() *azuredevops.Connection {
	organizationURL := az.Args["organizationURL"].(string)
	personalAccessToken := az.Args["personalAccessToken"].(string)
	return azuredevops.NewPatConnection(organizationURL, personalAccessToken)
}

func (az *AzureDevOpsService) getCoreClient() (core.Client, error) {
	ctx := context.Background()
	client, err := core.NewClient(ctx, az.getConnection())
	if err != nil {
		return nil, err
	}
	return client, nil
}

func (az *AzureDevOpsService) getGraphClient() (graph.Client, error) {
	ctx := context.Background()
	client, err := graph.NewClient(ctx, az.getConnection())
	if err != nil {
		return nil, err
	}
	return client, nil
}

func (az *AzureDevOpsService) getGitClient() (git.Client, error) {
	ctx := context.Background()
	client, err := git.NewClient(ctx, az.getConnection())
	if err != nil {
		return nil, err
	}
	return client, nil
}

func (az *AzureDevOpsService) appendSimpleResource(id string, resourceName string, resourceType string) {
	newResource := terraformutils.NewSimpleResource(id, resourceName, resourceType, az.ProviderName, []string{})
	az.Resources = append(az.Resources, newResource)
}

// InitialCleanup separates objects whose shared name gives them one address:
// each project has a Contributors group, and repository names repeat too. It
// runs after filtering so that a name which is unique in the output stays.
func (az *AzureDevOpsService) InitialCleanup() {
	az.Service.InitialCleanup()
	owners := make(map[string]string, len(az.Resources))
	shared := map[string]bool{}
	for _, r := range az.Resources {
		address, id := r.InstanceInfo.Id, r.InstanceState.ID
		if owner, ok := owners[address]; ok && owner != id {
			shared[address] = true
		}
		owners[address] = id
	}
	for i := range az.Resources {
		r := &az.Resources[i]
		if shared[r.InstanceInfo.Id] {
			digest := sha256.Sum256([]byte(r.InstanceState.ID))
			r.ResourceName += fmt.Sprintf("-%x", digest[:8])
			r.InstanceInfo.Id = r.InstanceInfo.Type + "." + r.ResourceName
		}
	}
}

// forEachContinuation calls list with the token of each page until a page
// returns no token.
func forEachContinuation(list func(token *string) (next string, err error)) error {
	seen := map[string]bool{}
	var token *string
	for {
		next, err := list(token)
		if err != nil || next == "" {
			return err
		}
		if seen[next] {
			return errors.New("azuredevops: incomplete list: repeated continuation token")
		}
		seen[next] = true
		token = &next
	}
}

func azureDevOpsRequiredUUID(resourceType, field string, value *uuid.UUID) (string, error) {
	if value == nil || *value == uuid.Nil {
		return "", fmt.Errorf("%s resource is missing %s", resourceType, field)
	}
	return value.String(), nil
}

func azureDevOpsResourceName(name *string, fallback string) string {
	if name != nil && *name != "" {
		return *name
	}
	return fallback
}
