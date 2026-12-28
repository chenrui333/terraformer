// SPDX-License-Identifier: Apache-2.0

package aws

import (
	"context"
	"fmt"
	"log"
	"maps"
	"slices"
	"strings"

	"github.com/chenrui333/terraformer/terraformutils"
	"github.com/chenrui333/terraformer/terraformutils/importreport"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/ec2/types"
)

var ec2AllowEmptyValues = []string{"tags."}

type Ec2Generator struct {
	AWSService
	pinned map[string]bool // Instances that always run on the same host.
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
				if note := unreadInterfaces(&instance); note != "" {
					log.Printf("[WARN] aws_instance %s: %s", id, note)
				}
				if p := instance.Placement; p != nil && aws.ToString(p.Affinity) == "host" {
					if g.pinned == nil {
						g.pinned = map[string]bool{}
					}
					g.pinned[id] = true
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

// unreadInterfaces names what a rebuilt instance would not get back, because
// the provider reads only the first interface, and not its type.
func unreadInterfaces(instance *types.Instance) string {
	var notes []string
	if slices.ContainsFunc(instance.NetworkInterfaces, func(i types.InstanceNetworkInterface) bool {
		return strings.HasPrefix(aws.ToString(i.InterfaceType), "efa")
	}) {
		notes = append(notes, "an Elastic Fabric Adapter")
	}
	if extra := len(instance.NetworkInterfaces) - 1; extra > 0 {
		notes = append(notes, fmt.Sprintf("%d additional network interfaces", extra))
	}
	if len(notes) == 0 {
		return ""
	}
	return "the configuration does not show " + strings.Join(notes, " and ") + "; a replacement would not have them"
}

// Settings of the primary interface that the provider also reads as part of
// primary_network_interface, and does not accept together with it.
var instanceInterfaceSettings = []string{
	"enable_primary_ipv6", "ipv6_address_count", "ipv6_addresses", "private_ip",
	"secondary_private_ips", "security_groups", "source_dest_check", "subnet_id", "vpc_security_group_ids",
}

// resolveInstanceConflicts describes the primary interface once. The import
// drops one of two conflicting arguments by itself, but not a whole block: the
// schema does not say that the provider also computes this one.
func (g *Ec2Generator) resolveInstanceConflicts(r terraformutils.Resource) {
	state := r.InstanceState.Attributes
	// These describe the instance as it runs now. After a stop, a start, another
	// address or another volume, a configured value would replace it.
	delete(r.Item, "associate_public_ip_address")
	delete(r.Item, "ebs_block_device")
	if !g.pinned[r.InstanceState.ID] {
		delete(r.Item, "host_id")
	}
	// EC2 deletes the interface that it creates with an instance. One that
	// outlives it was made first, so a new instance has to use it again.
	// The provider assumes source_dest_check when the block is present, so an
	// interface without that check needs the settings instead.
	reused := state["primary_network_interface.0.delete_on_termination"] == "false" && state["source_dest_check"] == "true"
	if reused {
		for _, name := range instanceInterfaceSettings {
			delete(r.Item, name)
		}
	} else {
		delete(r.Item, "primary_network_interface")
	}
	// Changing a group name replaces the instance. Changing an ID does not.
	if r.Item["vpc_security_group_ids"] != nil {
		delete(r.Item, "security_groups")
	}
}

func (g *Ec2Generator) PostConvertHook() error {
	// The provider compares such an instance with the default version. It would
	// also replace the instance if the configuration had no template.
	if err := g.SkipRefreshed(importreport.ReasonUnsupported, "aws_instance", "its launch template version was deleted, so Terraform would replace the instance", func(r *terraformutils.Resource) bool {
		state := r.InstanceState.Attributes
		return state["launch_template.0.id"] != "" && state["launch_template.0.version"] == ""
	}); err != nil {
		return err
	}
	var withData []string
	for _, r := range g.Resources {
		if r.InstanceInfo.Type != "aws_instance" {
			continue
		}
		if r.Item["ebs_block_device"] != nil {
			withData = append(withData, r.InstanceState.ID)
		}
		g.resolveInstanceConflicts(r)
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
	if len(withData) > 0 {
		log.Printf("[WARN] aws_instance: the configuration leaves out the data volumes of %s; import them with --resources=ebs", strings.Join(withData, ", "))
	}

	return nil
}
