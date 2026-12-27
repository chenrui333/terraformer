// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/service/cloudtrail"
	"github.com/aws/aws-sdk-go-v2/service/cloudtrail/types"
	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"
)

var cloudtrailAllowEmptyValues = []string{"tags."}

type CloudTrailGenerator struct {
	AWSService
}

func (g *CloudTrailGenerator) InitResources() error {
	config, e := g.generateConfig()
	if e != nil {
		return e
	}
	svc := (*cloudtrailSDKReader)(cloudtrail.NewFromConfig(config))

	if err := g.addTrails(svc); err != nil {
		return err
	}
	if err := g.loadOptional("CloudTrail event data stores", func() error { return g.addEventDataStores(svc) }, "aws_cloudtrail_event_data_store"); err != nil {
		return err
	}
	return nil
}

func (g *CloudTrailGenerator) addTrails(svc *cloudtrailSDKReader) error {
	output, err := svc.DescribeTrails(context.TODO(), &cloudtrail.DescribeTrailsInput{})
	if err != nil {
		return err
	}
	for _, trail := range output.TrailList {
		resourceName := StringValue(trail.Name)
		g.Resources = append(g.Resources, terraformutils.NewSimpleResource(
			resourceName,
			resourceName,
			"aws_cloudtrail",
			"aws",
			cloudtrailAllowEmptyValues))
	}
	return nil
}

func eventDataStoreToResource(arn, name string) terraformutils.Resource {
	if name == "" {
		name = arnLastSegment(arn, "/")
	}
	return terraformutils.NewSimpleResource(
		arn,
		name,
		"aws_cloudtrail_event_data_store",
		"aws",
		cloudtrailAllowEmptyValues,
	)
}

func (g *CloudTrailGenerator) addEventDataStores(svc *cloudtrailSDKReader) error {
	p := cloudtrail.NewListEventDataStoresPaginator(svc, &cloudtrail.ListEventDataStoresInput{})
	for p.HasMorePages() {
		page, err := p.NextPage(context.TODO())
		if err != nil {
			return err
		}
		for _, eds := range page.EventDataStores {
			if eds.EventDataStoreArn == nil {
				continue
			}
			edsARN := *eds.EventDataStoreArn
			detail, err := svc.GetEventDataStore(context.TODO(), &cloudtrail.GetEventDataStoreInput{
				EventDataStore: &edsARN,
			})
			if err != nil {
				if err := g.skipOptional(fmt.Sprintf("event data store %q", edsARN), err, "aws_cloudtrail_event_data_store"); err != nil {
					return err
				}
				continue
			}
			if detail.Status == types.EventDataStoreStatusPendingDeletion {
				g.countUnready(false, "aws_cloudtrail_event_data_store", edsARN, importreport.ReasonDeleted)
				continue
			}
			g.Resources = append(g.Resources, eventDataStoreToResource(edsARN, StringValue(detail.Name)))
		}
	}
	return nil
}
