// SPDX-License-Identifier: Apache-2.0

package gcp

import (
	"context"
	"errors"
	"fmt"

	cloudbuild "cloud.google.com/go/cloudbuild/apiv1/v2"
	"cloud.google.com/go/cloudbuild/apiv1/v2/cloudbuildpb"
	"google.golang.org/api/compute/v1"
	"google.golang.org/api/iterator"

	"github.com/chenrui333/terraformer/terraformutils"
)

type CloudBuildGenerator struct {
	GCPService
}

// InitResources generates TerraformResources from GCP API.
func (g *CloudBuildGenerator) InitResources() error {
	ctx := context.Background()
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
	triggers := client.ListBuildTriggers(ctx, &cloudbuildpb.ListBuildTriggersRequest{ProjectId: project, Parent: parent})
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
	return nil
}
