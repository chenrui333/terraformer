// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/chenrui333/terraformer/terraformutils"
)

var s3MetadataLoaders = []struct {
	kind string
	load func(*S3Generator, *s3.Client, *[]terraformutils.Resource, string) error
}{
	{s3BucketLockResourceType, (*S3Generator).addBucketLock},
	{s3BucketAnalyticsConfigurationResourceType, (*S3Generator).addBucketAnalyticsConfigurations},
	{s3BucketIntelligentTieringConfigurationResourceType, (*S3Generator).addBucketIntelligentTieringConfigurations},
	{s3BucketInventoryResourceType, (*S3Generator).addBucketInventoryConfigurations},
	{s3BucketMetricResourceType, (*S3Generator).addBucketMetricConfigurations},
}

// Explicit metadata requests need ListBuckets to establish ownership and
// region, but not access to unrelated ACLs, policies or replication settings.
// Preserve whole-bucket discovery for parent and mixed configuration requests.
func (g *S3Generator) metadataOnly() bool {
	selected := false
	for _, f := range g.Filter {
		if f.ServiceName == "" || f.ServiceName == "s3_bucket" {
			return false
		}
		if !strings.HasPrefix(f.ServiceName, "s3_bucket_") {
			continue
		}
		matched := false
		for _, loader := range s3MetadataLoaders {
			if loader.kind == "aws_"+f.ServiceName {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
		selected = true
	}
	return selected
}

func (g *S3Generator) selectedMetadataBucket(bucket string) bool {
	for _, loader := range s3MetadataLoaders {
		if g.metadataMatches(loader.kind, bucket) {
			return true
		}
	}
	return false
}

func (g *S3Generator) metadataMatches(kind, bucket string) bool {
	name := strings.TrimPrefix(kind, "aws_")
	if !awsHasTypedFilter(g.Filter, name) {
		return false
	}
	if values := awsLookupValues(g.Filter, name, "bucket"); values != nil && !values[bucket] {
		return false
	}
	return awsIDFiltersMatch(g.Filter, name, func(id string) bool {
		if kind == s3BucketLockResourceType {
			return id == bucket
		}
		return strings.HasPrefix(id, bucket+":")
	})
}

func (g *S3Generator) addBucketMetadata(svc *s3.Client, resources *[]terraformutils.Resource, bucket string, selected bool) error {
	for _, loader := range s3MetadataLoaders {
		if selected && !g.metadataMatches(loader.kind, bucket) {
			continue
		}
		if selected && loader.kind != s3BucketLockResourceType {
			if ids := awsLookupValues(g.Filter, strings.TrimPrefix(loader.kind, "aws_"), "id"); ids != nil {
				for _, id := range slices.Sorted(maps.Keys(ids)) {
					parent, name, _ := strings.Cut(id, ":")
					if parent != bucket || name == "" {
						continue
					}
					if !strings.Contains(name, ":") {
						//listcheck:allow error the provider also reads features that a region lacks as unconfigured
						if err := getS3NamedConfiguration(svc, bucket, name, loader.kind); err != nil {
							if s3BucketConfigurationMissing(err) {
								continue
							}
							return err
						}
					}
					if err := g.addS3BucketNamedConfigurationResource(resources, bucket, name, loader.kind); err != nil {
						return err
					}
				}
				continue
			}
		}
		if err := loader.load(g, svc, resources, bucket); err != nil {
			return err
		}
	}
	return nil
}

func getS3NamedConfiguration(svc *s3.Client, bucket, name, kind string) error {
	ctx := context.TODO()
	var id *string
	switch kind {
	case s3BucketAnalyticsConfigurationResourceType:
		out, err := svc.GetBucketAnalyticsConfiguration(ctx, &s3.GetBucketAnalyticsConfigurationInput{Bucket: &bucket, Id: &name})
		if err != nil {
			return err
		}
		if out.AnalyticsConfiguration != nil {
			id = out.AnalyticsConfiguration.Id
		}
	case s3BucketIntelligentTieringConfigurationResourceType:
		out, err := svc.GetBucketIntelligentTieringConfiguration(ctx, &s3.GetBucketIntelligentTieringConfigurationInput{Bucket: &bucket, Id: &name})
		if err != nil {
			return err
		}
		if out.IntelligentTieringConfiguration != nil {
			id = out.IntelligentTieringConfiguration.Id
		}
	case s3BucketInventoryResourceType:
		out, err := svc.GetBucketInventoryConfiguration(ctx, &s3.GetBucketInventoryConfigurationInput{Bucket: &bucket, Id: &name})
		if err != nil {
			return err
		}
		if out.InventoryConfiguration != nil {
			id = out.InventoryConfiguration.Id
		}
	case s3BucketMetricResourceType:
		out, err := svc.GetBucketMetricsConfiguration(ctx, &s3.GetBucketMetricsConfigurationInput{Bucket: &bucket, Id: &name})
		if err != nil {
			return err
		}
		if out.MetricsConfiguration != nil {
			id = out.MetricsConfiguration.Id
		}
	}
	if StringValue(id) != name {
		return fmt.Errorf("%s: missing or mismatched configuration ID", kind)
	}
	return nil
}
