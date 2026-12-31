// SPDX-License-Identifier: Apache-2.0

package gcp

import (
	"context"
	"fmt"

	"github.com/chenrui333/terraformer/terraformutils"

	"google.golang.org/api/storage/v1"
)

var GcsAllowEmptyValues = []string{"labels.", "created_before"}

var GcsAdditionalFields = map[string]interface{}{}

type GcsGenerator struct {
	GCPService
}

func (g *GcsGenerator) createBucketsResources(ctx context.Context, gcsService *storage.Service) ([]terraformutils.Resource, error) {
	resources := []terraformutils.Resource{}
	selection, err := gcsSelection(g.Filter)
	if err != nil {
		return nil, err
	}
	bucketList := gcsService.Buckets.List(g.GetArgs()["project"].(string))
	//listcheck:allow Unreachable the request fails instead unless it sets returnPartialSuccess
	if err := bucketList.Pages(ctx, func(page *storage.Buckets) error {
		for _, bucket := range page.Items {
			if selection.bucket {
				resources = append(resources, terraformutils.NewResource(
					bucket.Name,
					bucket.Name,
					"google_storage_bucket",
					g.ProviderName,
					map[string]string{
						"name":          bucket.Name,
						"force_destroy": "false",
					},
					GcsAllowEmptyValues,
					GcsAdditionalFields,
				))
			}

			// Bucket ACLs overlap legacy IAM grants. Neither ACL resource has
			// a Google importer; don't infer either from the bucket list.
			if selection.members && (selection.memberBuckets == nil || selection.memberBuckets[bucket.Name]) {
				members, err := g.createBucketIAMResources(ctx, gcsService, bucket)
				if err != nil {
					return err
				}
				resources = append(resources, members...)
			}

			if selection.notifications {
				notifications, err := g.createNotificationResources(gcsService, bucket)
				if err != nil {
					return err
				}
				resources = append(resources, notifications...)
			}
		}
		return nil
	}); err != nil {
		return nil, fmt.Errorf("list gcs buckets: %w", err)
	}
	return resources, nil
}

func (g *GcsGenerator) createNotificationResources(gcsService *storage.Service, bucket *storage.Bucket) ([]terraformutils.Resource, error) {
	resources := []terraformutils.Resource{}
	notificationList, err := gcsService.Notifications.List(bucket.Name).Context(g.context()).Do()
	if err != nil {
		return nil, fmt.Errorf("list gcs notifications for %s: %w", bucket.Name, err)
	}
	for _, notification := range notificationList.Items {
		resources = append(resources, terraformutils.NewResource(
			bucket.Name+"/notificationConfigs/"+notification.Id,
			bucket.Name+"/"+notification.Id,
			"google_storage_notification",
			g.ProviderName,
			map[string]string{},
			GcsAllowEmptyValues,
			GcsAdditionalFields,
		))
	}
	return resources, nil
}

// Generate TerraformResources from GCP API,
// from each bucket  create 1 TerraformResource
// Need bucket name as ID for terraform resource
func (g *GcsGenerator) InitResources() error {
	ctx := g.context()
	options, err := restRetries(ctx, storageAPI)
	if err != nil {
		return err
	}
	gcsService, err := storage.NewService(ctx, options...)
	if err != nil {
		return err
	}
	resources, err := g.createBucketsResources(ctx, gcsService)
	if err != nil {
		return err
	}
	g.Resources = resources
	return nil
}
