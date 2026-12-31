// SPDX-License-Identifier: Apache-2.0

package gcp

import (
	"context"
	"errors"
	"fmt"
	"log"
	"slices"

	cloudbuild "cloud.google.com/go/cloudbuild/apiv1/v2"
	"cloud.google.com/go/cloudbuild/apiv1/v2/cloudbuildpb"
	"google.golang.org/api/compute/v1"
	"google.golang.org/api/iterator"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

type CloudBuildGenerator struct {
	GCPService
}

// InitResources generates TerraformResources from GCP API.
func (g *CloudBuildGenerator) InitResources() error {
	ctx := g.context()
	client, err := cloudbuild.NewClient(ctx)
	if err != nil {
		return err
	}
	defer client.Close()
	return g.loadTriggers(ctx, client, g.GetArgs()["project"].(string))
}

// loadTriggers lists one location, because Cloud Build does not offer a list of
// its locations and returns the triggers of each one separately.
func (g *CloudBuildGenerator) loadTriggers(ctx context.Context, client *cloudbuild.Client, project string) error {
	region := g.GetArgs()["region"].(compute.Region).Name
	location := region
	if region == "" {
		location = "global"
	}
	parent := "projects/" + project + "/locations/" + location
	var resources []terraformutils.Resource
	triggers := client.ListBuildTriggers(ctx, &cloudbuildpb.ListBuildTriggersRequest{ProjectId: project, Parent: parent}, grpcRetry(ctx))
	for {
		trigger, err := triggers.Next()
		if errors.Is(err, iterator.Done) {
			break
		}
		if err != nil {
			return fmt.Errorf("list cloud build triggers in %s: %w", location, err)
		}
		id, name := trigger.GetId(), trigger.GetName()
		attributes := map[string]string{"project": project}
		if region != "" {
			id, name = parent+"/triggers/"+id, region+"_"+name
			attributes["location"], attributes["trigger_id"] = region, trigger.GetId()
		}
		resources = append(resources, terraformutils.NewResource(
			id,
			name,
			"google_cloudbuild_trigger",
			g.ProviderName,
			attributes,
			[]string{},
			map[string]interface{}{
				"filename": trigger.GetFilename(),
			},
		))
	}
	g.Resources = resources
	if region != "" {
		return g.reportGlobalTriggers(ctx, client, project, region)
	}
	return nil
}

// reportGlobalTriggers tells users who select only regions that the global
// triggers are left out. Earlier releases imported them with any region.
func (g *CloudBuildGenerator) reportGlobalTriggers(ctx context.Context, client *cloudbuild.Client, project, region string) error {
	regions, _ := g.GetArgs()["regions"].([]string)
	if len(regions) > 0 && regions[0] != region || slices.Contains(regions, "global") || g.values("cloudbuild_trigger", "id") != nil {
		return nil // The first region reports for the whole command.
	}
	_, err := client.ListBuildTriggers(ctx, &cloudbuildpb.ListBuildTriggersRequest{
		ProjectId: project, Parent: "projects/" + project + "/locations/global", PageSize: 1,
	}, grpcRetry(ctx)).Next()
	if errors.Is(err, iterator.Done) {
		return nil
	}
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err() // It says nothing about the triggers.
		}
		log.Printf("cloudbuild: could not check for global triggers, which are not imported; add global to --regions to import them")
		if len(regions) > 0 {
			g.CountUnread(importreport.ReasonFor(explainOutage(err), importreport.ReasonIncompleteDiscovery), "google_cloudbuild_trigger")
		}
		return nil
	}
	log.Printf("cloudbuild: global triggers are not imported; add global to --regions to import them")
	if len(regions) > 0 {
		g.CountUnselected("google_cloudbuild_trigger")
	}
	return nil
}
