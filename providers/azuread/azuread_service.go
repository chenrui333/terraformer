// SPDX-License-Identifier: Apache-2.0

package azuread

import (
	"context"
	"fmt"
	"strings"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/hashicorp/go-azure-sdk/sdk/auth"
	"github.com/hashicorp/go-azure-sdk/sdk/client/msgraph"
	"github.com/hashicorp/go-azure-sdk/sdk/environments"
)

type AzureADService struct { //nolint
	terraformutils.Service
}

type ServiceGenerator interface {
	terraformutils.ServiceGenerator
	GetResourceConnections() map[string][]string
}

func (az *AzureADService) graphClient(ctx context.Context) (*msgraph.Client, error) {
	environment := az.Args["environment"].(*environments.Environment)
	tenantID := az.Args["tenant_id"].(string)
	clientID := az.Args["client_id"].(string)
	clientSecret := az.Args["client_secret"].(string)

	credentials := auth.Credentials{
		Environment:                           *environment,
		TenantID:                              tenantID,
		ClientID:                              clientID,
		ClientSecret:                          clientSecret,
		EnableAuthenticatingUsingClientSecret: true,
	}
	authorizer, err := auth.NewAuthorizerFromCredentials(ctx, credentials, environment.MicrosoftGraph)
	if err != nil {
		return nil, err
	}
	client, err := msgraph.NewClient(environment.MicrosoftGraph, "Terraformer", msgraph.VersionOnePointZero)
	if err != nil {
		return nil, err
	}
	client.SetAuthorizer(authorizer)
	client.DisableRetries = true // Disable eventual consistency retries, not throttling retries.
	return client, nil
}

func (az *AzureADService) GetResourceConnections() map[string][]string {
	return nil
}

func (az *AzureADService) appendSimpleResource(id string, resourceName string, resourceType string) {
	newResource := terraformutils.NewResource(id, resourceName, resourceType, az.ProviderName, map[string]string{
		"id": id,
	}, []string{}, map[string]interface{}{})
	// Graph omits writebackConfiguration for groups without writeback.
	// AzureAD only updates this attribute on read when the block is present.
	if resourceType == "azuread_group" {
		newResource.InstanceState.Attributes["writeback_enabled"] = "false"
	}
	az.Resources = append(az.Resources, newResource)
}

type directoryObject struct {
	ID          string `json:"id"`
	DisplayName string `json:"displayName"`
}

func (az *AzureADService) initDirectoryObjects(kind string) error {
	ctx := context.Background()
	client, err := az.graphClient(ctx)
	if err != nil {
		return err
	}
	return az.discoverDirectoryObjects(ctx, client, kind)
}

func (az *AzureADService) discoverDirectoryObjects(ctx context.Context, client *msgraph.Client, kind string) error {
	objects, err := listGraph[directoryObject](ctx, client, strings.TrimSuffix(graphPath(kind), "/"), "id,displayName")
	if err != nil {
		return err
	}
	start := len(az.Resources)
	for i := range objects {
		if err := az.appendDirectoryObject(kind, &objects[i]); err != nil {
			az.Resources = az.Resources[:start]
			return err
		}
	}
	return nil
}

func (az *AzureADService) appendDirectoryObject(kind string, object *directoryObject) error {
	if object == nil {
		return fmt.Errorf("azuread_%s resource is nil", kind)
	}
	if object.ID == "" {
		return fmt.Errorf("azuread_%s resource is missing id", kind)
	}
	az.appendSimpleResource(graphPath(kind)+object.ID, azureADQualifiedResourceName(object.DisplayName, object.ID), "azuread_"+kind)
	return nil
}

// omitFeatureBlocks keeps only the tags. Reads show the same tags as feature
// blocks too, but the provider accepts one form in a configuration.
func (az *AzureADService) omitFeatureBlocks() {
	for i := range az.Resources {
		delete(az.Resources[i].Item, "feature_tags")
		delete(az.Resources[i].Item, "features")
	}
}

func azureADQualifiedResourceName(displayName, id string) string {
	if displayName == "" || displayName == id {
		return id
	}
	return displayName + "-" + id
}
