// SPDX-License-Identifier: Apache-2.0

package gcp

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"

	"github.com/chenrui333/terraformer/terraformutils"
	"google.golang.org/api/artifactregistry/v1"
)

type ArtifactRegistryGenerator struct {
	GCPService
}

func (g *ArtifactRegistryGenerator) loadRepositories(ctx context.Context, client *artifactregistry.Service, project string) error {
	root := "projects/" + project
	locations, err := g.locations(func(visit func(string)) error {
		seen := pageTokens{}
		return client.Projects.Locations.List(root).Pages(ctx, func(page *artifactregistry.ListLocationsResponse) error {
			for _, location := range page.Locations {
				visit(location.LocationId)
			}
			return seen.next(page.NextPageToken)
		})
	})
	if err != nil {
		return fmt.Errorf("list artifact registry locations: %w", err)
	}
	var resources []terraformutils.Resource
	for _, location := range locations {
		parent := root + "/locations/" + location
		seen := pageTokens{}
		if err := client.Projects.Locations.Repositories.List(parent).Pages(ctx, func(page *artifactregistry.ListRepositoriesResponse) error {
			for _, repository := range page.Repositories {
				name, ok := strings.CutPrefix(repository.Name, parent+"/repositories/")
				if !ok || !resourceSegment(name) {
					return errors.New("artifactRegistry: unexpected repository scope")
				}
				if managedByGoogle(repository.Labels) {
					log.Printf("artifactRegistry: skipping service-managed repository %s", repository.Name)
					continue
				}
				resources = append(resources, terraformutils.NewResource(repository.Name, location+"_"+name,
					"google_artifact_registry_repository", g.ProviderName,
					seedLabels(map[string]string{"project": project, "location": location, "repository_id": name}, repository.Labels), labelValues, nil))
			}
			return seen.next(page.NextPageToken)
		}); err != nil {
			return fmt.Errorf("list artifact registry repositories in %s: %w", location, err)
		}
	}
	g.Resources = resources
	return nil
}

func (g *ArtifactRegistryGenerator) InitResources() error {
	ctx := context.Background()
	client, err := artifactregistry.NewService(ctx)
	if err != nil {
		return err
	}
	return g.loadRepositories(ctx, client, g.GetArgs()["project"].(string))
}
