// SPDX-License-Identifier: Apache-2.0

package gcp

import (
	"context"
	"fmt"
	"strings"

	cloudscheduler "google.golang.org/api/cloudscheduler/v1beta1"
	"google.golang.org/api/compute/v1"

	"github.com/chenrui333/terraformer/terraformutils"
)

var schedulerJobsAllowEmptyValues = []string{""}

var schedulerJobsAdditionalFields = map[string]interface{}{}

type SchedulerJobsGenerator struct {
	GCPService
}

// Run on SchedulerJobsList and create for each TerraformResource
func (g SchedulerJobsGenerator) createResources(ctx context.Context, jobsList *cloudscheduler.ProjectsLocationsJobsListCall) ([]terraformutils.Resource, error) {
	resources := []terraformutils.Resource{}
	if err := jobsList.Pages(ctx, func(page *cloudscheduler.ListJobsResponse) error {
		for _, obj := range page.Jobs {
			t := strings.Split(obj.Name, "/")
			name := t[len(t)-1]
			resources = append(resources, terraformutils.NewResource(
				obj.Name,
				name,
				"google_cloud_scheduler_job",
				g.ProviderName,
				map[string]string{
					"name":    name,
					"project": g.GetArgs()["project"].(string),
					"region":  g.GetArgs()["region"].(compute.Region).Name,
				},
				schedulerJobsAllowEmptyValues,
				schedulerJobsAdditionalFields,
			))
		}
		return nil
	}); err != nil {
		return nil, fmt.Errorf("list scheduler jobs: %w", err)
	}
	return resources, nil
}

// Generate TerraformResources from GCP API,
func (g *SchedulerJobsGenerator) InitResources() error {
	ctx := g.context()
	options, err := restRetries(ctx, cloudschedulerAPI)
	if err != nil {
		return err
	}
	cloudSchedulerService, err := cloudscheduler.NewService(ctx, options...)
	if err != nil {
		return err
	}

	jobsList := cloudSchedulerService.Projects.Locations.Jobs.List("projects/" + g.GetArgs()["project"].(string) + "/locations/" + g.GetArgs()["region"].(compute.Region).Name)

	resources, err := g.createResources(ctx, jobsList)
	if err != nil {
		return err
	}
	g.Resources = resources
	return nil
}
