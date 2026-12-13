// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/chenrui333/terraformer/terraformutils"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/ec2/types"
)

var ec2AllowEmptyValues = []string{"tags."}

type Ec2Generator struct {
	AWSService
}

func (g *Ec2Generator) InitResources() error {
	config, e := g.generateConfig()
	if e != nil {
		return e
	}
	return g.loadInstances(context.Background(), (*ec2SDKReader)(ec2.NewFromConfig(config)))
}

type instanceReader interface {
	ec2.DescribeInstancesAPIClient
	DescribeInstanceAttribute(context.Context, *ec2.DescribeInstanceAttributeInput, ...func(*ec2.Options)) (*ec2.DescribeInstanceAttributeOutput, error)
}

func (g *Ec2Generator) loadInstances(ctx context.Context, svc instanceReader) error {
	filters := []types.Filter{
		{
			Name:   aws.String("instance-state-name"),
			Values: []string{"running", "stopped"},
		},
	}
	ids := g.instanceIDs()
	if ids != nil {
		if len(ids) == 0 {
			return nil
		}
		// Filter values are capped at 200. Unlike InstanceIds, a filter
		// tolerates stale IDs and supports paging.
		if len(ids) <= 200 {
			filters = append(filters, types.Filter{Name: aws.String("instance-id"), Values: slices.Sorted(maps.Keys(ids))})
		}
	}
	for _, filter := range g.Filter {
		if strings.HasPrefix(filter.FieldPath, "tags.") && filter.IsApplicable("instance") {
			filters = append(filters, types.Filter{
				Name:   aws.String("tag:" + strings.TrimPrefix(filter.FieldPath, "tags.")),
				Values: filter.AcceptableValues,
			})
		}
	}
	p := ec2.NewDescribeInstancesPaginator(svc, &ec2.DescribeInstancesInput{
		Filters: filters,
	})
	for p.HasMorePages() {
		page, e := p.NextPage(ctx)
		if e != nil {
			return e
		}
		for _, reservation := range page.Reservations {
			for _, instance := range reservation.Instances {
				id := aws.ToString(instance.InstanceId)
				if id == "" {
					return fmt.Errorf("missing instance ID in DescribeInstances response")
				}
				if ids != nil && !ids[id] {
					continue
				}
				name := ""
				for _, tag := range instance.Tags {
					if strings.EqualFold(aws.ToString(tag.Key), "name") {
						name = aws.ToString(tag.Value)
					}
				}
				attr, err := svc.DescribeInstanceAttribute(ctx, &ec2.DescribeInstanceAttributeInput{
					Attribute:  types.InstanceAttributeNameUserData,
					InstanceId: instance.InstanceId,
				})
				if err != nil {
					return fmt.Errorf("read user data for %s: %w", id, err)
				}
				userDataBase64 := ""
				if attr.UserData != nil && attr.UserData.Value != nil {
					userDataBase64 = *attr.UserData.Value
				}
				r := terraformutils.NewResource(
					id,
					id+"_"+name,
					"aws_instance",
					"aws",
					map[string]string{
						"user_data_base64":  userDataBase64,
						"source_dest_check": "true",
					},
					ec2AllowEmptyValues,
					map[string]interface{}{},
				)
				g.Resources = append(g.Resources, r)
			}
		}
	}
	return nil
}

// instanceIDs intersects the selectors required by InitialCleanup.
func (g *Ec2Generator) instanceIDs() map[string]bool {
	var ids map[string]bool
	for _, filter := range g.Filter {
		if filter.FieldPath != "id" || !filter.IsApplicable("instance") {
			continue
		}
		matches := make(map[string]bool)
		for _, id := range filter.AcceptableValues {
			if ids == nil || ids[id] {
				matches[id] = true
			}
		}
		ids = matches
	}
	return ids
}

func (g *Ec2Generator) PostConvertHook() error {
	for _, r := range g.Resources {
		if r.InstanceInfo.Type != "aws_instance" {
			continue
		}
		if r.Item["root_block_device"] == nil {
			continue
		}

		rootDeviceVolumeType := r.InstanceState.Attributes["root_block_device.0.volume_type"]
		if rootDeviceVolumeType != "io1" && rootDeviceVolumeType != "io2" && rootDeviceVolumeType != "gp3" {
			delete(r.Item["root_block_device"].([]interface{})[0].(map[string]interface{}), "iops")
		}
		if rootDeviceVolumeType != "gp3" {
			delete(r.Item["root_block_device"].([]interface{})[0].(map[string]interface{}), "throughput")
		}
	}

	return nil
}
