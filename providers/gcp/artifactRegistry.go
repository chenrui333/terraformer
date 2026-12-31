// SPDX-License-Identifier: Apache-2.0

package gcp

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
	"google.golang.org/api/artifactregistry/v1"
)

type ArtifactRegistryGenerator struct {
	GCPService
}

const artifactRepository = "artifact_registry_repository"

func (g *ArtifactRegistryGenerator) loadRepositories(ctx context.Context, client *artifactregistry.Service, project string) error {
	root := "projects/" + project
	var resources []terraformutils.Resource
	visit := func(repository *artifactregistry.Repository, location, name string) error {
		if managedByGoogle(repository.Labels) {
			return g.ineligible(importreport.ReasonProviderManaged, artifactRepository, repository.Name, "managed by another Google service", g.typed(artifactRepository, "id"))
		}
		resources = append(resources, terraformutils.NewResource(repository.Name, location+"_"+name,
			"google_"+artifactRepository, g.ProviderName,
			seedLabels(map[string]string{"project": project, "location": location, "repository_id": name}, repository.Labels), labelValues, nil))
		return nil
	}
	// Exact IDs name their location. Read only those, without list permission.
	if g.typed(artifactRepository, "id") {
		for _, id := range g.values(artifactRepository, "id") {
			location, name, ok := g.locationID(root, "repositories", id)
			if !ok {
				continue
			}
			repository, err := client.Projects.Locations.Repositories.Get(id).Context(ctx).Do()
			if err != nil {
				return fmt.Errorf("get artifact registry repository: %w", err)
			}
			if repository.Name != id {
				return errors.New("artifactRegistry: unexpected repository identity")
			}
			if err := visit(repository, location, name); err != nil {
				return err
			}
		}
		g.Resources = resources
		return nil
	}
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
	for _, location := range locations {
		parent := root + "/locations/" + location
		seen := pageTokens{}
		if err := client.Projects.Locations.Repositories.List(parent).Pages(ctx, func(page *artifactregistry.ListRepositoriesResponse) error {
			for _, repository := range page.Repositories {
				name, ok := strings.CutPrefix(repository.Name, parent+"/repositories/")
				if !ok || !resourceSegment(name) {
					return errors.New("artifactRegistry: unexpected repository scope")
				}
				if err := visit(repository, location, name); err != nil {
					return err
				}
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
	ctx := g.context()
	options, err := restRetries(ctx, artifactregistryAPI)
	if err != nil {
		return err
	}
	client, err := artifactregistry.NewService(ctx, options...)
	if err != nil {
		return err
	}
	return g.loadRepositories(ctx, client, g.GetArgs()["project"].(string))
}
